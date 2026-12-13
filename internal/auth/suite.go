package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/VisiOffice/webauth"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	SSOCheckedCookieName = "visical_sso_checked"
	SSOBrowserCookieName = "visical_signin"
	SSOCheckCooldown     = 10 * time.Minute
	SSOTransactionTTL    = 10 * time.Minute

	ssoMaxPendingPerBrowser = 16
	ssoMaxPending           = 10000
)

var (
	ErrSuiteSSODisabled = errors.New("suite SSO is only available in trusted mode")
	ErrSuiteSSOBusy     = errors.New("too many sign-ins in progress")
)

// SuiteCheckResult is the outcome of a prompt=none OIDC callback in trusted mode.
type SuiteCheckResult struct {
	ReturnPath string
	Issuer     string
	SID        string
	Identity   *TrustedIdentity // non-nil when the user is signed in on the suite issuer
	Error      string           // e.g. "login_required" when the issuer has no session
}

type ssoTransaction struct {
	browser    [32]byte
	verifier   string
	nonce      string
	returnPath string
	expires    time.Time
}

type discoveredOIDC struct {
	issuer   string
	jwksURI  string
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	keySet   *oidc.RemoteKeySet
}

type suiteSSO struct {
	issuer       string
	clientID     string
	clientSecret string
	callbackURL  string
	httpClient   *http.Client
	now          func() time.Time

	discMu sync.Mutex
	disc   *discoveredOIDC

	mu      sync.Mutex
	pending map[string]*ssoTransaction

	jtiMu   sync.Mutex
	seenJTI map[string]time.Time
}

func newSuiteSSO(cfg Config) *suiteSSO {
	hc := cfg.OIDCHTTPClient
	if hc == nil {
		hc = cfg.TrustedHTTPClient
	}
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	origin := strings.TrimRight(cfg.PublicOrigin, "/")
	return &suiteSSO{
		issuer:       strings.TrimRight(cfg.OIDCIssuer, "/"),
		clientID:     cfg.OIDCClientID,
		clientSecret: cfg.OIDCClientSecret,
		callbackURL:  origin + webauth.CallbackPath,
		httpClient:   hc,
		now:          now,
		pending:      make(map[string]*ssoTransaction),
		seenJTI:      make(map[string]time.Time),
	}
}

func (s *suiteSSO) currentNow() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// ensureDiscovered fetches and caches the issuer's OIDC discovery document
// (/.well-known/openid-configuration). Failures are not cached so transient
// issuer outages recover automatically on the next check.
func (s *suiteSSO) ensureDiscovered(ctx context.Context) (*discoveredOIDC, error) {
	s.discMu.Lock()
	if s.disc != nil {
		d := s.disc
		s.discMu.Unlock()
		return d, nil
	}
	s.discMu.Unlock()

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	reqCtx = oidc.ClientContext(reqCtx, s.httpClient)

	// oidc.NewProvider requires discovery's issuer to match s.issuer exactly.
	provider, err := oidc.NewProvider(reqCtx, s.issuer)
	if err != nil {
		return nil, fmt.Errorf("suite sso discovery: %w", err)
	}
	var meta struct {
		Issuer  string   `json:"issuer"`
		JWKSURI string   `json:"jwks_uri"`
		Methods []string `json:"code_challenge_methods_supported"`
		Auth    []string `json:"token_endpoint_auth_methods_supported"`
	}
	if err := provider.Claims(&meta); err != nil {
		return nil, fmt.Errorf("suite sso discovery claims: %w", err)
	}
	if !containsString(meta.Methods, "S256") {
		return nil, errors.New("suite sso discovery: issuer does not support S256 PKCE")
	}
	if len(meta.Auth) > 0 && !containsString(meta.Auth, "client_secret_basic") {
		return nil, errors.New("suite sso discovery: issuer does not support client_secret_basic")
	}

	ep := provider.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInHeader // HTTP Basic, never body

	// Bind the remote JWKS fetcher to a long-lived background context carrying s.httpClient.
	jwksCtx := oidc.ClientContext(context.Background(), s.httpClient)
	issuer := strings.TrimRight(meta.Issuer, "/")
	if issuer == "" {
		issuer = s.issuer
	}
	jwksURI := strings.TrimSpace(meta.JWKSURI)
	if jwksURI == "" {
		jwksURI = issuer + "/oidc/jwks"
	}
	d := &discoveredOIDC{
		issuer:  issuer,
		jwksURI: jwksURI,
		oauth: oauth2.Config{
			ClientID:     s.clientID,
			ClientSecret: s.clientSecret,
			Endpoint:     ep,
			RedirectURL:  s.callbackURL,
			Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
		},
		verifier: provider.VerifierContext(jwksCtx, &oidc.Config{
			ClientID: s.clientID,
			Now:      s.currentNow,
		}),
		keySet: oidc.NewRemoteKeySet(jwksCtx, jwksURI),
	}

	s.discMu.Lock()
	if s.disc == nil {
		s.disc = d
	}
	out := s.disc
	s.discMu.Unlock()
	return out, nil
}

