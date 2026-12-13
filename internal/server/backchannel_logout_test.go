package server_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
	"github.com/go-jose/go-jose/v4"
)

type bclMockIssuer struct {
	t      *testing.T
	key    *rsa.PrivateKey
	badKey *rsa.PrivateKey
	kid    string
	server *httptest.Server

	mu        sync.Mutex
	nextSub   string
	nextEmail string
	nextName  string
	nextSID   string
	codes     map[string]bclIssuedCode
}

type bclIssuedCode struct {
	sub       string
	email     string
	name      string
	sid       string
	nonce     string
	challenge string
}

func newBCLMockIssuer(t *testing.T, clientID, clientSecret string) *bclMockIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	badKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate bad rsa key: %v", err)
	}
	m := &bclMockIssuer{
		t:      t,
		key:    key,
		badKey: badKey,
		kid:    "bcl-key-1",
		codes:  make(map[string]bclIssuedCode),
	}

	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                                m.server.URL,
				"authorization_endpoint":                m.server.URL + "/oidc/authorize",
				"token_endpoint":                        m.server.URL + "/oidc/token",
				"jwks_uri":                              m.server.URL + "/oidc/jwks",
				"code_challenge_methods_supported":      []string{"S256"},
				"token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
				"backchannel_logout_supported":          true,
				"backchannel_logout_session_supported":  true,
			})
		case "/oidc/jwks":
			w.Header().Set("Content-Type", "application/json")
			jwk := jose.JSONWebKey{
				Key:       &m.key.PublicKey,
				KeyID:     m.kid,
				Algorithm: string(jose.RS256),
				Use:       "sig",
			}
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{jwk}})
		case "/oidc/authorize":
			q := r.URL.Query()
			m.mu.Lock()
			code := "code_" + m.nextSID
			m.codes[code] = bclIssuedCode{
				sub:       m.nextSub,
				email:     m.nextEmail,
				name:      m.nextName,
				sid:       m.nextSID,
				nonce:     q.Get("nonce"),
				challenge: q.Get("code_challenge"),
			}
			m.mu.Unlock()
			u, _ := url.Parse(q.Get("redirect_uri"))
			rq := u.Query()
			rq.Set("code", code)
			rq.Set("state", q.Get("state"))
			rq.Set("iss", m.server.URL)
			u.RawQuery = rq.Encode()
			http.Redirect(w, r, u.String(), http.StatusFound)
		case "/oidc/token":
			u, p, ok := r.BasicAuth()
			if !ok || u != clientID || p != clientSecret {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = r.ParseForm()
			code := r.PostFormValue("code")
			verifier := r.PostFormValue("code_verifier")
			m.mu.Lock()
			ic, found := m.codes[code]
			delete(m.codes, code)
			m.mu.Unlock()
			if !found {
				http.Error(w, "invalid_grant", http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256([]byte(verifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != ic.challenge {
				http.Error(w, "bad verifier", http.StatusBadRequest)
				return
			}
			now := time.Now().UTC()
			idTok := m.signJWT(m.key, "JWT", map[string]any{
				"iss":            m.server.URL,
				"sub":            ic.sub,
				"aud":            clientID,
				"iat":            now.Unix(),
				"exp":            now.Add(5 * time.Minute).Unix(),
				"nonce":          ic.nonce,
				"sid":            ic.sid,
				"email":          ic.email,
				"email_verified": true,
				"name":           ic.name,
			})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "at_dummy",
				"token_type":   "Bearer",
				"id_token":     idTok,
			})
		case "/api/apps/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":   "sub-rob",
				"email": "rob@example.com",
				"name":  "Rob",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	return m
}

func (m *bclMockIssuer) close() { m.server.Close() }

func (m *bclMockIssuer) setNextUser(sub, email, name, sid string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextSub = sub
	m.nextEmail = email
	m.nextName = name
	m.nextSID = sid
}

func (m *bclMockIssuer) signJWT(key *rsa.PrivateKey, typ string, claims map[string]any) string {
	m.t.Helper()
	opts := (&jose.SignerOptions{}).WithHeader(jose.HeaderKey("kid"), m.kid)
	if typ != "" {
		opts = opts.WithType(jose.ContentType(typ))
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, opts)
	if err != nil {
		m.t.Fatalf("new signer: %v", err)
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		m.t.Fatalf("marshal claims: %v", err)
	}
	obj, err := signer.Sign(raw)
	if err != nil {
		m.t.Fatalf("sign jwt: %v", err)
	}
	compact, err := obj.CompactSerialize()
	if err != nil {
		m.t.Fatalf("serialize jwt: %v", err)
	}
	return compact
}

func (m *bclMockIssuer) signHS256(claims map[string]any) string {
	m.t.Helper()
	opts := (&jose.SignerOptions{}).WithType(jose.ContentType("logout+jwt"))
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte("0123456789abcdef0123456789abcdef")}, opts)
	if err != nil {
		m.t.Fatalf("new hs256 signer: %v", err)
	}
	raw, _ := json.Marshal(claims)
	obj, err := signer.Sign(raw)
	if err != nil {
		m.t.Fatalf("sign hs256: %v", err)
	}
	compact, _ := obj.CompactSerialize()
	return compact
}

