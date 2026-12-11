package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
	"github.com/VisiOffice/webauth"
	"github.com/VisiOffice/webauth/fixture"
)

func TestWebSessionsExpiryAndRevocation(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()

	ws := st.WebSessions()
	now := time.Now().UTC().Truncate(time.Second)

	live := &webauth.Session{
		ID:       "sess_live_1",
		Identity: webauth.Identity{Issuer: "https://grid.example", Subject: "sub-1", Email: "a@example.com", Name: "Alice"},
		Created:  now.Add(-time.Minute),
		Expires:  now.Add(time.Hour),
	}
	expired := &webauth.Session{
		ID:       "sess_expired_1",
		Identity: webauth.Identity{Issuer: "https://grid.example", Subject: "sub-1", Email: "a@example.com", Name: "Alice"},
		Created:  now.Add(-2 * time.Hour),
		Expires:  now.Add(-time.Minute),
	}
	if err := ws.Put(ctx, live); err != nil {
		t.Fatalf("Put live: %v", err)
	}
	if err := ws.Put(ctx, expired); err != nil {
		t.Fatalf("Put expired: %v", err)
	}

	// Get returns live session and ignores expired session.
	got, err := ws.Get(ctx, live.ID)
	if err != nil || got == nil || got.Identity.Subject != "sub-1" {
		t.Fatalf("Get live: got=%+v err=%v", got, err)
	}
	gotExp, err := ws.Get(ctx, expired.ID)
	if err != nil || gotExp != nil {
		t.Fatalf("Get expired should return nil, nil; got=%+v err=%v", gotExp, err)
	}

	cnt, err := ws.CountFor(ctx, "https://grid.example", "sub-1")
	if err != nil || cnt != 1 {
		t.Fatalf("CountFor: got=%d err=%v", cnt, err)
	}

	if err := ws.DeleteExpired(ctx, now); err != nil {
		t.Fatalf("DeleteExpired: %v", err)
	}
	// Live session still present; DeleteFor removes all for owner.
	live2 := *live
	live2.ID = "sess_live_2"
	if err := ws.Put(ctx, &live2); err != nil {
		t.Fatalf("Put live2: %v", err)
	}
	removed, err := ws.DeleteFor(ctx, "https://grid.example", "sub-1")
	if err != nil || removed != 2 {
		t.Fatalf("DeleteFor: removed=%d err=%v", removed, err)
	}
	gotAfter, err := ws.Get(ctx, live.ID)
	if err != nil || gotAfter != nil {
		t.Fatalf("Get after DeleteFor: got=%+v err=%v", gotAfter, err)
	}
}

