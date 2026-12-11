package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

type oauthTestEnv struct {
	t           *testing.T
	ctx         context.Context
	dbPath      string
	encKeyHex   string
	st          store.Store
	eng         *core.Engine
	authMgr     *auth.Manager
	srv         *server.Server
	ts          *httptest.Server
	now         time.Time
	nowMu       sync.Mutex
	browserJar  *cookiejar.Jar
	browser     *http.Client
	clientID    string
	clientSec   string
	redirectURI string
}

func newOAuthTestEnv(t *testing.T, production bool) *oauthTestEnv {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "oauth_test.db")
	// Fixed 64-char hex encryption key so restarted instances can decrypt grace payloads.
	encKeyHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	env := &oauthTestEnv{
		t:           t,
		ctx:         ctx,
		dbPath:      dbPath,
		encKeyHex:   encKeyHex,
		now:         time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC),
		redirectURI: "https://mail.visioffice.app/api/visical/oauth/callback",
	}
	env.start(production)

	// Provision local owner account & sign in browser.
	jar, _ := cookiejar.New(nil)
	env.browserJar = jar
	env.browser = &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	setupBody, _ := json.Marshal(map[string]string{
		"email":    "robert@example.com",
		"name":     "Robert",
		"slug":     "robert",
		"password": "super-secret-password",
		"timezone": "UTC",
	})
	resp, err := env.browser.Post(env.ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewReader(setupBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	// Register Visi Mail OAuth client.
	env.clientID = "vco_visimail_test"
	env.clientSec = "vcs_visimail_super_secret_0123456789abcdef"
	cli := &store.OAuthClient{
		ClientID:         env.clientID,
		ClientSecretHash: auth.HashToken(env.clientSec),
		Name:             "Visi Mail",
		RedirectURIs: []string{
			env.redirectURI,
			"http://localhost:8080/api/visical/oauth/callback",
		},
		AllowedScopes: "calendar:read calendar:write",
	}
	if err := env.st.CreateOAuthClient(ctx, cli); err != nil {
		t.Fatalf("CreateOAuthClient: %v", err)
	}
	return env
}

func (e *oauthTestEnv) start(production bool) {
	st, err := store.OpenSQLite(e.dbPath)
	if err != nil {
		e.t.Fatalf("OpenSQLite: %v", err)
	}
	eng, err := core.NewEngine(e.ctx)
	if err != nil {
		e.t.Fatalf("NewEngine: %v", err)
	}
	box, err := crypto.NewBox(e.encKeyHex)
	if err != nil {
		e.t.Fatalf("NewBox: %v", err)
	}
	nowFn := func() time.Time {
		e.nowMu.Lock()
		defer e.nowMu.Unlock()
		return e.now
	}
	authMgr, err := auth.NewManager(e.ctx, st, auth.Config{
		PublicOrigin: "https://app.visical.app",
		Production:   production,
		Now:          nowFn,
	})
	if err != nil {
		e.t.Fatalf("NewManager: %v", err)
	}
	srv := server.New(st, eng, authMgr, server.Config{
		PublicURL:     "https://visical.app",
		AppURL:        "https://app.visical.app",
		Production:    production,
		EncryptionBox: box,
	})
	srv.SetNowFunc(nowFn)
	ts := httptest.NewServer(srv.Handler())

	e.st = st
	e.eng = eng
	e.authMgr = authMgr
	e.srv = srv
	e.ts = ts
}

func (e *oauthTestEnv) stop() {
	if e.ts != nil {
		e.ts.Close()
	}
	if e.authMgr != nil {
		e.authMgr.Close()
	}
	if e.eng != nil {
		_ = e.eng.Close(e.ctx)
	}
	if e.st != nil {
		_ = e.st.Close()
	}
}

func (e *oauthTestEnv) restart(production bool) {
	oldCookies := e.browserJar.Cookies(mustParseURL(e.t, e.ts.URL))
	e.stop()
	e.start(production)
	e.browserJar.SetCookies(mustParseURL(e.t, e.ts.URL), oldCookies)
}

func (e *oauthTestEnv) advance(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func pkcePair(verifier string) (string, string) {
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

var hiddenInputRe = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)"`)

func extractHiddenForm(body string) url.Values {
	v := url.Values{}
	for _, m := range hiddenInputRe.FindAllStringSubmatch(body, -1) {
		v.Set(m[1], m[2])
	}
	return v
}

func (e *oauthTestEnv) authorizeAndApprove(scope, state, verifier string) (code string, consentShown bool, redirectLoc *url.URL) {
	e.t.Helper()
	_, challenge := pkcePair(verifier)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", e.clientID)
	q.Set("redirect_uri", e.redirectURI)
	q.Set("scope", scope)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")

	resp, err := e.browser.Get(e.ts.URL + "/oauth/authorize?" + q.Encode())
	if err != nil {
		e.t.Fatalf("GET /oauth/authorize: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode == http.StatusFound {
		loc, err := url.Parse(resp.Header.Get("Location"))
		if err != nil {
			e.t.Fatalf("parse redirect Location: %v", err)
		}
		return loc.Query().Get("code"), false, loc
	}
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("expected 200 consent page or 302 skip, got %d: %s", resp.StatusCode, string(raw))
	}
	consentShown = true
	form := extractHiddenForm(string(raw))
	form.Set("decision", "approve")

	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postResp, err := e.browser.Do(req)
	if err != nil {
		e.t.Fatalf("POST /oauth/authorize: %v", err)
	}
	postBody, _ := io.ReadAll(postResp.Body)
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusFound {
		e.t.Fatalf("expected 302 from consent POST, got %d: %s", postResp.StatusCode, string(postBody))
	}
	loc, err := url.Parse(postResp.Header.Get("Location"))
	if err != nil {
		e.t.Fatalf("parse consent redirect Location: %v", err)
	}
	return loc.Query().Get("code"), consentShown, loc
}

func (e *oauthTestEnv) tokenRequest(form url.Values, withBasic bool) (*http.Response, map[string]any) {
	e.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if withBasic {
		req.SetBasicAuth(e.clientID, e.clientSec)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("POST /oauth/token: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func (e *oauthTestEnv) exchangeCode(code, verifier string) (*http.Response, map[string]any) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", e.redirectURI)
	form.Set("code_verifier", verifier)
	return e.tokenRequest(form, true)
}

func (e *oauthTestEnv) refreshToken(rt string) (*http.Response, map[string]any) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", rt)
	return e.tokenRequest(form, true)
}

func (e *oauthTestEnv) apiCall(method, path, bearer string, body any) (*http.Response, map[string]any) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func TestOAuthMetadataAndIssuer(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	resp, meta := env.apiCall(http.MethodGet, "/.well-known/oauth-authorization-server", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metadata status=%d", resp.StatusCode)
	}
	if meta["issuer"] != "https://app.visical.app" {
		t.Fatalf("unexpected issuer: %v", meta["issuer"])
	}
	if meta["authorization_endpoint"] != "https://app.visical.app/oauth/authorize" ||
		meta["token_endpoint"] != "https://app.visical.app/oauth/token" ||
		meta["revocation_endpoint"] != "https://app.visical.app/oauth/revoke" {
		t.Fatalf("unexpected endpoints: %+v", meta)
	}
	if meta["authorization_response_iss_parameter_supported"] != true {
		t.Fatalf("expected authorization_response_iss_parameter_supported=true, got %+v", meta)
	}
}

func TestOAuthPKCEAndRedirectURIAndIss(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	verifier, challenge := pkcePair("pkce-verifier-0123456789abcdefghijklmnopqrstuvwxyzABCDEF")

	// 1. Non-exact redirect_uri is rejected directly with 400 and NO Location redirect.
	for _, badURI := range []string{
		env.redirectURI + "/extra",
		env.redirectURI + "?foo=1",
		"https://evil.example/callback",
		"https://mail.visioffice.app/api/visical/oauth/callbac",
	} {
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {env.clientID},
			"redirect_uri":          {badURI},
			"scope":                 {"calendar:read"},
			"state":                 {"st1"},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		resp, err := env.browser.Get(env.ts.URL + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatalf("bad redirect get: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad redirect %q: expected 400, got %d", badURI, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			t.Fatalf("bad redirect %q must NOT redirect, got Location=%q", badURI, loc)
		}
	}

	// 2. PKCE plain is rejected with error redirect + iss.
	qPlain := url.Values{
		"response_type":         {"code"},
		"client_id":             {env.clientID},
		"redirect_uri":          {env.redirectURI},
		"scope":                 {"calendar:read"},
		"state":                 {"st-plain"},
		"code_challenge":        {verifier},
		"code_challenge_method": {"plain"},
	}
	resp, err := env.browser.Get(env.ts.URL + "/oauth/authorize?" + qPlain.Encode())
	if err != nil {
		t.Fatalf("plain PKCE get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 error redirect for plain PKCE, got %d", resp.StatusCode)
	}
	loc := mustParseURL(t, resp.Header.Get("Location"))
	if loc.Query().Get("error") != "invalid_request" ||
		loc.Query().Get("state") != "st-plain" ||
		loc.Query().Get("iss") != "https://app.visical.app" {
		t.Fatalf("unexpected plain PKCE error redirect: %s", loc.String())
	}

	// 3. Missing code_challenge is rejected with error redirect + iss.
	qMissing := url.Values{
		"response_type": {"code"},
		"client_id":     {env.clientID},
		"redirect_uri":  {env.redirectURI},
		"scope":         {"calendar:read"},
		"state":         {"st-no-pkce"},
	}
	resp, err = env.browser.Get(env.ts.URL + "/oauth/authorize?" + qMissing.Encode())
	if err != nil {
		t.Fatalf("missing PKCE get: %v", err)
	}
	resp.Body.Close()
	loc = mustParseURL(t, resp.Header.Get("Location"))
	if loc.Query().Get("error") != "invalid_request" || loc.Query().Get("iss") != "https://app.visical.app" {
		t.Fatalf("expected invalid_request + iss for missing PKCE, got %s", loc.String())
	}

	// 4. Success redirect carries iss; missing or wrong verifier fails at /oauth/token.
	code, shown, successLoc := env.authorizeAndApprove("calendar:read", "st-ok", verifier)
	if !shown || code == "" {
		t.Fatalf("expected consent shown and code issued, shown=%v code=%q", shown, code)
	}
	if successLoc.Query().Get("iss") != "https://app.visical.app" || successLoc.Query().Get("state") != "st-ok" {
		t.Fatalf("success redirect missing iss/state: %s", successLoc.String())
	}

	// Missing verifier -> 400 invalid_request.
	formNoVerifier := url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {code},
		"redirect_uri": {env.redirectURI},
	}
	tokResp, tokOut := env.tokenRequest(formNoVerifier, true)
	if tokResp.StatusCode != http.StatusBadRequest || tokOut["error"] != "invalid_request" {
		t.Fatalf("missing verifier: expected 400 invalid_request, got %d %+v", tokResp.StatusCode, tokOut)
	}

	// Wrong verifier -> 400 invalid_grant.
	tokResp, tokOut = env.exchangeCode(code, "wrong-verifier-0123456789abcdefghijklmnopqrstuvwxyzABCDEF")
	if tokResp.StatusCode != http.StatusBadRequest || tokOut["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier: expected 400 invalid_grant, got %d %+v", tokResp.StatusCode, tokOut)
	}

	// Valid verifier succeeds.
	tokResp, tokOut = env.exchangeCode(code, verifier)
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("valid exchange failed: %d %+v", tokResp.StatusCode, tokOut)
	}
	accessToken := tokOut["access_token"].(string)
	if !strings.HasPrefix(accessToken, "vc_at_") || !strings.HasPrefix(tokOut["refresh_token"].(string), "vc_rt_") {
		t.Fatalf("expected vc_at_ / vc_rt_ prefixes: %+v", tokOut)
	}

	// 5. Reusing the authorization code revokes the tokens it issued!
	replayResp, replayOut := env.exchangeCode(code, verifier)
	if replayResp.StatusCode != http.StatusBadRequest || replayOut["error"] != "invalid_grant" {
		t.Fatalf("reused code should fail with 400 invalid_grant, got %d %+v", replayResp.StatusCode, replayOut)
	}
	meResp, meOut := env.apiCall(http.MethodGet, "/api/v1/me", accessToken, nil)
	if meResp.StatusCode != http.StatusUnauthorized || meOut["error"] != "invalid_token" {
		t.Fatalf("access token from reused code should be immediately revoked (401 invalid_token), got %d %+v", meResp.StatusCode, meOut)
	}
}