func postBackchannelLogout(t *testing.T, appURL, rawToken string) *http.Response {
	t.Helper()
	form := url.Values{}
	if rawToken != "" {
		form.Set("logout_token", rawToken)
	}
	req, err := http.NewRequest(http.MethodPost, appURL+"/auth/backchannel-logout", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post backchannel logout: %v", err)
	}
	return resp
}

func TestBackchannelLogoutBySIDBySubAndSignoutRedirect(t *testing.T) {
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

	const (
		clientID     = "vgc_bcl_test"
		clientSecret = "sec_bcl_test"
	)
	mock := newBCLMockIssuer(t, clientID, clientSecret)
	defer mock.close()

	var srv *server.Server
	appServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.Handler().ServeHTTP(w, r)
	}))
	appServer.Start()
	defer appServer.Close()

	mgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:        mock.server.URL,
		OIDCClientID:      clientID,
		OIDCClientSecret:  clientSecret,
		TrustedAuth:       true,
		TrustedHTTPClient: mock.server.Client(),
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

	ssoSignIn := func(sub, email, name, sid string) *http.Client {
		mock.setNextUser(sub, email, name, sid)
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		res, err := c.Get(appServer.URL + "/auth/sso?return=/calendar")
		if err != nil {
			t.Fatalf("sso sign in (%s): %v", sid, err)
		}
		res.Body.Close()
		me, err := c.Get(appServer.URL + "/api/v1/me")
		if err != nil || me.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 /api/v1/me for %s, got err=%v status=%v", sid, err, me)
		}
		me.Body.Close()
		return c
	}

	assertMeStatus := func(label string, c *http.Client, want int) {
		t.Helper()
		res, err := c.Get(appServer.URL + "/api/v1/me")
		if err != nil {
			t.Fatalf("%s GET /api/v1/me: %v", label, err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s GET /api/v1/me = %d, want %d", label, res.StatusCode, want)
		}
	}

	browserA := ssoSignIn("sub-rob", "rob@example.com", "Rob", "sid-browser-a")
	browserB := ssoSignIn("sub-rob", "rob@example.com", "Rob", "sid-browser-b")
	browserC := ssoSignIn("sub-alice", "alice@example.com", "Alice", "sid-browser-c")

	// 1. Valid logout_token with sid-browser-a ends ONLY browserA.
	now := time.Now().UTC()
	tokA := mock.signJWT(mock.key, "logout+jwt", map[string]any{
		"iss":    mock.server.URL,
		"sub":    "sub-rob",
		"aud":    clientID,
		"iat":    now.Unix(),
		"exp":    now.Add(2 * time.Minute).Unix(),
		"jti":    "jti-sid-a-1",
		"sid":    "sid-browser-a",
		"events": map[string]any{auth.BackchannelLogoutEventURI: map[string]any{}},
	})
	resp := postBackchannelLogout(t, appServer.URL, tokA)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid sid logout: got %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("expected Cache-Control: no-store, got %q", resp.Header.Get("Cache-Control"))
	}

	assertMeStatus("browserA after sid-a logout", browserA, http.StatusUnauthorized)
	assertMeStatus("browserB after sid-a logout", browserB, http.StatusOK)
	assertMeStatus("browserC after sid-a logout", browserC, http.StatusOK)

	// 2. Replaying the exact same jti must be refused with 400.
	resp = postBackchannelLogout(t, appServer.URL, tokA)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("replayed jti: got %d, want 400", resp.StatusCode)
	}

	// 3. Also sign in browserD for sub-rob via headless login (no sid), then send no-sid logout_token -> ends BOTH browserB and browserD, leaves browserC intact.
	jarD, _ := cookiejar.New(nil)
	browserD := &http.Client{Jar: jarD}
	loginRes, err := browserD.Post(appServer.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"email":"rob@example.com","password":"pw"}`))
	if err != nil || loginRes.StatusCode != http.StatusOK {
		t.Fatalf("browserD login failed: err=%v status=%v", err, loginRes)
	}
	loginRes.Body.Close()
	assertMeStatus("browserD before sub logout", browserD, http.StatusOK)

	tokAllRob := mock.signJWT(mock.key, "logout+jwt", map[string]any{
		"iss":    mock.server.URL,
		"sub":    "sub-rob",
		"aud":    []string{"other-app", clientID}, // array aud must also verify
		"iat":    now.Unix(),
		"exp":    now.Add(2 * time.Minute).Unix(),
		"jti":    "jti-sub-rob-all",
		"events": map[string]any{auth.BackchannelLogoutEventURI: map[string]any{}},
	})
	resp = postBackchannelLogout(t, appServer.URL, tokAllRob)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("no-sid sub logout: got %d, want 200", resp.StatusCode)
	}

	assertMeStatus("browserB after no-sid sub logout", browserB, http.StatusUnauthorized)
	assertMeStatus("browserD after no-sid sub logout", browserD, http.StatusUnauthorized)
	assertMeStatus("browserC (other user) after sub-rob logout", browserC, http.StatusOK)

	// 4. Sign out ends local session and returns {issuer}/oidc/signout?client_id=...&return_to={AppURL}/
	outRes, err := browserC.Post(appServer.URL+"/api/v1/auth/logout", "application/json", nil)
	if err != nil || outRes.StatusCode != http.StatusOK {
		t.Fatalf("logout failed: err=%v status=%v", err, outRes)
	}
	var outBody struct {
		OK         bool   `json:"ok"`
		SignoutURL string `json:"signout_url"`
	}
	_ = json.NewDecoder(outRes.Body).Decode(&outBody)
	outRes.Body.Close()
	wantSignout := mock.server.URL + "/oidc/signout?client_id=" + clientID + "&return_to=" + url.QueryEscape(appServer.URL+"/")
	if !outBody.OK || outBody.SignoutURL != wantSignout {
		t.Fatalf("unexpected signout_url: got %+v, want %q", outBody, wantSignout)
	}
	assertMeStatus("browserC after logout", browserC, http.StatusUnauthorized)
}

func TestBackchannelLogoutRejectsInvalidTokens(t *testing.T) {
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

	const (
		clientID     = "vgc_bcl_invalid"
		clientSecret = "sec_bcl_invalid"
	)
	mock := newBCLMockIssuer(t, clientID, clientSecret)
	defer mock.close()

	var srv *server.Server
	appServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.Handler().ServeHTTP(w, r)
	}))
	appServer.Start()
	defer appServer.Close()

	mgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:        mock.server.URL,
		OIDCClientID:      clientID,
		OIDCClientSecret:  clientSecret,
		TrustedAuth:       true,
		TrustedHTTPClient: mock.server.Client(),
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

	// Establish an active session that must survive all rejected tokens.
	mock.setNextUser("sub-rob", "rob@example.com", "Rob", "sid-keep-alive")
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	r0, err := browser.Get(appServer.URL + "/auth/sso?return=/")
	if err != nil {
		t.Fatalf("sso: %v", err)
	}
	r0.Body.Close()

	now := time.Now().UTC()
	baseClaims := func(jti string) map[string]any {
		return map[string]any{
			"iss":    mock.server.URL,
			"sub":    "sub-rob",
			"aud":    clientID,
			"iat":    now.Unix(),
			"exp":    now.Add(2 * time.Minute).Unix(),
			"jti":    jti,
			"sid":    "sid-keep-alive",
			"events": map[string]any{auth.BackchannelLogoutEventURI: map[string]any{}},
		}
	}

	cases := []struct {
		name  string
		token string
	}{
		{"empty token", ""},
		{"garbage token", "not-a-jwt"},
		{"wrong aud", func() string {
			c := baseClaims("jti-wrong-aud")
			c["aud"] = "vgc_other_client"
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"wrong iss", func() string {
			c := baseClaims("jti-wrong-iss")
			c["iss"] = "https://evil.example"
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"wrong typ JWT", mock.signJWT(mock.key, "JWT", baseClaims("jti-wrong-typ"))},
		{"missing typ", mock.signJWT(mock.key, "", baseClaims("jti-no-typ"))},
		{"expired", func() string {
			c := baseClaims("jti-expired")
			c["iat"] = now.Add(-5 * time.Minute).Unix()
			c["exp"] = now.Add(-10 * time.Second).Unix()
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"future iat", func() string {
			c := baseClaims("jti-future-iat")
			c["iat"] = now.Add(3 * time.Minute).Unix()
			c["exp"] = now.Add(5 * time.Minute).Unix()
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"bad signature", mock.signJWT(mock.badKey, "logout+jwt", baseClaims("jti-bad-sig"))},
		{"hs256 alg rejected", mock.signHS256(baseClaims("jti-hs256"))},
		{"missing events", func() string {
			c := baseClaims("jti-no-events")
			delete(c, "events")
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"non-object event value", func() string {
			c := baseClaims("jti-bad-event")
			c["events"] = map[string]any{auth.BackchannelLogoutEventURI: true}
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"nonce present", func() string {
			c := baseClaims("jti-has-nonce")
			c["nonce"] = "forbidden"
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"neither sub nor sid", func() string {
			c := baseClaims("jti-no-sub-sid")
			delete(c, "sub")
			delete(c, "sid")
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
		{"missing jti", func() string {
			c := baseClaims("")
			delete(c, "jti")
			return mock.signJWT(mock.key, "logout+jwt", c)
		}()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := postBackchannelLogout(t, appServer.URL, tc.token)
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("%s: got %d, want 400", tc.name, resp.StatusCode)
			}
			if !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
				t.Fatalf("%s: expected Cache-Control: no-store, got %q", tc.name, resp.Header.Get("Cache-Control"))
			}
		})
	}

	// Token passed only in query string (not POST form body) must also be refused with 400.
	validTok := mock.signJWT(mock.key, "logout+jwt", baseClaims("jti-query-only"))
	qReq, _ := http.NewRequest(http.MethodPost, appServer.URL+"/auth/backchannel-logout?logout_token="+url.QueryEscape(validTok), nil)
	qResp, err := http.DefaultClient.Do(qReq)
	if err != nil {
		t.Fatalf("query-only request: %v", err)
	}
	qResp.Body.Close()
	if qResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("query-only logout_token: got %d, want 400", qResp.StatusCode)
	}

	// The active session MUST still be valid after every invalid attempt.
	me, err := browser.Get(appServer.URL + "/api/v1/me")
	if err != nil || me.StatusCode != http.StatusOK {
		t.Fatalf("active session should survive invalid logout tokens: err=%v status=%v", err, me)
	}
	me.Body.Close()
}
