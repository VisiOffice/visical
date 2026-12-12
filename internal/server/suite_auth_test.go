package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
	"github.com/VisiOffice/webauth/fixture"
)

func TestSuiteSSOCheckHappyPathAndLoginRequiredNoLoop(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)

	var (
		mu             sync.Mutex
		suiteSignedIn  bool
		lastAuthQuery  url.Values
		fix            *fixture.Issuer
		issuer         *httptest.Server
		appServer      *httptest.Server
		srv            *server.Server
	)

	issuer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oidc/authorize" || r.URL.Path == "/authorize" {
			q := r.URL.Query()
			mu.Lock()
			lastAuthQuery = q
			signedIn := suiteSignedIn
			mu.Unlock()

			if !signedIn {
				u, err := url.Parse(q.Get("redirect_uri"))
				if err != nil {
					http.Error(w, "bad redirect_uri", http.StatusBadRequest)
					return
				}
				rq := u.Query()
				rq.Set("error", "login_required")
				rq.Set("state", q.Get("state"))
				rq.Set("iss", issuer.URL)
				u.RawQuery = rq.Encode()
				http.Redirect(w, r, u.String(), http.StatusFound)
				return
			}
			// Simulate Grid silently approving prompt=none by injecting login_hint for fixture.
			clone := r.Clone(r.Context())
			cq := clone.URL.Query()
			cq.Set("login_hint", "rob")
			clone.URL.RawQuery = cq.Encode()
			fix.ServeHTTP(w, clone)
			return
		}
		fix.ServeHTTP(w, r)
	}))
	defer issuer.Close()

	appServer = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.Handler().ServeHTTP(w, r)
	}))
	appServer.Start()
	defer appServer.Close()

	fix, err = fixture.New(issuer.URL, fixture.Client{
		ID:          "vgc_suite_test",
		Secret:      "sec_suite_test",
		RedirectURI: appServer.URL + "/auth/callback",
	}, map[string]fixture.User{
		"rob": {Subject: "sub-rob-suite", Email: "rob@example.com", Name: "Rob", EmailVerified: true},
	})
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}

	mgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:        issuer.URL,
		OIDCClientID:      "vgc_suite_test",
		OIDCClientSecret:  "sec_suite_test",
		TrustedAuth:       true,
		TrustedHTTPClient: issuer.Client(),
		PublicOrigin:      appServer.URL,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	srv = server.New(st, eng, mgr, server.Config{
		PublicURL: appServer.URL,
		AppURL:    appServer.URL,
	})

	// --- Subtest A: Signed out on Grid -> error=login_required -> returns cleanly & does NOT loop ---
	t.Run("login_required_sets_cooldown_no_loop", func(t *testing.T) {
		mu.Lock()
		suiteSignedIn = false
		mu.Unlock()

		jar, _ := cookiejar.New(nil)
		client := &http.Client{
			Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		// 1. /api/v1/auth/status advertises sso_check_url when no check has run yet.
		res, err := client.Get(appServer.URL + "/api/v1/auth/status")
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		var st1 struct {
			Mode        string `json:"mode"`
			SignedIn    bool   `json:"signed_in"`
			SSOCheckURL string `json:"sso_check_url"`
		}
		_ = json.NewDecoder(res.Body).Decode(&st1)
		res.Body.Close()
		if st1.Mode != "trusted" || st1.SignedIn || st1.SSOCheckURL != "/auth/sso" {
			t.Fatalf("unexpected initial auth status: %+v", st1)
		}

		// 2. GET /auth/sso?return=/bookings redirects to issuer with prompt=none + PKCE S256 + nonce + state.
		res, err = client.Get(appServer.URL + "/auth/sso?return=/bookings")
		if err != nil {
			t.Fatalf("GET /auth/sso: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("expected 303 from /auth/sso, got %d", res.StatusCode)
		}
		authURL := res.Header.Get("Location")
		parsedAuth, err := url.Parse(authURL)
		if err != nil {
			t.Fatalf("parse authURL: %v", err)
		}
		q := parsedAuth.Query()
		if q.Get("prompt") != "none" {
			t.Fatalf("expected prompt=none, got %q", q.Get("prompt"))
		}
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
			t.Fatalf("expected PKCE S256, got method=%q challenge=%q", q.Get("code_challenge_method"), q.Get("code_challenge"))
		}
		if q.Get("nonce") == "" || q.Get("state") == "" {
			t.Fatalf("expected nonce and state in authorize URL: %s", authURL)
		}
		if q.Get("redirect_uri") != appServer.URL+"/auth/callback" {
			t.Fatalf("unexpected redirect_uri: %q", q.Get("redirect_uri"))
		}

		// 3. Follow to issuer -> issuer sends back error=login_required + state + iss.
		res, err = client.Get(authURL)
		if err != nil {
			t.Fatalf("GET issuer authorize: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusFound {
			t.Fatalf("expected 302 from issuer, got %d", res.StatusCode)
		}
		cbURL := res.Header.Get("Location")
		if !strings.Contains(cbURL, "error=login_required") {
			t.Fatalf("expected error=login_required in callback URL: %s", cbURL)
		}

		// 4. Follow callback -> Cal returns cleanly to /bookings (not signed in, no error query).
		res, err = client.Get(cbURL)
		if err != nil {
			t.Fatalf("GET /auth/callback: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/bookings" {
			t.Fatalf("expected 303 -> /bookings, got %d %q", res.StatusCode, res.Header.Get("Location"))
		}

		// 5. Next /api/v1/auth/status MUST NOT return sso_check_url (no redirect loop!).
		res, err = client.Get(appServer.URL + "/api/v1/auth/status")
		if err != nil {
			t.Fatalf("status2: %v", err)
		}
		var st2 struct {
			SignedIn    bool   `json:"signed_in"`
			SSOCheckURL string `json:"sso_check_url"`
		}
		_ = json.NewDecoder(res.Body).Decode(&st2)
		res.Body.Close()
		if st2.SignedIn || st2.SSOCheckURL != "" {
			t.Fatalf("expected signed_in=false and empty sso_check_url after check, got %+v", st2)
		}
	})

	// --- Subtest B: Signed in on Grid -> prompt=none returns code -> starts Cal session ---
	t.Run("prompt_none_code_exchange_starts_cal_session", func(t *testing.T) {
		mu.Lock()
		suiteSignedIn = true
		mu.Unlock()

		jar, _ := cookiejar.New(nil)
		noRedir := &http.Client{
			Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		res, err := noRedir.Get(appServer.URL + "/auth/sso?return=/calendar")
		if err != nil {
			t.Fatalf("GET /auth/sso: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("expected 303, got %d", res.StatusCode)
		}

		// Follow to issuer -> gets code -> follow to Cal /auth/callback -> redirects to /calendar.
		res, err = noRedir.Get(res.Header.Get("Location"))
		if err != nil {
			t.Fatalf("GET issuer: %v", err)
		}
		res.Body.Close()
		cbURL := res.Header.Get("Location")
		if !strings.Contains(cbURL, "code=") {
			t.Fatalf("expected code in callback URL, got %q", cbURL)
		}

		res, err = noRedir.Get(cbURL)
		if err != nil {
			t.Fatalf("GET /auth/callback: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/calendar" {
			t.Fatalf("expected 303 -> /calendar, got %d %q", res.StatusCode, res.Header.Get("Location"))
		}

		// Verify Cal session is now active and resolves the exact (issuer, sub) account.
		res, err = noRedir.Get(appServer.URL + "/api/v1/auth/status")
		if err != nil {
			t.Fatalf("GET status: %v", err)
		}
		var st3 struct {
			SignedIn bool `json:"signed_in"`
			Account  struct {
				Email string `json:"email"`
			} `json:"account"`
		}
		_ = json.NewDecoder(res.Body).Decode(&st3)
		res.Body.Close()
		if !st3.SignedIn || st3.Account.Email != "rob@example.com" {
			t.Fatalf("expected signed in as rob@example.com, got %+v", st3)
		}

		meRes, err := noRedir.Get(appServer.URL + "/api/v1/me")
		if err != nil || meRes.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 /api/v1/me, got err=%v status=%v", err, meRes)
		}
		meRes.Body.Close()

		mu.Lock()
		seenPrompt := lastAuthQuery.Get("prompt")
		mu.Unlock()
		if seenPrompt != "none" {
			t.Fatalf("expected issuer to receive prompt=none, got %q", seenPrompt)
		}
	})

	// --- Subtest C: Bad iss / wrong browser / open-redirect return are safely rejected ---
	t.Run("callback_security_guards", func(t *testing.T) {
		mu.Lock()
		suiteSignedIn = true
		mu.Unlock()

		jar, _ := cookiejar.New(nil)
		noRedir := &http.Client{
			Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		// Open-redirect attempt and /auth/* self-loop attempt must clamp to "/".
		res, err := noRedir.Get(appServer.URL + "/auth/sso?return=https://evil.example/steal")
		if err != nil {
			t.Fatalf("GET /auth/sso: %v", err)
		}
		res.Body.Close()
		authURL := res.Header.Get("Location")

		// Follow to issuer to obtain a real code+state, then tamper with iss.
		res, err = noRedir.Get(authURL)
		if err != nil {
			t.Fatalf("GET issuer: %v", err)
		}
		res.Body.Close()
		cbParsed, _ := url.Parse(res.Header.Get("Location"))
		cbQ := cbParsed.Query()
		cbQ.Set("iss", "https://evil.example")
		cbParsed.RawQuery = cbQ.Encode()

		res, err = noRedir.Get(cbParsed.String())
		if err != nil {
			t.Fatalf("GET tampered callback: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
			t.Fatalf("expected tampered iss to redirect cleanly to /, got %d %q", res.StatusCode, res.Header.Get("Location"))
		}

		// Must NOT be signed in.
		meRes, _ := noRedir.Get(appServer.URL + "/api/v1/me")
		meRes.Body.Close()
		if meRes.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 after tampered iss, got %d", meRes.StatusCode)
		}

		// Replaying the same state with the real iss must also fail (one-time state).
		origCB := res.Request.URL.String()
		_ = origCB
		replayParsed, _ := url.Parse(cbParsed.String())
		rq := replayParsed.Query()
		rq.Set("iss", issuer.URL)
		replayParsed.RawQuery = rq.Encode()
		res, err = noRedir.Get(replayParsed.String())
		if err != nil {
			t.Fatalf("GET replayed callback: %v", err)
		}
		res.Body.Close()
		meRes, _ = noRedir.Get(appServer.URL + "/api/v1/me")
		meRes.Body.Close()
		if meRes.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 after replayed state, got %d", meRes.StatusCode)
		}

		// Callback from a different browser (no visical_signin cookie) must be rejected.
		otherNoRedir := &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		res, err = noRedir.Get(appServer.URL + "/auth/sso?return=/auth/sso")
		if err != nil {
			t.Fatalf("GET /auth/sso: %v", err)
		}
		res.Body.Close()
		res, err = noRedir.Get(res.Header.Get("Location"))
		if err != nil {
			t.Fatalf("GET issuer: %v", err)
		}
		res.Body.Close()
		cbFromIssuer := res.Header.Get("Location")
		res, err = otherNoRedir.Get(cbFromIssuer)
		if err != nil {
			t.Fatalf("GET callback from other browser: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
			t.Fatalf("expected other-browser callback to redirect to /, got %d %q", res.StatusCode, res.Header.Get("Location"))
		}
		for _, c := range res.Cookies() {
			if c.Name == "visical_session" && c.Value != "" {
				t.Fatalf("other browser must not receive a session cookie")
			}
		}

		// Open-redirect return path clamps cleanly to "/" even on successful sign-in.
		cleanJar, _ := cookiejar.New(nil)
		cleanClient := &http.Client{
			Jar: cleanJar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		res, err = cleanClient.Get(appServer.URL + "/auth/sso?return=https://evil.example/steal")
		if err != nil {
			t.Fatalf("GET /auth/sso open redirect: %v", err)
		}
		res.Body.Close()
		res, err = cleanClient.Get(res.Header.Get("Location"))
		if err != nil {
			t.Fatalf("GET issuer open redirect: %v", err)
		}
		res.Body.Close()
		res, err = cleanClient.Get(res.Header.Get("Location"))
		if err != nil {
			t.Fatalf("GET callback open redirect: %v", err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
			t.Fatalf("expected open-redirect return to clamp to /, got %d %q", res.StatusCode, res.Header.Get("Location"))
		}
	})
}

func TestSuiteHandoffLoginMFAAndFailOpen(t *testing.T) {
	var (
		mu             sync.Mutex
		handoffMode    = "ok" // "ok" | "500" | "403" | "evil_url"
		lastHandoffReq map[string]string
	)

	var grid *httptest.Server
	grid = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "vgc_test" || p != "secret_test" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/api/apps/auth/login":
			if body["email"] == "mfa@example.com" {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"challenge_id":"chal_mfa_1"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"sub":"usr_42","email":"direct@example.com","name":"Direct User"}`))
		case "/api/apps/auth/mfa":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"sub":"usr_mfa","email":"mfa@example.com","name":"MFA User"}`))
		case "/api/apps/auth/handoff":
			mu.Lock()
			mode := handoffMode
			lastHandoffReq = body
			mu.Unlock()
			switch mode {
			case "500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"internal"}`))
			case "403":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"signin_required"}`))
			case "evil_url":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"url":"https://evil.example/phish","expires_in":60}`))
			default:
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"url":        grid.URL + "/oidc/handoff/finish?ticket=tkt_12345",
					"expires_in": 60,
				})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer grid.Close()

	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)

	const appOrigin = "https://cal.visioffice.app"
	mgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:        grid.URL,
		OIDCClientID:      "vgc_test",
		OIDCClientSecret:  "secret_test",
		TrustedAuth:       true,
		TrustedHTTPClient: grid.Client(),
		PublicOrigin:      appOrigin,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	srv := server.New(st, eng, mgr, server.Config{
		PublicURL: "https://visical.app",
		AppURL:    appOrigin,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	noRedir := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. Direct login returns handoff_url pointing to {issuer}/oidc/handoff with return_to=https://cal.visioffice.app/auth/handoff?next=%2Fbookings
	res, err := noRedir.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"email":"direct@example.com","password":"pw","next":"/bookings#frag"}`))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("login failed: err=%v status=%v", err, res)
	}
	var loginBody struct {
		HandoffURL string `json:"handoff_url"`
	}
	_ = json.NewDecoder(res.Body).Decode(&loginBody)
	res.Body.Close()

	parsedHandoff, err := url.Parse(loginBody.HandoffURL)
	if err != nil {
		t.Fatalf("parse handoff_url %q: %v", loginBody.HandoffURL, err)
	}
	if !strings.HasPrefix(loginBody.HandoffURL, grid.URL+"/oidc/handoff?") {
		t.Fatalf("unexpected handoff_url: %q", loginBody.HandoffURL)
	}
	hq := parsedHandoff.Query()
	if hq.Get("client_id") != "vgc_test" {
		t.Fatalf("expected client_id=vgc_test, got %q", hq.Get("client_id"))
	}
	if hq.Get("return_to") != appOrigin+"/auth/handoff?next=%2Fbookings" {
		t.Fatalf("unexpected return_to (fragment must be stripped): %q", hq.Get("return_to"))
	}

	// 2. GET /auth/handoff with handoff_challenge calls POST /api/apps/auth/handoff and redirects to Grid finish URL.
	res, err = noRedir.Get(ts.URL + "/auth/handoff?next=%2Fbookings&handoff_challenge=hc_direct_1")
	if err != nil {
		t.Fatalf("GET /auth/handoff: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != grid.URL+"/oidc/handoff/finish?ticket=tkt_12345" {
		t.Fatalf("expected 303 to Grid finish URL, got %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	mu.Lock()
	gotReq := lastHandoffReq
	mu.Unlock()
	if gotReq["sub"] != "usr_42" || gotReq["challenge"] != "hc_direct_1" || gotReq["return_to"] != appOrigin+"/bookings" {
		t.Fatalf("unexpected POST /api/apps/auth/handoff payload: %+v", gotReq)
	}

	// 3. Fail-open checks: Grid 500, Grid 403, off-origin URL, and missing challenge all redirect cleanly into Cal.
	for _, mode := range []string{"500", "403", "evil_url"} {
		mu.Lock()
		handoffMode = mode
		mu.Unlock()
		res, err = noRedir.Get(ts.URL + "/auth/handoff?next=%2Fopenings&handoff_challenge=hc_fail_" + mode)
		if err != nil {
			t.Fatalf("GET /auth/handoff (%s): %v", mode, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/openings" {
			t.Fatalf("mode %s: expected fail-open 303 -> /openings, got %d %q", mode, res.StatusCode, res.Header.Get("Location"))
		}
	}

	// Missing challenge & open-redirect next -> fail open to "/".
	res, err = noRedir.Get(ts.URL + "/auth/handoff?next=https://evil.example/x")
	if err != nil {
		t.Fatalf("GET /auth/handoff missing challenge: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatalf("expected 303 -> /, got %d %q", res.StatusCode, res.Header.Get("Location"))
	}

	// User is still signed in to Cal after every handoff failure!
	meRes, err := noRedir.Get(ts.URL + "/api/v1/me")
	if err != nil || meRes.StatusCode != http.StatusOK {
		t.Fatalf("user must stay signed in to Cal after handoff failure, got err=%v status=%v", err, meRes)
	}
	meRes.Body.Close()

	// 4. MFA completion also returns handoff_url and completes handoff for the MFA sub.
	mu.Lock()
	handoffMode = "ok"
	mu.Unlock()
	mfaJar, _ := cookiejar.New(nil)
	mfaClient := &http.Client{
		Jar: mfaJar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, _ = mfaClient.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"email":"mfa@example.com","password":"pw"}`))
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 MFA challenge, got %d", res.StatusCode)
	}
	res.Body.Close()

	res, err = mfaClient.Post(ts.URL+"/api/v1/auth/mfa", "application/json", bytes.NewBufferString(`{"code":"123456","next":"/calendar"}`))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("MFA failed: err=%v status=%v", err, res)
	}
	var mfaBody struct {
		HandoffURL string `json:"handoff_url"`
	}
	_ = json.NewDecoder(res.Body).Decode(&mfaBody)
	res.Body.Close()
	if !strings.HasPrefix(mfaBody.HandoffURL, grid.URL+"/oidc/handoff?") {
		t.Fatalf("expected MFA response to include handoff_url, got %q", mfaBody.HandoffURL)
	}

	res, err = mfaClient.Get(ts.URL + "/auth/handoff?next=%2Fcalendar&handoff_challenge=hc_mfa_1")
	if err != nil {
		t.Fatalf("MFA handoff GET: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != grid.URL+"/oidc/handoff/finish?ticket=tkt_12345" {
		t.Fatalf("expected 303 to Grid finish URL for MFA, got %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	mu.Lock()
	gotMFAReq := lastHandoffReq
	mu.Unlock()
	if gotMFAReq["sub"] != "usr_mfa" || gotMFAReq["challenge"] != "hc_mfa_1" || gotMFAReq["return_to"] != appOrigin+"/calendar" {
		t.Fatalf("unexpected MFA handoff payload: %+v", gotMFAReq)
	}
}

func TestSuiteSignoutAndProductionHostCookies(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)
	box, err := crypto.NewRandomBox()
	if err != nil {
		t.Fatalf("NewRandomBox: %v", err)
	}

	var grid *httptest.Server
	var fix *fixture.Issuer
	grid = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/apps/auth/login" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"sub":"usr_prod","email":"prod@example.com","name":"Prod"}`))
			return
		}
		fix.ServeHTTP(w, r)
	}))
	defer grid.Close()

	const appOrigin = "https://cal.visioffice.app"
	fix, err = fixture.New(grid.URL, fixture.Client{
		ID:          "vgc_prod_test",
		Secret:      "sec_prod_test",
		RedirectURI: appOrigin + "/auth/callback",
	}, map[string]fixture.User{
		"prod": {Subject: "usr_prod", Email: "prod@example.com", Name: "Prod", EmailVerified: true},
	})
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}

	mgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:        grid.URL,
		OIDCClientID:      "vgc_prod_test",
		OIDCClientSecret:  "sec_prod_test",
		TrustedAuth:       true,
		TrustedHTTPClient: grid.Client(),
		PublicOrigin:      appOrigin,
		Production:        true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if got := mgr.CallbackURL(); got != appOrigin+"/auth/callback" {
		t.Fatalf("expected CallbackURL %q, got %q", appOrigin+"/auth/callback", got)
	}

	srv := server.New(st, eng, mgr, server.Config{
		PublicURL:     "https://visical.app",
		AppURL:        appOrigin,
		Production:    true,
		EncryptionBox: box,
	})
	handler := srv.Handler()

	// 1. /auth/sso in production sets strictly __Host- prefixed cookies (Secure, HttpOnly, Path=/, no Domain).
	ssoReq := httptest.NewRequest(http.MethodGet, appOrigin+"/auth/sso?return=/calendar", nil)
	ssoRec := httptest.NewRecorder()
	handler.ServeHTTP(ssoRec, ssoReq)
	if ssoRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 from /auth/sso, got %d", ssoRec.Code)
	}
	var checkedCookie, signinCookie *http.Cookie
	for _, c := range ssoRec.Result().Cookies() {
		switch c.Name {
		case "__Host-visical_sso_checked":
			checkedCookie = c
		case "__Host-visical_signin":
			signinCookie = c
		case "visical_sso_checked", "visical_signin":
			t.Fatalf("production must not set unprefixed cookie %q", c.Name)
		}
	}
	for label, c := range map[string]*http.Cookie{
		"__Host-visical_sso_checked": checkedCookie,
		"__Host-visical_signin":      signinCookie,
	} {
		if c == nil || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
			t.Fatalf("invalid %s cookie: %+v", label, c)
		}
	}

	// 2. Unprefixed cookie-tossed visical_sso_checked is ignored in production; __Host- suppresses sso_check_url.
	tossedStatusReq := httptest.NewRequest(http.MethodGet, appOrigin+"/api/v1/auth/status", nil)
	tossedStatusReq.AddCookie(&http.Cookie{Name: "visical_sso_checked", Value: "1"})
	tossedStatusRec := httptest.NewRecorder()
	handler.ServeHTTP(tossedStatusRec, tossedStatusReq)
	var tossedStatus struct {
		SSOCheckURL string `json:"sso_check_url"`
	}
	_ = json.Unmarshal(tossedStatusRec.Body.Bytes(), &tossedStatus)
	if tossedStatus.SSOCheckURL != "/auth/sso" {
		t.Fatalf("unprefixed visical_sso_checked must be ignored in production, got %+v", tossedStatus)
	}

	hostStatusReq := httptest.NewRequest(http.MethodGet, appOrigin+"/api/v1/auth/status", nil)
	hostStatusReq.AddCookie(checkedCookie)
	hostStatusRec := httptest.NewRecorder()
	handler.ServeHTTP(hostStatusRec, hostStatusReq)
	var hostStatus struct {
		SSOCheckURL string `json:"sso_check_url"`
	}
	_ = json.Unmarshal(hostStatusRec.Body.Bytes(), &hostStatus)
	if hostStatus.SSOCheckURL != "" {
		t.Fatalf("__Host-visical_sso_checked must suppress sso_check_url, got %+v", hostStatus)
	}

	// 3. Sign in, verify cross-origin logout gets 403, then verify valid logout returns Grid signout_url and sets cooldown cookie.
	loginReq := httptest.NewRequest(http.MethodPost, appOrigin+"/api/v1/auth/login", bytes.NewBufferString(`{"email":"prod@example.com","password":"pw"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var sessCookie *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == "__Host-visical_session" {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatal("expected __Host-visical_session")
	}

	badLogoutReq := httptest.NewRequest(http.MethodPost, appOrigin+"/api/v1/auth/logout", nil)
	badLogoutReq.Header.Set("Origin", "https://drive.visioffice.app")
	badLogoutReq.AddCookie(sessCookie)
	badLogoutRec := httptest.NewRecorder()
	handler.ServeHTTP(badLogoutRec, badLogoutReq)
	if badLogoutRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin logout, got %d", badLogoutRec.Code)
	}

	logoutReq := httptest.NewRequest(http.MethodPost, appOrigin+"/api/v1/auth/logout", nil)
	logoutReq.Header.Set("Origin", appOrigin)
	logoutReq.Header.Set("Sec-Fetch-Site", "same-origin")
	logoutReq.AddCookie(sessCookie)
	logoutRec := httptest.NewRecorder()
	handler.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d %s", logoutRec.Code, logoutRec.Body.String())
	}
	var logoutBody struct {
		OK         bool   `json:"ok"`
		SignoutURL string `json:"signout_url"`
	}
	_ = json.Unmarshal(logoutRec.Body.Bytes(), &logoutBody)
	wantSignout := grid.URL + "/oidc/signout?client_id=vgc_prod_test&return_to=" + url.QueryEscape(appOrigin+"/")
	if !logoutBody.OK || logoutBody.SignoutURL != wantSignout {
		t.Fatalf("expected signout_url %q, got %+v", wantSignout, logoutBody)
	}
	var sawLogoutCooldown bool
	for _, c := range logoutRec.Result().Cookies() {
		if c.Name == "__Host-visical_sso_checked" && c.MaxAge > 0 {
			sawLogoutCooldown = true
		}
	}
	if !sawLogoutCooldown {
		t.Fatalf("expected logout to set __Host-visical_sso_checked cooldown cookie")
	}

	// 4. Sign in again and verify POST /api/v1/auth/logout-all also returns signout_url.
	loginReq2 := httptest.NewRequest(http.MethodPost, appOrigin+"/api/v1/auth/login", bytes.NewBufferString(`{"email":"prod@example.com","password":"pw"}`))
	loginReq2.Header.Set("Content-Type", "application/json")
	loginRec2 := httptest.NewRecorder()
	handler.ServeHTTP(loginRec2, loginReq2)
	var sessCookie2 *http.Cookie
	for _, c := range loginRec2.Result().Cookies() {
		if c.Name == "__Host-visical_session" {
			sessCookie2 = c
		}
	}
	logoutAllReq := httptest.NewRequest(http.MethodPost, appOrigin+"/api/v1/auth/logout-all", nil)
	logoutAllReq.Header.Set("Origin", appOrigin)
	logoutAllReq.Header.Set("Sec-Fetch-Site", "same-origin")
	logoutAllReq.AddCookie(sessCookie2)
	logoutAllRec := httptest.NewRecorder()
	handler.ServeHTTP(logoutAllRec, logoutAllReq)
	if logoutAllRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout-all, got %d %s", logoutAllRec.Code, logoutAllRec.Body.String())
	}
	var logoutAllBody struct {
		OK         bool   `json:"ok"`
		SignoutURL string `json:"signout_url"`
	}
	_ = json.Unmarshal(logoutAllRec.Body.Bytes(), &logoutAllBody)
	if !logoutAllBody.OK || logoutAllBody.SignoutURL != wantSignout {
		t.Fatalf("expected logout-all signout_url %q, got %+v", wantSignout, logoutAllBody)
	}
}