func TestOAuthClientSecretInBodyRejected(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	verifier := "body-secret-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	code, _, _ := env.authorizeAndApprove("calendar:read", "st-sec", verifier)

	// 1. client_secret in form body (even with Basic header) -> 400 invalid_request.
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {env.redirectURI},
		"code_verifier": {verifier},
		"client_id":     {env.clientID},
		"client_secret": {env.clientSec},
	}
	resp, out := env.tokenRequest(form, true)
	if resp.StatusCode != http.StatusBadRequest || out["error"] != "invalid_request" {
		t.Fatalf("form client_secret should be rejected with 400 invalid_request, got %d %+v", resp.StatusCode, out)
	}

	// 2. client_secret in form body without Basic header -> 400 invalid_request.
	resp, out = env.tokenRequest(form, false)
	if resp.StatusCode != http.StatusBadRequest || out["error"] != "invalid_request" {
		t.Fatalf("form-only client_secret should be rejected with 400 invalid_request, got %d %+v", resp.StatusCode, out)
	}

	// 3. client_secret in JSON body -> 400 invalid_request.
	jsonBody, _ := json.Marshal(map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"redirect_uri":  env.redirectURI,
		"code_verifier": verifier,
		"client_secret": env.clientSec,
	})
	req, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/oauth/token", bytes.NewReader(jsonBody))
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(env.clientID, env.clientSec)
	jResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("json token request: %v", err)
	}
	var jOut map[string]any
	_ = json.NewDecoder(jResp.Body).Decode(&jOut)
	jResp.Body.Close()
	if jResp.StatusCode != http.StatusBadRequest || jOut["error"] != "invalid_request" {
		t.Fatalf("JSON client_secret should be rejected with 400 invalid_request, got %d %+v", jResp.StatusCode, jOut)
	}
}

