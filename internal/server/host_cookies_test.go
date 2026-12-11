package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

func TestProductionHostPrefixCookiesAndCalVisiOfficeIssuer(t *testing.T) {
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

	mgr, err := auth.NewManager(ctx, st, auth.Config{
		PublicOrigin: "https://cal.visioffice.app",
		Production:   true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	srv := server.New(st, eng, mgr, server.Config{
		PublicURL:     "https://visical.app",
		AppURL:        "https://cal.visioffice.app",
		AltAppURLs:    []string{"https://app.visical.app"},
		Production:    true,
		EncryptionBox: box,
	})
	handler := srv.Handler()

	// 1. Setup account in production mode -> must issue __Host-visical_session (Path="/", Secure, HttpOnly, no Domain)
	setupBody, _ := json.Marshal(map[string]any{
		"email":    "rob@visioffice.app",
		"password": "correct-horse-battery-staple",
		"name":     "Robert",
		"slug":     "rob",
		"timezone": "America/Chicago",
	})
	req := httptest.NewRequest(http.MethodPost, "https://cal.visioffice.app/api/v1/auth/setup", bytes.NewReader(setupBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}

	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-visical_session" {
			sessionCookie = c
		}
		if c.Name == "visical_session" {
			t.Fatalf("production must not set unprefixed visical_session cookie")
		}
	}
	if sessionCookie == nil {
		t.Fatalf("expected __Host-visical_session cookie in production, got %+v", rec.Result().Cookies())
	}
	if !sessionCookie.Secure || !sessionCookie.HttpOnly || sessionCookie.Path != "/" || sessionCookie.Domain != "" {
		t.Fatalf("invalid __Host- cookie attributes: %+v", sessionCookie)
	}

	// 2. Sending a cookie-tossed unprefixed visical_session MUST be rejected in production!
	tossedReq := httptest.NewRequest(http.MethodGet, "https://cal.visioffice.app/api/v1/me", nil)
	tossedReq.AddCookie(&http.Cookie{Name: "visical_session", Value: sessionCookie.Value})
	tossedRec := httptest.NewRecorder()
	handler.ServeHTTP(tossedRec, tossedReq)
	if tossedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when unprefixed visical_session is sent in production, got %d", tossedRec.Code)
	}

	// 3. Sending __Host-visical_session authenticates cleanly
	goodReq := httptest.NewRequest(http.MethodGet, "https://cal.visioffice.app/api/v1/me", nil)
	goodReq.AddCookie(sessionCookie)
	goodRec := httptest.NewRecorder()
	handler.ServeHTTP(goodRec, goodReq)
	if goodRec.Code != http.StatusOK {
		t.Fatalf("expected 200 with __Host-visical_session, got %d %s", goodRec.Code, goodRec.Body.String())
	}

	// 4. MFA cookie in production must use __Host-visical_mfa (Path="/", Secure, no Domain) and reject plain visical_mfa
	mfaRec := httptest.NewRecorder()
	mgr.SetMFACookie(mfaRec, "chg_12345")
	var mfaCookie *http.Cookie
	for _, c := range mfaRec.Result().Cookies() {
		if c.Name == "__Host-visical_mfa" {
			mfaCookie = c
		}
	}
	if mfaCookie == nil || !mfaCookie.Secure || !mfaCookie.HttpOnly || mfaCookie.Path != "/" || mfaCookie.Domain != "" {
		t.Fatalf("expected valid __Host-visical_mfa cookie, got %+v", mfaRec.Result().Cookies())
	}
	plainMFAReq := httptest.NewRequest(http.MethodPost, "https://cal.visioffice.app/api/v1/auth/mfa", nil)
	plainMFAReq.AddCookie(&http.Cookie{Name: "visical_mfa", Value: "chg_12345"})
	if got := mgr.MFAChallenge(plainMFAReq); got != "" {
		t.Fatalf("production must ignore unprefixed visical_mfa, got %q", got)
	}
	hostMFAReq := httptest.NewRequest(http.MethodPost, "https://cal.visioffice.app/api/v1/auth/mfa", nil)
	hostMFAReq.AddCookie(mfaCookie)
	if got := mgr.MFAChallenge(hostMFAReq); got != "chg_12345" {
		t.Fatalf("expected __Host-visical_mfa to be read, got %q", got)
	}

	// 5. OAuth metadata advertises https://cal.visioffice.app AND consent GET sets __Host-visical_oauth_csrf with Path="/"
	metaReq := httptest.NewRequest(http.MethodGet, "https://cal.visioffice.app/.well-known/oauth-authorization-server", nil)
	metaRec := httptest.NewRecorder()
	handler.ServeHTTP(metaRec, metaReq)
	if metaRec.Code != http.StatusOK {
		t.Fatalf("metadata failed: %d", metaRec.Code)
	}
	var meta map[string]any
	_ = json.Unmarshal(metaRec.Body.Bytes(), &meta)
	if meta["issuer"] != "https://cal.visioffice.app" ||
		meta["authorization_endpoint"] != "https://cal.visioffice.app/oauth/authorize" {
		t.Fatalf("unexpected OAuth metadata: %+v", meta)
	}

	if err := st.CreateOAuthClient(ctx, &store.OAuthClient{
		ClientID:         "vco_mail_test",
		Name:             "Visi Mail",
		ClientSecretHash: auth.HashToken("secret"),
		RedirectURIs:     []string{"https://mail.visioffice.app/api/visical/oauth/callback"},
		AllowedScopes:    "calendar:read calendar:write",
	}); err != nil {
		t.Fatalf("CreateOAuthClient: %v", err)
	}

	verifier := "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGH"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {"vco_mail_test"},
		"redirect_uri":          {"https://mail.visioffice.app/api/visical/oauth/callback"},
		"scope":                 {"calendar:read"},
		"state":                 {"st1"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	authReq := httptest.NewRequest(http.MethodGet, "https://cal.visioffice.app/oauth/authorize?"+q.Encode(), nil)
	authReq.AddCookie(sessionCookie)
	authRec := httptest.NewRecorder()
	handler.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("consent GET failed: %d %s", authRec.Code, authRec.Body.String())
	}
	var csrfCookie *http.Cookie
	for _, c := range authRec.Result().Cookies() {
		if c.Name == "__Host-visical_oauth_csrf" {
			csrfCookie = c
		}
		if c.Name == "visical_oauth_csrf" {
			t.Fatalf("production must not set unprefixed visical_oauth_csrf cookie")
		}
	}
	if csrfCookie == nil || !csrfCookie.Secure || !csrfCookie.HttpOnly || csrfCookie.Path != "/" || csrfCookie.Domain != "" {
		t.Fatalf("invalid __Host-visical_oauth_csrf cookie: %+v", authRec.Result().Cookies())
	}
	if !strings.Contains(authRec.Body.String(), "Visi Mail") {
		t.Fatalf("expected consent HTML mentioning Visi Mail")
	}
}