func (s *suiteSSO) discoveredIssuer() string {
	s.discMu.Lock()
	defer s.discMu.Unlock()
	if s.disc != nil && s.disc.issuer != "" {
		return s.disc.issuer
	}
	return s.issuer
}

func (s *suiteSSO) sweepLocked(now time.Time) {
	for k, t := range s.pending {
		if !now.Before(t.expires) {
			delete(s.pending, k)
		}
	}
}

// markJTISeen records jti until expiresAt and returns false if it was already seen.
func (s *suiteSSO) markJTISeen(jti string, now, expiresAt time.Time) bool {
	s.jtiMu.Lock()
	defer s.jtiMu.Unlock()
	for k, exp := range s.seenJTI {
		if !now.Before(exp) {
			delete(s.seenJTI, k)
		}
	}
	if exp, exists := s.seenJTI[jti]; exists && now.Before(exp) {
		return false
	}
	if len(s.seenJTI) >= logoutJTIMaxEntries {
		// Evict the earliest-expiring entry if cache is saturated.
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range s.seenJTI {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey = k
				oldestExp = exp
			}
		}
		if oldestKey != "" {
			delete(s.seenJTI, oldestKey)
		}
	}
	s.seenJTI[jti] = expiresAt
	return true
}

func (m *Manager) ssoCheckedCookieName() string {
	if m.cfg.Production {
		return "__Host-" + SSOCheckedCookieName
	}
	return SSOCheckedCookieName
}

func (m *Manager) ssoBrowserCookieName() string {
	if m.cfg.Production {
		return "__Host-" + SSOBrowserCookieName
	}
	return SSOBrowserCookieName
}

// HasSSOChecked reports whether this browser already ran a suite sign-in quick
// check within the cooldown window.
func (m *Manager) HasSSOChecked(r *http.Request) bool {
	c, err := r.Cookie(m.ssoCheckedCookieName())
	return err == nil && c.Value != ""
}

// SetSSOCheckedCookie records that a suite quick check has run so the app does
// not bounce back to the issuer in a loop for the cooldown duration.
func (m *Manager) SetSSOCheckedCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     m.ssoCheckedCookieName(),
		Value:    "1",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(SSOCheckCooldown / time.Second),
	})
}