func TestOAuthRefreshRotationAndGraceWindow(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	verifier := "refresh-grace-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	code, _, _ := env.authorizeAndApprove("calendar:read calendar:write", "st-rot", verifier)
	resp, tok1 := env.exchangeCode(code, verifier)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initial exchange failed: %d %+v", resp.StatusCode, tok1)
	}
	rt1 := tok1["refresh_token"].(string)

	// 1. Two concurrent refreshes at the same moment within the 10-second grace window
	// both succeed and receive the EXACT SAME new (access_token, refresh_token) pair!
	type refreshRes struct {
		status int
		body   map[string]any
	}
	results := make([]refreshRes, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func(idx int) {
			defer wg.Done()
			r, out := env.refreshToken(rt1)
			results[idx] = refreshRes{status: r.StatusCode, body: out}
		}(i)
	}
	wg.Wait()

	if results[0].status != http.StatusOK || results[1].status != http.StatusOK {
		t.Fatalf("both concurrent refreshes within grace window should succeed: r0=%+v r1=%+v", results[0], results[1])
	}
	at2 := results[0].body["access_token"].(string)
	rt2 := results[0].body["refresh_token"].(string)
	if results[1].body["access_token"] != at2 || results[1].body["refresh_token"] != rt2 {
		t.Fatalf("concurrent grace refresh must return the exact same pair: r0=%+v r1=%+v", results[0].body, results[1].body)
	}
	if rt2 == rt1 {
		t.Fatalf("refresh token must rotate")
	}

	// Rotate cleanly using rt2 -> gets (at3, rt3).
	env.advance(5 * time.Second)
	r3, tok3 := env.refreshToken(rt2)
	if r3.StatusCode != http.StatusOK {
		t.Fatalf("refresh with rt2 failed: %d %+v", r3.StatusCode, tok3)
	}
	at3 := tok3["access_token"].(string)
	rt3 := tok3["refresh_token"].(string)

	// Verify at3 works right now.
	meResp, _ := env.apiCall(http.MethodGet, "/api/v1/me", at3, nil)
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("at3 should be valid, got %d", meResp.StatusCode)
	}

	// 2. Advance past the 10-second grace window (11s) -> replaying rt2 fails AND revokes the entire grant!
	env.advance(11 * time.Second)
	replayResp, replayOut := env.refreshToken(rt2)
	if replayResp.StatusCode != http.StatusBadRequest || replayOut["error"] != "invalid_grant" {
		t.Fatalf("replay of rt2 after grace window must fail with 400 invalid_grant, got %d %+v", replayResp.StatusCode, replayOut)
	}

	// Both at3 and rt3 must now be revoked immediately!
	meAfter, meOut := env.apiCall(http.MethodGet, "/api/v1/me", at3, nil)
	if meAfter.StatusCode != http.StatusUnauthorized || meOut["error"] != "invalid_token" {
		t.Fatalf("at3 should be revoked after refresh replay, got %d %+v", meAfter.StatusCode, meOut)
	}
	rt3Resp, rt3Out := env.refreshToken(rt3)
	if rt3Resp.StatusCode != http.StatusBadRequest || rt3Out["error"] != "invalid_grant" {
		t.Fatalf("rt3 should be revoked after refresh replay, got %d %+v", rt3Resp.StatusCode, rt3Out)
	}
}

