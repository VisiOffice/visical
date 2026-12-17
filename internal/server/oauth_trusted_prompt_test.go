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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
	"github.com/VisiOffice/webauth/fixture"
)

func TestOAuthTrustedConfidentialClientAndPromptNone(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "oauth_trusted_test.db")
	st, err := store.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)
	box, err := crypto.NewBox("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewBox: %v", err)
	}

	now := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	authMgr, err := auth.NewManager(ctx, st, auth.Config{
		PublicOrigin: "https://cal.visioffice.app",
		Production:   false,
		Now:          nowFn,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	trustedClientID := "vco_visimail_trusted"
	trustedClientSec := "vcs_visimail_trusted_secret_0123456789abcdef"
	publicClientID := "vco_public_even_if_listed"
	untrustedClientID := "vco_third_party"
	untrustedClientSec := "vcs_third_party_secret_0123456789abcdef"
	mailCallback := "https://mail.visioffice.app/api/apps/oauth/callback"
	thirdPartyCallback := "https://other.example/oauth/callback"

	srv := server.New(st, eng, authMgr, server.Config{
		PublicURL:             "https://visical.app",
		AppURL:                "https://cal.visioffice.app",
		Production:            false,
		EncryptionBox:         box,
		TrustedOAuthClientIDs: []string{trustedClientID, publicClientID},
	})
	srv.SetNowFunc(nowFn)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Create owner account & signed-in browser client.
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	anonBrowser := &http.Client{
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
	resp, err := browser.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewReader(setupBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	// Register clients: trusted confidential (allows elevated scope too to test ceiling),
	// public client (must never be auto-trusted), and untrusted confidential client.
	for _, cli := range []*store.OAuthClient{
		{
			ClientID:         trustedClientID,
			ClientSecretHash: auth.HashToken(trustedClientSec),
			Name:             "Visi Mail",
			RedirectURIs:     []string{mailCallback},
			AllowedScopes:    "profile:read calendar:read calendar:write bookings:write",
		},
		{
			ClientID:         publicClientID,
			ClientSecretHash: "", // public PKCE client
			Name:             "Public Imposter",
			RedirectURIs:     []string{mailCallback},
			AllowedScopes:    "calendar:read calendar:write",
		},
		{
			ClientID:         untrustedClientID,
			ClientSecretHash: auth.HashToken(untrustedClientSec),
			Name:             "Third Party",
			RedirectURIs:     []string{thirdPartyCallback},
			AllowedScopes:    "calendar:read calendar:write",
		},
	} {
		if err := st.CreateOAuthClient(ctx, cli); err != nil {
			t.Fatalf("CreateOAuthClient(%s): %v", cli.ClientID, err)
		}
	}

	buildAuthURL := func(clientID, redirectURI, scope, state, challenge, prompt string) string {
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {clientID},
			"redirect_uri":          {redirectURI},
			"scope":                 {scope},
			"state":                 {state},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		if prompt != "" {
			q.Set("prompt", prompt)
		}
		return ts.URL + "/oauth/authorize?" + q.Encode()
	}

	t.Run("unsupported_prompt_redirects_invalid_request", func(t *testing.T) {
		_, chal := pkcePair("verifier-invalid-prompt-0123456789abcdefghijklm")
		r, err := browser.Get(buildAuthURL(trustedClientID, mailCallback, "calendar:read", "st-bad", chal, "login"))
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusFound {
			t.Fatalf("status = %d, want 302", r.StatusCode)
		}
		loc, _ := url.Parse(r.Header.Get("Location"))
		if loc.Query().Get("error") != "invalid_request" || loc.Query().Get("state") != "st-bad" || loc.Query().Get("iss") != "https://cal.visioffice.app" {
			t.Fatalf("unexpected error redirect: %s", r.Header.Get("Location"))
		}
	})

	t.Run("signed_out_prompt_none_returns_login_required", func(t *testing.T) {
		_, chal := pkcePair("verifier-login-req-0123456789abcdefghijklmnop")
		r, err := anonBrowser.Get(buildAuthURL(trustedClientID, mailCallback, "calendar:read calendar:write", "st-anon", chal, "none"))
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusFound {
			t.Fatalf("status = %d, want 302", r.StatusCode)
		}
		loc, _ := url.Parse(r.Header.Get("Location"))
		if loc.Query().Get("error") != "login_required" || loc.Query().Get("state") != "st-anon" || loc.Query().Get("iss") != "https://cal.visioffice.app" {
			t.Fatalf("unexpected redirect: %s", r.Header.Get("Location"))
		}
	})

	t.Run("trusted_confidential_client_skips_consent_and_mints_usable_token", func(t *testing.T) {
		ver, chal := pkcePair("verifier-trusted-mail-0123456789abcdefghijkl")
		r, err := browser.Get(buildAuthURL(trustedClientID, mailCallback, "calendar:read calendar:write", "st-mail-1", chal, "none"))
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusFound {
			t.Fatalf("trusted client status = %d, want 302 auto-grant", r.StatusCode)
		}
		loc, _ := url.Parse(r.Header.Get("Location"))
		code := loc.Query().Get("code")
		if code == "" || loc.Query().Get("state") != "st-mail-1" || loc.Query().Get("iss") != "https://cal.visioffice.app" {
			t.Fatalf("unexpected trusted redirect: %s", r.Header.Get("Location"))
		}

		// Exchange code for token using client_secret_basic + PKCE verifier.
		form := url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {code},
			"redirect_uri":  {mailCallback},
			"code_verifier": {ver},
		}
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(trustedClientID, trustedClientSec)
		tokResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /oauth/token: %v", err)
		}
		defer tokResp.Body.Close()
		if tokResp.StatusCode != http.StatusOK {
			t.Fatalf("token status = %d, want 200", tokResp.StatusCode)
		}
		var tok struct {
			AccessToken string `json:"access_token"`
			Scope       string `json:"scope"`
		}
		_ = json.NewDecoder(tokResp.Body).Decode(&tok)
		if !strings.HasPrefix(tok.AccessToken, "vc_at_") || tok.Scope != "calendar:read calendar:write" {
			t.Fatalf("unexpected token response: %+v", tok)
		}

		// Verify grant is recorded and visible in Connected Apps.
		gResp, err := browser.Get(ts.URL + "/api/v1/oauth/grants")
		if err != nil || gResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/oauth/grants: err=%v resp=%v", err, gResp)
		}
		var grantsResp struct {
			Grants []store.OAuthGrant `json:"grants"`
		}
		_ = json.NewDecoder(gResp.Body).Decode(&grantsResp)
		gResp.Body.Close()
		found := false
		for _, g := range grantsResp.Grants {
			if g.ClientID == trustedClientID && g.Scopes == "calendar:read calendar:write" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected active grant for trusted client, got %+v", grantsResp.Grants)
		}

		// Verify prompt=consent still forces the consent page.
		_, chalConsent := pkcePair("verifier-trusted-consent-0123456789abcdefgh")
		cr, err := browser.Get(buildAuthURL(trustedClientID, mailCallback, "calendar:read", "st-consent", chalConsent, "consent"))
		if err != nil {
			t.Fatalf("GET prompt=consent: %v", err)
		}
		cr.Body.Close()
		if cr.StatusCode != http.StatusOK {
			t.Fatalf("prompt=consent status = %d, want 200 consent page", cr.StatusCode)
		}
	})

	t.Run("trusted_client_elevated_scope_requires_consent", func(t *testing.T) {
		_, chal := pkcePair("verifier-elevated-scope-0123456789abcdefghij")
		r, err := browser.Get(buildAuthURL(trustedClientID, mailCallback, "calendar:read bookings:write", "st-elev", chal, "none"))
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusFound {
			t.Fatalf("status = %d, want 302", r.StatusCode)
		}
		loc, _ := url.Parse(r.Header.Get("Location"))
		if loc.Query().Get("error") != "consent_required" || loc.Query().Get("state") != "st-elev" {
			t.Fatalf("expected consent_required for elevated scope, got %s", r.Header.Get("Location"))
		}
	})

	t.Run("public_client_never_auto_trusted", func(t *testing.T) {
		_, chal := pkcePair("verifier-public-not-trusted-0123456789abcdef")
		r, err := browser.Get(buildAuthURL(publicClientID, mailCallback, "calendar:read calendar:write", "st-pub", chal, "none"))
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusFound {
			t.Fatalf("status = %d, want 302", r.StatusCode)
		}
		loc, _ := url.Parse(r.Header.Get("Location"))
		if loc.Query().Get("error") != "consent_required" || loc.Query().Get("state") != "st-pub" {
			t.Fatalf("expected public client to get consent_required, got %s", r.Header.Get("Location"))
		}
	})

	t.Run("untrusted_client_prompt_none_returns_consent_required_without_grant", func(t *testing.T) {
		_, chal := pkcePair("verifier-untrusted-prompt-none-0123456789abc")
		r, err := browser.Get(buildAuthURL(untrustedClientID, thirdPartyCallback, "calendar:read", "st-tp", chal, "none"))
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusFound {
			t.Fatalf("status = %d, want 302", r.StatusCode)
		}
		loc, _ := url.Parse(r.Header.Get("Location"))
		if loc.Query().Get("error") != "consent_required" || loc.Query().Get("state") != "st-tp" || loc.Query().Get("iss") != "https://cal.visioffice.app" {
			t.Fatalf("unexpected untrusted prompt=none redirect: %s", r.Header.Get("Location"))
		}
	})
}