func TestHeadlessSessionSurvivesRestartAndLogoutAll(t *testing.T) {
	ctx := context.Background()
	dbFile := filepath.Join(t.TempDir(), "visical.db")

	// Fake VisiGrid trusted headless auth API.
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/apps/auth/login" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":   "vg-user-1",
				"email": "robert@example.com",
				"name":  "Robert",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer issuer.Close()

	startInstance := func() (*httptest.Server, func()) {
		st, err := store.OpenSQLite(dbFile)
		if err != nil {
			t.Fatalf("OpenSQLite: %v", err)
		}
		eng, err := core.NewEngine(ctx)
		if err != nil {
			t.Fatalf("NewEngine: %v", err)
		}
		authMgr, err := auth.NewManager(ctx, st, auth.Config{
			OIDCIssuer:        issuer.URL,
			OIDCClientID:      "vgc_test",
			OIDCClientSecret:  "sec_test",
			TrustedAuth:       true,
			TrustedHTTPClient: issuer.Client(),
			SessionTTL:        30 * 24 * time.Hour,
			PublicOrigin:      "http://127.0.0.1",
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		srv := server.New(st, eng, authMgr, server.Config{PublicURL: "http://127.0.0.1"})
		ts := httptest.NewServer(srv.Handler())
		cleanup := func() {
			ts.Close()
			authMgr.Close()
			_ = eng.Close(ctx)
			_ = st.Close()
		}
		return ts, cleanup
	}

	jar1, _ := cookiejar.New(nil)
	client1 := &http.Client{Jar: jar1}
	jar2, _ := cookiejar.New(nil)
	client2 := &http.Client{Jar: jar2}

	ts1, stop1 := startInstance()
	login := func(c *http.Client) {
		body, _ := json.Marshal(map[string]string{"email": "robert@example.com", "password": "correct-password"})
		res, err := c.Post(ts1.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("login failed: err=%v status=%v", err, res)
		}
		res.Body.Close()
	}
	login(client1)
	login(client2)

	// Copy cookies to the restarted server's URL after restart (same host, different port -> transfer cookies).
	cookies1 := jar1.Cookies(mustParseURL(t, ts1.URL))
	cookies2 := jar2.Cookies(mustParseURL(t, ts1.URL))
	stop1()

	// Start fresh server instance against the same SQLite DB (simulating deploy/restart).
	ts2, stop2 := startInstance()
	defer stop2()

	jar1.SetCookies(mustParseURL(t, ts2.URL), cookies1)
	jar2.SetCookies(mustParseURL(t, ts2.URL), cookies2)

	res, err := client1.Get(ts2.URL + "/api/v1/me")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("client1 should remain signed in after restart: err=%v status=%v", err, res)
	}
	res.Body.Close()

	// Sign out everywhere from client1 -> both client1 and client2 are now signed out.
	res, err = client1.Post(ts2.URL+"/api/v1/auth/logout-all", "application/json", nil)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("logout-all failed: err=%v status=%v", err, res)
	}
	res.Body.Close()

	for i, c := range []*http.Client{client1, client2} {
		r, err := c.Get(ts2.URL + "/api/v1/me")
		if err != nil {
			t.Fatalf("client %d /me err: %v", i+1, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("client %d expected 401 after logout-all, got %d", i+1, r.StatusCode)
		}
	}
}

func TestOIDCRedirectSessionSurvivesRestartAndLogoutAll(t *testing.T) {
	ctx := context.Background()
	dbFile := filepath.Join(t.TempDir(), "visical_oidc.db")

	// Start webauth fixture OIDC issuer.
	var issuer *httptest.Server
	var appServer1, appServer2 *httptest.Server

	// Bind app server listener address first so redirect URI is known to fixture issuer.
	var fix *fixture.Issuer
	var err error
	issuer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fix.ServeHTTP(w, r)
	}))
	defer issuer.Close()

	startOIDCInstance := func(existingListenerAddr string) (*httptest.Server, func()) {
		st, err := store.OpenSQLite(dbFile)
		if err != nil {
			t.Fatalf("OpenSQLite: %v", err)
		}
		eng, err := core.NewEngine(ctx)
		if err != nil {
			t.Fatalf("NewEngine: %v", err)
		}
		var srv *server.Server
		ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			srv.Handler().ServeHTTP(w, r)
		}))
		ts.Start()
		origin := ts.URL
		if existingListenerAddr != "" {
			origin = existingListenerAddr
		}
		if fix == nil {
			fix, err = fixture.New(issuer.URL, fixture.Client{
				ID:          "visical-oidc-test",
				Secret:      "visical-oidc-secret",
				RedirectURI: origin + "/auth/callback",
			}, map[string]fixture.User{
				"rob": {Subject: "sub-rob", Email: "rob@example.com", Name: "Rob", EmailVerified: true},
			})
			if err != nil {
				t.Fatalf("fixture.New: %v", err)
			}
		}
		authMgr, err := auth.NewManager(ctx, st, auth.Config{
			OIDCIssuer:       issuer.URL,
			OIDCClientID:     "visical-oidc-test",
			OIDCClientSecret: "visical-oidc-secret",
			OIDCHTTPClient:   issuer.Client(),
			SessionTTL:       30 * 24 * time.Hour,
			PublicOrigin:     origin,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		srv = server.New(st, eng, authMgr, server.Config{PublicURL: origin, AppURL: origin})
		cleanup := func() {
			ts.Close()
			authMgr.Close()
			_ = eng.Close(ctx)
			_ = st.Close()
		}
		return ts, cleanup
	}

	appServer1, stop1 := startOIDCInstance("")

	jar, _ := cookiejar.New(nil)
	noRedir := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	client := &http.Client{Jar: jar}

	// Complete OIDC redirect login via fixture issuer (append login_hint=rob to auto-select user).
	resp, err := noRedir.Get(appServer1.URL + "/auth/login")
	if err != nil {
		t.Fatalf("GET /auth/login: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 from /auth/login, got %d", resp.StatusCode)
	}
	authURL := resp.Header.Get("Location") + "&login_hint=rob"
	resp, err = client.Get(authURL)
	if err != nil {
		t.Fatalf("GET fixture authorize: %v", err)
	}
	resp.Body.Close()

	// Verify signed in on instance 1.
	resp, err = client.Get(appServer1.URL + "/api/v1/me")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on instance 1 /api/v1/me, got err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	cookies := jar.Cookies(mustParseURL(t, appServer1.URL))
	origin1 := appServer1.URL
	stop1()

	// Restart server instance 2 against the SAME SQLite DB (in-memory sessions would be gone).
	appServer2, stop2 := startOIDCInstance(origin1)
	defer stop2()

	jar.SetCookies(mustParseURL(t, appServer2.URL), cookies)

	resp, err = client.Get(appServer2.URL + "/api/v1/me")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected OIDC session to survive restart, got err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// Sign out everywhere revokes the persisted web_sessions row immediately.
	resp, err = client.Post(appServer2.URL+"/api/v1/auth/logout-all", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("logout-all failed: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// Even re-sending the old cookie fails immediately.
	req, _ := http.NewRequest(http.MethodGet, appServer2.URL+"/api/v1/me", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/me with revoked cookie: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout-all with old OIDC cookie, got %d", resp.StatusCode)
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse url %q: %v", raw, err)
	}
	return u
}