func TestOAuthConsentLifecycle(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	v1 := "consent-v1-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHI"
	// 1. First connect with calendar:read -> shows consent card.
	code1, shown1, _ := env.authorizeAndApprove("calendar:read", "st-1", v1)
	if !shown1 || code1 == "" {
		t.Fatalf("first connect must show consent card: shown=%v code=%q", shown1, code1)
	}

	// 2. Re-authorizing same client with same scope -> SKIPS consent card.
	v2 := "consent-v2-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHI"
	code2, shown2, loc2 := env.authorizeAndApprove("calendar:read", "st-2", v2)
	if shown2 || code2 == "" {
		t.Fatalf("re-auth with same scopes must skip consent card: shown=%v code=%q", shown2, code2)
	}
	if loc2.Query().Get("iss") != "https://app.visical.app" {
		t.Fatalf("skip-consent redirect missing iss: %s", loc2.String())
	}

	// 3. Re-authorizing with GROWING scopes (calendar:read calendar:write) -> shows consent card again!
	v3 := "consent-v3-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHI"
	code3, shown3, _ := env.authorizeAndApprove("calendar:read calendar:write", "st-3", v3)
	if !shown3 || code3 == "" {
		t.Fatalf("growing scopes must show consent card again: shown=%v code=%q", shown3, code3)
	}

	// 4. Re-authorizing again with fewer scopes (calendar:read) -> skips consent card!
	v4 := "consent-v4-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHI"
	code4, shown4, _ := env.authorizeAndApprove("calendar:read", "st-4", v4)
	if shown4 || code4 == "" {
		t.Fatalf("re-auth with fewer scopes must skip consent card: shown=%v code=%q", shown4, code4)
	}
}