// ClearSSOCheckedCookie removes the quick-check cooldown cookie.
func (m *Manager) ClearSSOCheckedCookie(w http.ResponseWriter) {
	if m.cfg.Production {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-" + SSOCheckedCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SSOCheckedCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (m *Manager) clearSSOBrowserCookie(w http.ResponseWriter) {
	if m.cfg.Production {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-" + SSOBrowserCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SSOBrowserCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// SuiteIssuer returns the verified issuer URL from discovery when loaded,
// falling back to the configured VISICAL_OIDC_ISSUER.
func (m *Manager) SuiteIssuer() string {
	if m.suite != nil {
		return m.suite.discoveredIssuer()
	}
	return m.Issuer()
}

// BeginSuiteCheck prepares an OIDC prompt=none authorization request (code flow,
// PKCE S256, nonce, one-time state, browser-binding cookie) and sets the 10-minute
// cooldown cookie up front so no redirect loop can occur.
func (m *Manager) BeginSuiteCheck(ctx context.Context, w http.ResponseWriter, r *http.Request, returnPath string) (string, error) {
	if m.suite == nil {
		return "", ErrSuiteSSODisabled
	}
	m.SetSSOCheckedCookie(w)

	disc, err := m.suite.ensureDiscovered(ctx)
	if err != nil {
		return "", err
	}

	browser := ""
	if c, err := r.Cookie(m.ssoBrowserCookieName()); err == nil && len(c.Value) == 43 {
		browser = c.Value
	} else {
		browser = ssoRandom(32)
	}

	now := m.suite.currentNow()
	t := &ssoTransaction{
		browser:    sha256.Sum256([]byte(browser)),
		verifier:   oauth2.GenerateVerifier(),
		nonce:      ssoRandom(32),
		returnPath: webauth.SafeReturn(returnPath),
		expires:    now.Add(SSOTransactionTTL),
	}
	state := ssoRandom(32)

	m.suite.mu.Lock()
	m.suite.sweepLocked(now)
	mine := 0
	for _, p := range m.suite.pending {
		if p.browser == t.browser {
			mine++
		}
	}
	if mine >= ssoMaxPendingPerBrowser || len(m.suite.pending) >= ssoMaxPending {
		m.suite.mu.Unlock()
		return "", ErrSuiteSSOBusy
	}
	m.suite.pending[state] = t
	m.suite.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     m.ssoBrowserCookieName(),
		Value:    browser,
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(SSOTransactionTTL / time.Second),
	})

	authURL := disc.oauth.AuthCodeURL(
		state,
		oidc.Nonce(t.nonce),
		oauth2.S256ChallengeOption(t.verifier),
		oauth2.SetAuthURLParam("prompt", "none"),
	)
	return authURL, nil
}

// FinishSuiteCheck validates the OIDC callback from a prompt=none quick check,
// exchanges the authorization code using HTTP Basic + PKCE S256, and verifies
// the ID token (signature, iss, aud, exp, nonce, iat, email_verified=true).
func (m *Manager) FinishSuiteCheck(ctx context.Context, w http.ResponseWriter, r *http.Request) (*SuiteCheckResult, error) {
	if m.suite == nil {
		return nil, ErrSuiteSSODisabled
	}
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" {
		return nil, errors.New("missing state")
	}

	// One-time state consumption regardless of outcome.
	now := m.suite.currentNow()
	m.suite.mu.Lock()
	t := m.suite.pending[state]
	delete(m.suite.pending, state)
	m.suite.mu.Unlock()

	if t == nil {
		return nil, errors.New("unknown or already used state")
	}
	if !now.Before(t.expires) {
		return nil, errors.New("expired state")
	}

	c, err := r.Cookie(m.ssoBrowserCookieName())
	if err != nil || c.Value == "" {
		return nil, errors.New("missing browser binding cookie")
	}
	gotBrowser := sha256.Sum256([]byte(c.Value))
	if subtle.ConstantTimeCompare(gotBrowser[:], t.browser[:]) != 1 {
		return nil, errors.New("state belongs to another browser")
	}

	disc, err := m.suite.ensureDiscovered(ctx)
	if err != nil {
		return nil, err
	}

	// RFC 9207 issuer identification parameter MUST match the issuer exactly.
	if !q.Has("iss") || q.Get("iss") != disc.issuer {
		return nil, errors.New("callback iss is missing or does not match issuer")
	}

	if errCode := strings.TrimSpace(q.Get("error")); errCode != "" {
		m.clearSSOBrowserCookie(w)
		return &SuiteCheckResult{
			ReturnPath: t.returnPath,
			Issuer:     disc.issuer,
			Error:      errCode,
		}, nil
	}

	code := q.Get("code")
	if code == "" {
		return nil, errors.New("missing authorization code")
	}

	exCtx, cancel := context.WithTimeout(oidc.ClientContext(ctx, m.suite.httpClient), 15*time.Second)
	defer cancel()

	tok, err := disc.oauth.Exchange(exCtx, code, oauth2.VerifierOption(t.verifier))
	if err != nil {
		return nil, fmt.Errorf("code exchange failed: %w", err)
	}
	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, errors.New("token response missing id_token")
	}
	idt, err := disc.verifier.Verify(exCtx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("id_token verification failed: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(t.nonce)) != 1 {
		return nil, errors.New("id_token nonce mismatch")
	}
	if idt.IssuedAt.IsZero() || idt.IssuedAt.After(now.Add(time.Minute)) {
		return nil, errors.New("id_token iat is missing or in the future")
	}

	var claims struct {
		Subject       string          `json:"sub"`
		SID           string          `json:"sid"`
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
		Name          string          `json:"name"`
	}
	if err := idt.Claims(&claims); err != nil {
		return nil, fmt.Errorf("id_token claims unreadable: %w", err)
	}
	if claims.Subject == "" || claims.Email == "" {
		return nil, errors.New("id_token missing sub or email")
	}
	if string(claims.EmailVerified) != "true" {
		return nil, errors.New("id_token email_verified is not true")
	}

	m.clearSSOBrowserCookie(w)
	return &SuiteCheckResult{
		ReturnPath: t.returnPath,
		Issuer:     idt.Issuer,
		SID:        strings.TrimSpace(claims.SID),
		Identity: &TrustedIdentity{
			Sub:   claims.Subject,
			Email: claims.Email,
			Name:  claims.Name,
		},
	}, nil
}

func ssoRandom(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