func TestOAuthPromptNoneSilentSuiteSSO(t *testing.T) {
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
		mu            sync.Mutex
		suiteSignedIn bool
		fix           *fixture.Issuer
		issuer        *httptest.Server
		appServer     *httptest.Server
		srv           *server.Server
	)

	issuer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oidc/authorize" || r.URL.Path == "/authorize" {
			q := r.URL.Query()
			mu.Lock()
			signedIn := suiteSignedIn
			mu.Unlock()
			if !signedIn {
				u, _ := url.Parse(q.Get("redirect_uri"))
				rq := u.Query()
				rq.Set("error", "login_required")
				rq.Set("state", q.Get("state"))
				rq.Set("iss", issuer.URL)
				u.RawQuery = rq.Encode()
				http.Redirect(w, r, u.String(), http.StatusFound)
				return
			}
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
		ID:          "vgc_suite_oauth_test",
		Secret:      "sec_suite_oauth_test",
		RedirectURI: appServer.URL + "/auth/callback",
	}, map[string]fixture.User{
		"rob": {Subject: "sub-rob-oauth", Email: "rob@example.com", Name: "Rob", EmailVerified: true},
	})
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}

	mgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:       issuer.URL,
		OIDCClientID:     "vgc_suite_oauth_test",
		OIDCClientSecret: "sec_suite_oauth_test",
		TrustedAuth:      true,
		PublicOrigin:     appServer.URL,
		Production:       false,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	box, _ := crypto.NewRandomBox()
	mailClientID := "vco_mail_suite_sso"
	mailClientSec := "vcs_mail_suite_sso_secret_0123456789abcdef"
	mailCallback := "https://mail.visioffice.app/api/apps/oauth/callback"

	srv = server.New(st, eng, mgr, server.Config{
		PublicURL:             appServer.URL,
		AppURL:                appServer.URL,
		EncryptionBox:         box,
		TrustedOAuthClientIDs: []string{mailClientID},
	})
	if err := st.CreateOAuthClient(ctx, &store.OAuthClient{
		ClientID:         mailClientID,
		ClientSecretHash: auth.HashToken(mailClientSec),
		Name:             "Visi Mail",
		RedirectURIs:     []string{mailCallback},
		AllowedScopes:    "calendar:read calendar:write",
	}); err != nil {
		t.Fatalf("CreateOAuthClient: %v", err)
	}

	followUntilMailCallback := func(t *testing.T, client *http.Client, startURL string) *url.URL {
		t.Helper()
		cur := startURL
		for step := 0; step < 8; step++ {
			resp, err := client.Get(cur)
			if err != nil {
				t.Fatalf("step %d GET %s: %v", step, cur, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("step %d GET %s returned %d, expected redirect", step, cur, resp.StatusCode)
			}
			loc := resp.Header.Get("Location")
			u, err := url.Parse(loc)
			if err != nil {
				t.Fatalf("bad Location %q: %v", loc, err)
			}
			if !u.IsAbs() {
				base, _ := url.Parse(cur)
				u = base.ResolveReference(u)
			}
			if strings.HasPrefix(u.String(), mailCallback) {
				return u
			}
			cur = u.String()
		}
		t.Fatalf("redirect loop did not reach %s", mailCallback)
		return nil
	}

	_, chal := pkcePair("verifier-suite-sso-prompt-none-0123456789abc")
	authURL := func(stVal string) string {
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {mailClientID},
			"redirect_uri":          {mailCallback},
			"scope":                 {"calendar:read calendar:write"},
			"state":                 {stVal},
			"code_challenge":        {chal},
			"code_challenge_method": {"S256"},
			"prompt":                {"none"},
		}
		return appServer.URL + "/oauth/authorize?" + q.Encode()
	}

	// 1. Signed out at Grid: hops through /auth/sso once, sets cooldown, returns error=login_required (no loop).
	mu.Lock()
	suiteSignedIn = false
	mu.Unlock()
	jar1, _ := cookiejar.New(nil)
	c1 := &http.Client{Jar: jar1, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	out1 := followUntilMailCallback(t, c1, authURL("st-out"))
	if out1.Query().Get("error") != "login_required" || out1.Query().Get("state") != "st-out" || out1.Query().Get("iss") != appServer.URL {
		t.Fatalf("signed-out suite prompt=none got %s, want error=login_required", out1.String())
	}

	// 2. Signed in at Grid (browser has NEVER visited Cal before): hops through /auth/sso,
	// creates Cal session, auto-grants trusted Mail client, redirects to Mail with code.
	mu.Lock()
	suiteSignedIn = true
	mu.Unlock()
	jar2, _ := cookiejar.New(nil)
	c2 := &http.Client{Jar: jar2, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	out2 := followUntilMailCallback(t, c2, authURL("st-in"))
	if out2.Query().Get("code") == "" || out2.Query().Get("state") != "st-in" || out2.Query().Get("iss") != appServer.URL {
		t.Fatalf("signed-in suite prompt=none got %s, want code", out2.String())
	}
}