func TestOAuthRevocationFromBothSides(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	// Side A: Mail revokes via POST /oauth/revoke (RFC 7009).
	v1 := "revoke-mail-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGH"
	code1, _, _ := env.authorizeAndApprove("calendar:read", "st-r1", v1)
	_, tok1 := env.exchangeCode(code1, v1)
	at1 := tok1["access_token"].(string)
	rt1 := tok1["refresh_token"].(string)

	meResp, _ := env.apiCall(http.MethodGet, "/api/v1/me", at1, nil)
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("at1 should work before revoke, got %d", meResp.StatusCode)
	}

	revForm := url.Values{"token": {rt1}}
	revReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/oauth/revoke", strings.NewReader(revForm.Encode()))
	revReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	revReq.SetBasicAuth(env.clientID, env.clientSec)
	revResp, err := http.DefaultClient.Do(revReq)
	if err != nil || revResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /oauth/revoke failed: err=%v resp=%v", err, revResp)
	}
	revResp.Body.Close()

	// Access token stops working immediately!
	meAfter, meOut := env.apiCall(http.MethodGet, "/api/v1/me", at1, nil)
	if meAfter.StatusCode != http.StatusUnauthorized || meOut["error"] != "invalid_token" {
		t.Fatalf("access token must fail immediately after /oauth/revoke, got %d %+v", meAfter.StatusCode, meOut)
	}

	// Side B: User revokes from VisiCal Settings -> Connected apps (DELETE /api/v1/oauth/grants/{id}).
	v2 := "revoke-host-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGH"
	code2, shown2, _ := env.authorizeAndApprove("calendar:read calendar:write", "st-r2", v2)
	if !shown2 {
		t.Fatalf("reconnecting after revocation must show consent card again")
	}
	_, tok2 := env.exchangeCode(code2, v2)
	at2 := tok2["access_token"].(string)

	// List grants as signed-in host.
	gResp, err := env.browser.Get(env.ts.URL + "/api/v1/oauth/grants")
	if err != nil || gResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/oauth/grants failed: err=%v resp=%v", err, gResp)
	}
	var gOut struct {
		Grants []store.OAuthGrant `json:"grants"`
	}
	_ = json.NewDecoder(gResp.Body).Decode(&gOut)
	gResp.Body.Close()
	if len(gOut.Grants) != 1 || gOut.Grants[0].ClientName != "Visi Mail" {
		t.Fatalf("expected 1 Visi Mail grant, got %+v", gOut.Grants)
	}

	// Delete grant from Settings.
	delReq, _ := http.NewRequest(http.MethodDelete, env.ts.URL+"/api/v1/oauth/grants/"+gOut.Grants[0].ID, nil)
	delResp, err := env.browser.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/v1/oauth/grants failed: err=%v resp=%v", err, delResp)
	}
	delResp.Body.Close()

	// Access token stops working immediately!
	meAfter2, meOut2 := env.apiCall(http.MethodGet, "/api/v1/me", at2, nil)
	if meAfter2.StatusCode != http.StatusUnauthorized || meOut2["error"] != "invalid_token" {
		t.Fatalf("access token must fail immediately after host grant revoke, got %d %+v", meAfter2.StatusCode, meOut2)
	}
}

func TestOAuthScopesAndMailAPIContract(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	// 1. Read-only token (calendar:read)
	vRead := "scope-read-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHI"
	codeR, _, _ := env.authorizeAndApprove("calendar:read", "st-read", vRead)
	_, tokR := env.exchangeCode(codeR, vRead)
	atRead := tokR["access_token"].(string)

	// Allowed: GET /api/v1/me
	resp, meOut := env.apiCall(http.MethodGet, "/api/v1/me", atRead, nil)
	if resp.StatusCode != http.StatusOK || meOut["email"] != "robert@example.com" {
		t.Fatalf("GET /api/v1/me failed: %d %+v", resp.StatusCode, meOut)
	}

	// Allowed: GET /api/v1/slots/free (with formatted text block)
	qStart := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC).Unix()
	qEnd := time.Date(2026, 7, 8, 0, 0, 0, 0, time.UTC).Unix()
	resp, slotsOut := env.apiCall(http.MethodGet, "/api/v1/slots/free?duration_min=30&start="+strconv.FormatInt(qStart, 10)+"&end="+strconv.FormatInt(qEnd, 10), atRead, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/slots/free failed: %d %+v", resp.StatusCode, slotsOut)
	}
	if int(slotsOut["count"].(float64)) == 0 || strings.TrimSpace(slotsOut["text"].(string)) == "" {
		t.Fatalf("expected non-empty free slots and formatted text, got %+v", slotsOut)
	}

	// Allowed: POST /api/v1/slots/format (folded into calendar:read)
	resp, fmtOut := env.apiCall(http.MethodPost, "/api/v1/slots/format", atRead, map[string]any{
		"timezone": "UTC",
		"slots": []map[string]int64{
			{"start_utc": time.Date(2026, 7, 6, 14, 0, 0, 0, time.UTC).Unix(), "end_utc": time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC).Unix()},
		},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(fmtOut["text"].(string), "Jul 6") {
		t.Fatalf("POST /api/v1/slots/format with calendar:read failed: %d %+v", resp.StatusCode, fmtOut)
	}

	// Forbidden (403 insufficient_scope): RSVP, create event, and non-calendar endpoints (bookings).
	resp, rsvpDenied := env.apiCall(http.MethodPost, "/api/v1/invites/rsvp", atRead, map[string]any{
		"uid":       "test-uid@example.com",
		"status":    "accepted",
		"start_utc": time.Date(2026, 7, 6, 15, 0, 0, 0, time.UTC).Unix(),
		"end_utc":   time.Date(2026, 7, 6, 15, 30, 0, 0, time.UTC).Unix(),
	})
	if resp.StatusCode != http.StatusForbidden || rsvpDenied["error"] != "insufficient_scope" {
		t.Fatalf("read-only token must get 403 insufficient_scope on RSVP, got %d %+v", resp.StatusCode, rsvpDenied)
	}
	resp, createDenied := env.apiCall(http.MethodPost, "/api/v1/events", atRead, map[string]any{
		"title":     "Blocked",
		"start_utc": time.Date(2026, 7, 6, 15, 0, 0, 0, time.UTC).Unix(),
		"end_utc":   time.Date(2026, 7, 6, 15, 30, 0, 0, time.UTC).Unix(),
	})
	if resp.StatusCode != http.StatusForbidden || createDenied["error"] != "insufficient_scope" {
		t.Fatalf("read-only token must get 403 insufficient_scope on create event, got %d %+v", resp.StatusCode, createDenied)
	}
	resp, bookingsDenied := env.apiCall(http.MethodGet, "/api/v1/bookings", atRead, nil)
	if resp.StatusCode != http.StatusForbidden || bookingsDenied["error"] != "insufficient_scope" {
		t.Fatalf("OAuth token must get 403 insufficient_scope on /api/v1/bookings, got %d %+v", resp.StatusCode, bookingsDenied)
	}

	// Reject VisiGrid-like JWT bearer tokens with 401 invalid_token.
	resp, jwtOut := env.apiCall(http.MethodGet, "/api/v1/me", "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiIxMjMifQ.sig", nil)
	if resp.StatusCode != http.StatusUnauthorized || jwtOut["error"] != "invalid_token" {
		t.Fatalf("JWT bearer token must be rejected with 401 invalid_token, got %d %+v", resp.StatusCode, jwtOut)
	}

	// 2. Read + Write token (calendar:read calendar:write)
	vRW := "scope-rw-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJK"
	codeRW, _, _ := env.authorizeAndApprove("calendar:read calendar:write", "st-rw", vRW)
	_, tokRW := env.exchangeCode(codeRW, vRW)
	atRW := tokRW["access_token"].(string)

	// Create recurring invite series via POST /api/v1/invites/rsvp, then RSVP a single RECURRENCE-ID occurrence!
	seriesICS := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"UID:mail-series-100@example.com",
		"DTSTART:20260706T160000Z",
		"DTEND:20260706T170000Z",
		"RRULE:FREQ=WEEKLY;COUNT=3",
		"SUMMARY:Engineering Sync",
		"ORGANIZER;CN=Alice:mailto:alice@partner.io",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")
	resp, seriesResp := env.apiCall(http.MethodPost, "/api/v1/invites/rsvp", atRW, map[string]any{
		"ics":    seriesICS,
		"status": "accepted",
	})
	if resp.StatusCode != http.StatusOK || seriesResp["rsvp_status"] != "accepted" {
		t.Fatalf("series RSVP failed: %d %+v", resp.StatusCode, seriesResp)
	}

	// Now decline ONLY occurrence #2 (20260713T160000Z) by structured uid + recurrence_id!
	resp, occResp := env.apiCall(http.MethodPost, "/api/v1/invites/rsvp", atRW, map[string]any{
		"uid":           "mail-series-100@example.com",
		"recurrence_id": "20260713T160000Z",
		"status":        "declined",
	})
	if resp.StatusCode != http.StatusOK || occResp["rsvp_status"] != "declined" {
		t.Fatalf("single-occurrence RSVP failed: %d %+v", resp.StatusCode, occResp)
	}
	if !strings.Contains(occResp["reply_ics"].(string), "RECURRENCE-ID:20260713T160000Z") ||
		!strings.Contains(occResp["reply_ics"].(string), "PARTSTAT=DECLINED") {
		t.Fatalf("single-occurrence reply_ics missing RECURRENCE-ID/PARTSTAT:\n%s", occResp["reply_ics"])
	}

	// Lookup series -> still "accepted"! Lookup occurrence #2 -> "declined"!
	resp, lookupSeries := env.apiCall(http.MethodGet, "/api/v1/invites/lookup?uid=mail-series-100@example.com", atRead, nil)
	if resp.StatusCode != http.StatusOK || lookupSeries["found"] != true || lookupSeries["rsvp_status"] != "accepted" {
		t.Fatalf("series lookup must remain accepted: %d %+v", resp.StatusCode, lookupSeries)
	}
	resp, lookupOcc := env.apiCall(http.MethodGet, "/api/v1/invites/lookup?uid=mail-series-100@example.com&recurrence_id=20260713T160000Z", atRead, nil)
	if resp.StatusCode != http.StatusOK || lookupOcc["found"] != true || lookupOcc["rsvp_status"] != "declined" {
		t.Fatalf("occurrence lookup must be declined: %d %+v", resp.StatusCode, lookupOcc)
	}

	// GET /api/v1/events returns expanded occurrences with calendar_name, calendar_color, uid, and recurrence_id.
	evStart := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC).Unix()
	evEnd := time.Date(2026, 7, 31, 23, 59, 0, 0, time.UTC).Unix()
	resp, evList := env.apiCall(http.MethodGet, "/api/v1/events?start="+strconv.FormatInt(evStart, 10)+"&end="+strconv.FormatInt(evEnd, 10), atRead, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/events failed: %d %+v", resp.StatusCode, evList)
	}
	evs := evList["events"].([]any)
	if len(evs) != 3 {
		t.Fatalf("expected 3 expanded occurrences (2 accepted series + 1 declined override), got %d: %+v", len(evs), evs)
	}
	acceptedCount, declinedOverrideCount := 0, 0
	for _, raw := range evs {
		m := raw.(map[string]any)
		if m["calendar_name"] == "" || m["calendar_color"] == "" || m["uid"] != "mail-series-100@example.com" {
			t.Fatalf("event missing calendar_name/calendar_color/uid: %+v", m)
		}
		if m["recurrence_id"] == "20260713T160000Z" && m["rsvp_status"] == "declined" {
			declinedOverrideCount++
		} else if m["rsvp_status"] == "accepted" {
			acceptedCount++
		}
	}
	if acceptedCount != 2 || declinedOverrideCount != 1 {
		t.Fatalf("expected 2 accepted + 1 declined override, got accepted=%d declined=%d", acceptedCount, declinedOverrideCount)
	}

	// Create an event with calendar:write.
	resp, createdEv := env.apiCall(http.MethodPost, "/api/v1/events", atRW, map[string]any{
		"title":     "Mail Created Event",
		"start_utc": time.Date(2026, 7, 9, 15, 0, 0, 0, time.UTC).Unix(),
		"end_utc":   time.Date(2026, 7, 9, 15, 30, 0, 0, time.UTC).Unix(),
	})
	if resp.StatusCode != http.StatusCreated || createdEv["title"] != "Mail Created Event" {
		t.Fatalf("POST /api/v1/events failed: %d %+v", resp.StatusCode, createdEv)
	}
}

func TestOAuthSurvivesServerRestartMidFlow(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	verifier := "restart-midflow-0123456789abcdefghijklmnopqrstuvwxyzABCDE"
	code, shown, _ := env.authorizeAndApprove("calendar:read calendar:write", "st-restart", verifier)
	if !shown || code == "" {
		t.Fatalf("expected consent shown and code issued")
	}

	// Restart the server MID-FLOW (after consent + auth code issued, before token exchange!).
	env.restart(false)

	// Browser session is STILL signed in after restart.
	meBrowser, err := env.browser.Get(env.ts.URL + "/api/v1/me")
	if err != nil || meBrowser.StatusCode != http.StatusOK {
		t.Fatalf("browser session should survive restart mid-flow: err=%v resp=%v", err, meBrowser)
	}
	meBrowser.Body.Close()

	// Authorization code issued before restart exchanges cleanly on the restarted server!
	tokResp, tokOut := env.exchangeCode(code, verifier)
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("auth code exchange after restart failed: %d %+v", tokResp.StatusCode, tokOut)
	}
	at := tokOut["access_token"].(string)
	rt := tokOut["refresh_token"].(string)

	// Restart a SECOND time and verify both the access token and refresh token still work!
	env.restart(false)

	meOAuth, _ := env.apiCall(http.MethodGet, "/api/v1/me", at, nil)
	if meOAuth.StatusCode != http.StatusOK {
		t.Fatalf("access token should survive restart: got %d", meOAuth.StatusCode)
	}
	refResp, refOut := env.refreshToken(rt)
	if refResp.StatusCode != http.StatusOK || refOut["access_token"] == "" {
		t.Fatalf("refresh token should survive restart: got %d %+v", refResp.StatusCode, refOut)
	}
}

func TestOAuthProductionRejectsLocalhostAndRateLimits(t *testing.T) {
	env := newOAuthTestEnv(t, true)
	defer env.stop()

	_, challenge := pkcePair("prod-localhost-check-0123456789abcdefghijklmnopqrstuvwxyz")
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {env.clientID},
		"redirect_uri":          {"http://localhost:8080/api/visical/oauth/callback"},
		"scope":                 {"calendar:read"},
		"state":                 {"st-lh"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	resp, err := env.browser.Get(env.ts.URL + "/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatalf("prod localhost get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Location") != "" {
		t.Fatalf("production must reject http://localhost redirect URI without redirecting: status=%d loc=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Per-client rate limiting on /oauth/token.
	env.srv.SetOAuthTokenRateLimit(2, time.Minute)
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"vc_rt_nonexistent"}}
	r1, _ := env.tokenRequest(form, true)
	r2, _ := env.tokenRequest(form, true)
	r3, out3 := env.tokenRequest(form, true)
	if r1.StatusCode != http.StatusBadRequest || r2.StatusCode != http.StatusBadRequest {
		t.Fatalf("first two requests should hit handler (400), got %d %d", r1.StatusCode, r2.StatusCode)
	}
	if r3.StatusCode != http.StatusTooManyRequests || out3["error"] != "rate_limit_exceeded" {
		t.Fatalf("third request should hit per-client rate limit (429), got %d %+v", r3.StatusCode, out3)
	}
}

func TestOAuthPublicAPIScopes(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	// Register a full-scope third-party OAuth client.
	env.clientID = "vco_public_api_test"
	env.clientSec = "vcs_public_api_secret_0123456789abcdef"
	cli := &store.OAuthClient{
		ClientID:         env.clientID,
		ClientSecretHash: auth.HashToken(env.clientSec),
		Name:             "CRM Sync",
		RedirectURIs:     []string{env.redirectURI},
		AllowedScopes:    strings.Join(store.AllOAuthScopes(), " "),
	}
	if err := env.st.CreateOAuthClient(env.ctx, cli); err != nil {
		t.Fatalf("CreateOAuthClient: %v", err)
	}

	// Verify discovery metadata advertises all scopes.
	discResp, err := http.Get(env.ts.URL + "/.well-known/oauth-authorization-server")
	if err != nil || discResp.StatusCode != http.StatusOK {
		t.Fatalf("discovery failed: err=%v resp=%v", err, discResp)
	}
	var disc map[string]any
	_ = json.NewDecoder(discResp.Body).Decode(&disc)
	discResp.Body.Close()
	scopesAny, _ := disc["scopes_supported"].([]any)
	if len(scopesAny) != len(store.AllOAuthScopes()) {
		t.Fatalf("expected %d scopes_supported, got %v", len(store.AllOAuthScopes()), scopesAny)
	}

	// Authorize with scheduling:read + bookings:read + bookings:propose + automations:read (no write scopes).
	verifier := "public-api-scopes-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	code, shown, _ := env.authorizeAndApprove("scheduling:read bookings:read bookings:propose automations:read", "st-pub1", verifier)
	if !shown || code == "" {
		t.Fatalf("expected consent and code")
	}
	tokResp, tokOut := env.exchangeCode(code, verifier)
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("exchange failed: %d %+v", tokResp.StatusCode, tokOut)
	}
	at := tokOut["access_token"].(string)

	// Allowed: GET schedules, event-types, bookings, routing-forms, workflows, webhooks.
	for _, path := range []string{"/api/v1/schedules", "/api/v1/event-types", "/api/v1/bookings", "/api/v1/routing-forms", "/api/v1/workflows", "/api/v1/webhooks"} {
		resp, body := env.apiCall(http.MethodGet, path, at, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s should succeed with granted read scope, got %d %+v", path, resp.StatusCode, body)
		}
	}

	// Forbidden: calendar:read not granted, scheduling:write not granted, admin endpoints always forbidden.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/events"},
		{http.MethodPost, "/api/v1/schedules"},
		{http.MethodPost, "/api/v1/webhooks"},
		{http.MethodGet, "/api/v1/tokens"},
		{http.MethodGet, "/api/v1/oauth/grants"},
		{http.MethodGet, "/api/v1/sms-settings"},
	} {
		resp, body := env.apiCall(tc.method, tc.path, at, map[string]any{})
		if resp.StatusCode != http.StatusForbidden || body["error"] != "insufficient_scope" {
			t.Fatalf("%s %s must return 403 insufficient_scope, got %d %+v", tc.method, tc.path, resp.StatusCode, body)
		}
	}

	// bookings:propose creates a pending_approval booking, not confirmed!
	respET, etOut := env.apiCall(http.MethodGet, "/api/v1/event-types", at, nil)
	if respET.StatusCode != http.StatusOK {
		t.Fatalf("list event types: %d", respET.StatusCode)
	}
	ets := etOut["event_types"].([]any)
	etID := ets[0].(map[string]any)["id"].(string)

	// Pick Tuesday 2026-07-07 14:00 UTC (weekday inside default 9-17 UTC schedule).
	startUTC := time.Date(2026, 7, 7, 14, 0, 0, 0, time.UTC).Unix()
	propResp, propOut := env.apiCall(http.MethodPost, "/api/v1/bookings", at, map[string]any{
		"event_type_id":    etID,
		"start_utc":        startUTC,
		"invitee_name":     "Pat",
		"invitee_email":    "pat@example.com",
		"invitee_timezone": "UTC",
	})
	if propResp.StatusCode != http.StatusCreated || propOut["status"] != store.BookingPendingApproval {
		t.Fatalf("bookings:propose must create pending_approval booking, got %d %+v", propResp.StatusCode, propOut)
	}
	bookingID := propOut["id"].(string)

	// Approving requires bookings:write (denied with bookings:propose only).
	appDenied, appBody := env.apiCall(http.MethodPost, "/api/v1/bookings/"+bookingID+"/approve", at, nil)
	if appDenied.StatusCode != http.StatusForbidden || appBody["error"] != "insufficient_scope" {
		t.Fatalf("approve must require bookings:write, got %d %+v", appDenied.StatusCode, appBody)
	}

	// Re-authorize with bookings:write (consent shown for incremental scope) and approve!
	verifier2 := "public-api-write-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	code2, shown2, _ := env.authorizeAndApprove("bookings:write", "st-pub2", verifier2)
	if !shown2 || code2 == "" {
		t.Fatalf("expected consent when requesting additional bookings:write scope")
	}
	tokResp2, tokOut2 := env.exchangeCode(code2, verifier2)
	if tokResp2.StatusCode != http.StatusOK {
		t.Fatalf("exchange2 failed: %d %+v", tokResp2.StatusCode, tokOut2)
	}
	atWrite := tokOut2["access_token"].(string)

	appOK, appOKBody := env.apiCall(http.MethodPost, "/api/v1/bookings/"+bookingID+"/approve", atWrite, nil)
	if appOK.StatusCode != http.StatusOK || appOKBody["status"] != store.BookingConfirmed {
		t.Fatalf("approve with bookings:write failed: %d %+v", appOK.StatusCode, appOKBody)
	}
}
