package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/store"
)

const (
	oauthAuthCodeTTLSec     = 60             // 60 seconds, single-use
	oauthAccessTokenTTLSec  = 3600           // 1 hour
	oauthRefreshTokenTTLSec = 90 * 24 * 3600 // 90 days sliding
	oauthRefreshGraceSec    = 10             // 10-second concurrent refresh grace window
	oauthCSRFCookieName     = "visical_oauth_csrf"
	oauthDefaultRateMax     = 60 // requests per window per client
	oauthDefaultRateWindow  = time.Minute
)

var validOAuthScopes = map[string]string{
	store.OAuthScopeProfileRead:      "View your VisiCal profile (name, email, slug, and timezone)",
	store.OAuthScopeCalendarRead:     "View your calendars, events, invitations, and free time slots",
	store.OAuthScopeCalendarWrite:    "Create, update, and delete calendars/events, and RSVP to invitations",
	store.OAuthScopeBookingsRead:     "View your bookings and attendee details",
	store.OAuthScopeBookingsPropose:  "Propose new bookings (subject to your approval) and reschedule requests",
	store.OAuthScopeBookingsWrite:    "Create, approve, decline, cancel, reschedule, and mark bookings",
	store.OAuthScopeSchedulingRead:   "View your availability schedules, event types, resources, and single-use links",
	store.OAuthScopeSchedulingWrite:  "Create, update, and delete availability schedules, event types, resources, and single-use links",
	store.OAuthScopeAutomationsRead:  "View your routing forms, submissions, workflows, and webhooks",
	store.OAuthScopeAutomationsWrite: "Create, update, and delete routing forms, workflows, and webhooks",
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// oauthRateLimiter enforces a per-client sliding window rate limit on /oauth/token.
type oauthRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	entries map[string][]int64 // client_id -> request timestamps (unix nanos)
}

func newOAuthRateLimiter(limit int, window time.Duration) *oauthRateLimiter {
	return &oauthRateLimiter{
		limit:   limit,
		window:  window,
		entries: make(map[string][]int64),
	}
}

func (l *oauthRateLimiter) allow(clientID string, now time.Time) (bool, int) {
	if l == nil || l.limit <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	nowNS := now.UTC().UnixNano()
	cutoff := nowNS - l.window.Nanoseconds()
	ts := l.entries[clientID]
	kept := ts[:0]
	for _, t := range ts {
		if t > cutoff {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.entries[clientID] = kept
		retrySec := int((kept[0]+l.window.Nanoseconds()-nowNS)/int64(time.Second)) + 1
		if retrySec < 1 {
			retrySec = 1
		}
		return false, retrySec
	}
	kept = append(kept, nowNS)
	l.entries[clientID] = kept
	return true, 0
}

func (s *Server) SetNowFunc(fn func() time.Time) {
	if fn == nil {
		fn = func() time.Time { return time.Now().UTC() }
	}
	s.nowFunc = fn
	if s.auth != nil {
		s.auth.SetNowFunc(fn)
	}
}

func (s *Server) SetOAuthTokenRateLimit(limit int, window time.Duration) {
	s.oauthLimiter = newOAuthRateLimiter(limit, window)
}

func (s *Server) oauthCSRFCookie() string {
	if s.cfg.Production {
		return "__Host-" + oauthCSRFCookieName
	}
	return oauthCSRFCookieName
}

func (s *Server) oauthIssuer() string {
	return strings.TrimRight(s.cfg.AppURL, "/")
}

func (s *Server) registerOAuthProtocolRoutes() {
	s.mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleOAuthMetadata)
	s.mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleOAuthProtectedResourceMetadata)
	s.mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.handleOAuthProtectedResourceMetadata)
	s.mux.HandleFunc("POST /oauth/register", s.handleOAuthRegister)
	s.mux.HandleFunc("GET /oauth/authorize", s.handleOAuthAuthorizeGet)
	s.mux.HandleFunc("POST /oauth/authorize", s.handleOAuthAuthorizePost)
	s.mux.HandleFunc("POST /oauth/token", s.handleOAuthToken)
	s.mux.HandleFunc("POST /oauth/revoke", s.handleOAuthRevoke)
}

func randomOAuthToken(prefix string) string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}

func parseAndValidateOAuthScopes(raw, allowedRaw string) ([]string, error) {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return nil, errors.New("scope is required")
	}
	allowedSet := map[string]bool{}
	for _, a := range strings.Fields(allowedRaw) {
		allowedSet[a] = true
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, sc := range fields {
		if _, ok := validOAuthScopes[sc]; !ok {
			return nil, fmt.Errorf("unsupported scope %q", sc)
		}
		if len(allowedSet) > 0 && !allowedSet[sc] {
			return nil, fmt.Errorf("scope %q is not allowed for this client", sc)
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	sort.Strings(out)
	return out, nil
}

// defaultRequestedOAuthScopes intersects store.DefaultOAuthScopes() with the client's
// allowed scopes when the client omits the scope parameter. High-privilege write scopes
// (automations:write, scheduling:write, bookings:write) are never granted by default.
func defaultRequestedOAuthScopes(allowedRaw string) string {
	allowedSet := map[string]bool{}
	for _, a := range strings.Fields(allowedRaw) {
		allowedSet[a] = true
	}
	var out []string
	for _, sc := range store.DefaultOAuthScopes() {
		if len(allowedSet) == 0 || allowedSet[sc] {
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		return allowedRaw
	}
	return strings.Join(out, " ")
}

func scopesSubset(requested []string, grantedRaw string) bool {
	granted := map[string]bool{}
	for _, g := range strings.Fields(grantedRaw) {
		granted[g] = true
	}
	for _, r := range requested {
		if !granted[r] {
			return false
		}
	}
	return len(requested) > 0
}

func mergeScopes(existingRaw string, requested []string) string {
	set := map[string]bool{}
	for _, sc := range strings.Fields(existingRaw) {
		if _, ok := validOAuthScopes[sc]; ok {
			set[sc] = true
		}
	}
	for _, sc := range requested {
		if _, ok := validOAuthScopes[sc]; ok {
			set[sc] = true
		}
	}
	out := make([]string, 0, len(set))
	for sc := range set {
		out = append(out, sc)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func isLoopbackHTTPURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// ValidateOAuthRedirectURI checks whether a redirect URI is syntactically valid
// for registration (exact HTTPS URI, or http://localhost:* / loopback in non-production).
func ValidateOAuthRedirectURI(raw string, production bool) error {
	if strings.TrimSpace(raw) != raw || raw == "" {
		return errors.New("redirect_uri must not be empty or contain surrounding whitespace")
	}
	if strings.Contains(raw, "*") {
		return errors.New("redirect_uri must not contain wildcards")
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" {
		return errors.New("redirect_uri must be an absolute URL")
	}
	if u.Fragment != "" {
		return errors.New("redirect_uri must not contain a fragment")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if production {
			return errors.New("http redirect_uri is not allowed in production")
		}
		if !isLoopbackHTTPURI(raw) {
			return errors.New("http redirect_uri is only allowed for localhost/loopback outside production")
		}
		return nil
	default:
		return errors.New("redirect_uri must use https (or http://localhost in development)")
	}
}

// ValidatePublicOAuthRedirectURI validates redirect URIs for public PKCE clients
// (RFC 8252 §7.3): https:// anywhere, or loopback http://localhost / http://127.0.0.1 / http://[::1].
func ValidatePublicOAuthRedirectURI(raw string) error {
	return ValidateOAuthRedirectURI(raw, false)
}

func (s *Server) matchRegisteredRedirectURI(cli *store.OAuthClient, redirectURI string) bool {
	if redirectURI == "" {
		return false
	}
	if cli.IsPublic() {
		if err := ValidatePublicOAuthRedirectURI(redirectURI); err != nil {
			return false
		}
	} else {
		if err := ValidateOAuthRedirectURI(redirectURI, s.cfg.Production); err != nil {
			return false
		}
	}
	for _, reg := range cli.RedirectURIs {
		if reg == redirectURI {
			return true
		}
	}
	return false
}

func verifyPKCES256(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

func setOAuthNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func writeOAuthErr(w http.ResponseWriter, status int, code, desc string) {
	setOAuthNoStore(w)
	body := map[string]string{"error": code}
	if desc != "" {
		body["error_description"] = desc
	}
	writeJSON(w, status, body)
}

func (s *Server) redirectOAuthError(w http.ResponseWriter, r *http.Request, redirectURI, state, errCode, desc string) {
	setOAuthNoStore(w)
	u, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, errCode, http.StatusBadRequest)
		return
	}
	q := u.Query()
	q.Set("error", errCode)
	if desc != "" {
		q.Set("error_description", desc)
	}
	if state != "" {
		q.Set("state", state)
	}
	// RFC 9207: include iss on error responses as well as success responses.
	q.Set("iss", s.oauthIssuer())
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) redirectOAuthCode(w http.ResponseWriter, r *http.Request, redirectURI, code, state string) {
	setOAuthNoStore(w)
	u, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	q := u.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	// RFC 9207: include iss on authorization responses.
	q.Set("iss", s.oauthIssuer())
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func renderOAuthErrorPage(w http.ResponseWriter, status int, title, detail string) {
	setOAuthNoStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s — VisiCal</title><style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#090d11;color:#e5eef5;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;padding:24px}
.card{max-width:420px;width:100%%;background:#111820;border:1px solid #22303d;border-radius:12px;padding:28px}
h1{margin:0 0 8px;font-size:18px;font-weight:600}
p{margin:0;color:#93a6b8;font-size:14px;line-height:1.5}
</style></head><body><main class="card"><h1>%s</h1><p>%s</p></main></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(detail))
}

// --- RFC 8414 & RFC 9728 Metadata ---

func (s *Server) mcpResourceURL(r *http.Request) string {
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/mcp"
}

func (s *Server) handleOAuthMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.oauthIssuer()
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/oauth/authorize",
		"token_endpoint":                                 issuer + "/oauth/token",
		"revocation_endpoint":                            issuer + "/oauth/revoke",
		"registration_endpoint":                          issuer + "/oauth/register",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"client_secret_basic", "none"},
		"revocation_endpoint_auth_methods_supported":     []string{"client_secret_basic", "none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"scopes_supported":                               store.AllOAuthScopes(),
		"authorization_response_iss_parameter_supported": true,
	})
}

func (s *Server) handleOAuthProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.mcpResourceURL(r),
		"authorization_servers":    []string{s.oauthIssuer()},
		"scopes_supported":         store.AllOAuthScopes(),
		"bearer_methods_supported": []string{"header"},
		"resource_documentation":   strings.TrimRight(s.cfg.PublicURL, "/") + "/docs#mcp",
	})
}

// --- RFC 7591 Dynamic Client Registration (Public PKCE MCP Clients) ---

func (s *Server) handleOAuthRegister(w http.ResponseWriter, r *http.Request) {
	setOAuthNoStore(w)
	if s.oauthRegLimiter != nil {
		if allowed, retryAfter := s.oauthRegLimiter.allow(apiRateBucketKey(r), s.nowFunc()); !allowed {
			w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
			writeOAuthErr(w, http.StatusTooManyRequests, "rate_limit_exceeded", "too many dynamic client registrations")
			return
		}
	}

	var in struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		Scope                   string   `json:"scope"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_client_metadata", "invalid JSON registration payload")
		return
	}

	name := strings.TrimSpace(in.ClientName)
	if name == "" {
		name = "MCP Client"
	}
	if len(name) > 80 {
		name = name[:80]
	}

	authMethod := strings.TrimSpace(in.TokenEndpointAuthMethod)
	if authMethod == "" {
		authMethod = "none"
	}
	// RFC 7591 §3.2.1: if a client sends client_secret_post, negotiate down to our supported client_secret_basic.
	if authMethod == "client_secret_post" {
		authMethod = "client_secret_basic"
	}
	if authMethod != "none" && authMethod != "client_secret_basic" {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_client_metadata", "supported token_endpoint_auth_method values: client_secret_basic, none")
		return
	}

	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 10 {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_redirect_uri", "between 1 and 10 redirect_uris are required")
		return
	}
	seenURI := map[string]bool{}
	cleanURIs := make([]string, 0, len(in.RedirectURIs))
	for _, rawURI := range in.RedirectURIs {
		u := strings.TrimSpace(rawURI)
		var vErr error
		if authMethod == "none" {
			vErr = ValidatePublicOAuthRedirectURI(u)
		} else {
			vErr = ValidateOAuthRedirectURI(u, s.cfg.Production)
		}
		if vErr != nil {
			writeOAuthErr(w, http.StatusBadRequest, "invalid_redirect_uri", vErr.Error())
			return
		}
		if !seenURI[u] {
			seenURI[u] = true
			cleanURIs = append(cleanURIs, u)
		}
	}

	if len(in.GrantTypes) > 0 {
		for _, gt := range in.GrantTypes {
			if gt != "authorization_code" && gt != "refresh_token" {
				writeOAuthErr(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported grant_type "+gt)
				return
			}
		}
	}
	if len(in.ResponseTypes) > 0 {
		for _, rt := range in.ResponseTypes {
			if rt != "code" {
				writeOAuthErr(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported response_type "+rt)
				return
			}
		}
	}

	allowedScopes := strings.Join(store.AllOAuthScopes(), " ")
	responseScope := strings.Join(store.DefaultOAuthScopes(), " ")
	if strings.TrimSpace(in.Scope) != "" {
		parsed, err := parseAndValidateOAuthScopes(in.Scope, allowedScopes)
		if err != nil {
			writeOAuthErr(w, http.StatusBadRequest, "invalid_client_metadata", err.Error())
			return
		}
		allowedScopes = strings.Join(parsed, " ")
		responseScope = allowedScopes
	}

	var rawSecret, secretHash string
	if authMethod == "client_secret_basic" {
		rawSecret = randomOAuthToken("vcs_")
		secretHash = auth.HashToken(rawSecret)
	}

	now := s.nowFunc().Unix()
	cli := &store.OAuthClient{
		Name:             name,
		ClientSecretHash: secretHash,
		RedirectURIs:     cleanURIs,
		AllowedScopes:    allowedScopes,
		CreatedAt:        now,
	}
	if err := s.store.CreateOAuthClient(r.Context(), cli); err != nil {
		writeOAuthErr(w, http.StatusInternalServerError, "server_error", "could not register OAuth client")
		return
	}

	resp := map[string]any{
		"client_id":                  cli.ClientID,
		"client_id_issued_at":        cli.CreatedAt,
		"client_name":                cli.Name,
		"redirect_uris":              cli.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": authMethod,
		"scope":                      responseScope,
	}
	if rawSecret != "" {
		resp["client_secret"] = rawSecret
		resp["client_secret_expires_at"] = 0
	}
	writeJSON(w, http.StatusCreated, resp)
}

// trustedOAuthAutoConsentScopes is the maximum scope ceiling that a configured
// first-party confidential OAuth client (TrustedOAuthClientIDs) may receive
// without showing an interactive consent screen. Elevated scopes (bookings,
// scheduling, automations/webhooks) always require explicit consent.
var trustedOAuthAutoConsentScopes = map[string]bool{
	store.OAuthScopeProfileRead:   true,
	store.OAuthScopeCalendarRead:  true,
	store.OAuthScopeCalendarWrite: true,
}

func (s *Server) isTrustedOAuthAutoConsent(cli *store.OAuthClient, scopes []string) bool {
	if cli == nil || cli.IsPublic() || len(scopes) == 0 {
		return false
	}
	trusted := false
	for _, id := range s.cfg.TrustedOAuthClientIDs {
		if strings.TrimSpace(id) == cli.ClientID {
			trusted = true
			break
		}
	}
	if !trusted {
		return false
	}
	for _, sc := range scopes {
		if !trustedOAuthAutoConsentScopes[sc] {
			return false
		}
	}
	return true
}

func (s *Server) upsertActiveOAuthGrant(r *http.Request, accountID, clientID string, scopes []string, canonicalScope string) (*store.OAuthGrant, error) {
	now := s.nowFunc().Unix()
	grant, gErr := s.store.GetActiveOAuthGrant(r.Context(), accountID, clientID)
	if gErr == nil && grant != nil {
		merged := mergeScopes(grant.Scopes, scopes)
		if err := s.store.UpdateOAuthGrantScopes(r.Context(), grant.ID, merged, now); err != nil {
			return nil, err
		}
		grant.Scopes = merged
		grant.UpdatedAt = now
		return grant, nil
	}
	grant = &store.OAuthGrant{
		AccountID: accountID,
		ClientID:  clientID,
		Scopes:    canonicalScope,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.CreateOAuthGrant(r.Context(), grant); err != nil {
		return nil, err
	}
	return grant, nil
}

// --- GET /oauth/authorize ---

func (s *Server) handleOAuthAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	setOAuthNoStore(w)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")

	q := r.URL.Query()
	clientID := strings.TrimSpace(q.Get("client_id"))
	redirectURI := strings.TrimSpace(q.Get("redirect_uri"))
	responseType := strings.TrimSpace(q.Get("response_type"))
	scopeRaw := strings.TrimSpace(q.Get("scope"))
	state := q.Get("state")
	codeChallenge := strings.TrimSpace(q.Get("code_challenge"))
	codeChallengeMethod := strings.TrimSpace(q.Get("code_challenge_method"))
	prompt := strings.TrimSpace(q.Get("prompt"))

	// RFC 6749 §4.1.2.1: never redirect if client_id or redirect_uri is invalid.
	if clientID == "" || redirectURI == "" {
		renderOAuthErrorPage(w, http.StatusBadRequest, "Invalid authorization request", "Missing client_id or redirect_uri.")
		return
	}
	cli, err := s.store.GetOAuthClientByClientID(r.Context(), clientID)
	if err != nil {
		renderOAuthErrorPage(w, http.StatusBadRequest, "Unknown application", "This OAuth client is not registered or has been revoked.")
		return
	}
	if !s.matchRegisteredRedirectURI(cli, redirectURI) {
		renderOAuthErrorPage(w, http.StatusBadRequest, "Invalid redirect URI", "The redirect_uri does not match a registered callback for this application.")
		return
	}

	// From here on, redirect_uri is verified, so protocol errors redirect with iss.
	if responseType != "code" {
		s.redirectOAuthError(w, r, redirectURI, state, "unsupported_response_type", "only response_type=code is supported")
		return
	}
	if codeChallenge == "" {
		s.redirectOAuthError(w, r, redirectURI, state, "invalid_request", "PKCE code_challenge is required")
		return
	}
	if codeChallengeMethod != "S256" {
		s.redirectOAuthError(w, r, redirectURI, state, "invalid_request", "code_challenge_method must be S256")
		return
	}
	if prompt != "" && prompt != "none" && prompt != "consent" {
		s.redirectOAuthError(w, r, redirectURI, state, "invalid_request", "unsupported prompt value (supported: none, consent)")
		return
	}
	if scopeRaw == "" && cli.AllowedScopes != "" {
		scopeRaw = defaultRequestedOAuthScopes(cli.AllowedScopes)
	}
	scopes, err := parseAndValidateOAuthScopes(scopeRaw, cli.AllowedScopes)
	if err != nil {
		s.redirectOAuthError(w, r, redirectURI, state, "invalid_scope", err.Error())
		return
	}
	canonicalScope := strings.Join(scopes, " ")

	// Require a signed-in VisiCal browser session.
	p, err := s.auth.AuthenticateBrowser(r)
	if err != nil {
		returnTo := r.URL.RequestURI()
		if prompt == "none" {
			// In suite trusted mode, attempt one silent prompt=none SSO check against the
			// suite issuer before reporting login_required so a browser signed in on another
			// suite app can link without ever having opened VisiCal first.
			if s.auth.Mode() == "trusted" && s.auth.SuiteIssuer() != "" && !s.auth.HasSSOChecked(r) {
				http.Redirect(w, r, "/auth/sso?return="+url.QueryEscape(returnTo), http.StatusSeeOther)
				return
			}
			s.redirectOAuthError(w, r, redirectURI, state, "login_required", "user is not signed in")
			return
		}
		if s.auth.Mode() == "oidc" {
			http.Redirect(w, r, "/auth/login?return="+url.QueryEscape(returnTo), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/?next="+url.QueryEscape(returnTo), http.StatusSeeOther)
		return
	}

	// Skip consent when the user already has an active grant covering all requested scopes,
	// or when the client is a configured first-party confidential suite client requesting
	// only calendar/profile scopes (unless prompt=consent explicitly asks for re-review).
	existingGrant, gErr := s.store.GetActiveOAuthGrant(r.Context(), p.Account.ID, cli.ClientID)
	if prompt != "consent" && gErr == nil && existingGrant != nil && scopesSubset(scopes, existingGrant.Scopes) {
		rawCode, err := s.issueOAuthAuthCode(r, cli.ClientID, p.Account.ID, existingGrant.ID, redirectURI, canonicalScope, codeChallenge)
		if err != nil {
			s.redirectOAuthError(w, r, redirectURI, state, "server_error", "could not issue authorization code")
			return
		}
		s.redirectOAuthCode(w, r, redirectURI, rawCode, state)
		return
	}
	if prompt != "consent" && s.isTrustedOAuthAutoConsent(cli, scopes) {
		grant, err := s.upsertActiveOAuthGrant(r, p.Account.ID, cli.ClientID, scopes, canonicalScope)
		if err != nil {
			s.redirectOAuthError(w, r, redirectURI, state, "server_error", "could not create grant")
			return
		}
		rawCode, err := s.issueOAuthAuthCode(r, cli.ClientID, p.Account.ID, grant.ID, redirectURI, canonicalScope, codeChallenge)
		if err != nil {
			s.redirectOAuthError(w, r, redirectURI, state, "server_error", "could not issue authorization code")
			return
		}
		s.redirectOAuthCode(w, r, redirectURI, rawCode, state)
		return
	}
	if prompt == "none" {
		s.redirectOAuthError(w, r, redirectURI, state, "consent_required", "user consent is required")
		return
	}

	// Render consent card (first connect, previously revoked, or scopes grew).
	// __Host- cookies require Path="/", Secure=true, and no Domain attribute.
	csrfToken := randomOAuthToken("")
	http.SetCookie(w, &http.Cookie{
		Name:     s.oauthCSRFCookie(),
		Value:    csrfToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})

	isExpanded := gErr == nil && existingGrant != nil
	s.renderConsentPage(w, cli, p.Account, scopes, isExpanded, map[string]string{
		"csrf_token":            csrfToken,
		"client_id":             clientID,
		"redirect_uri":          redirectURI,
		"response_type":         responseType,
		"scope":                 canonicalScope,
		"state":                 state,
		"code_challenge":        codeChallenge,
		"code_challenge_method": codeChallengeMethod,
	})
}

func (s *Server) renderConsentPage(w http.ResponseWriter, cli *store.OAuthClient, acc *store.Account, scopes []string, isExpanded bool, fields map[string]string) {
	setOAuthNoStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Frame-Options", "DENY")
	// Note: omit form-action 'self' so browsers allow the 302 redirect from POST /oauth/authorize to redirect_uri.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")

	var scopeItems strings.Builder
	for _, sc := range scopes {
		desc := validOAuthScopes[sc]
		scopeItems.WriteString(fmt.Sprintf(
			`<li><span class="scope-code">%s</span><span class="scope-desc">%s</span></li>`,
			html.EscapeString(sc), html.EscapeString(desc),
		))
	}

	var hiddenInputs strings.Builder
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		hiddenInputs.WriteString(fmt.Sprintf(
			`<input type="hidden" name="%s" value="%s">`,
			html.EscapeString(k), html.EscapeString(fields[k]),
		))
	}

	heading := fmt.Sprintf("Connect %s to VisiCal", cli.Name)
	sub := "This application is requesting access to your VisiCal calendar."
	if isExpanded {
		heading = fmt.Sprintf("%s is requesting additional access", cli.Name)
		sub = "Review the updated permissions before continuing."
	}

	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s — VisiCal</title>
<style>
  *{box-sizing:border-box}
  body{margin:0;min-height:100vh;display:grid;place-items:center;background:#090d11;color:#e5eef5;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;padding:24px}
  .card{max-width:440px;width:100%%;background:#111820;border:1px solid #22303d;border-radius:14px;padding:28px;box-shadow:0 16px 40px rgba(0,0,0,.35)}
  .brand{display:inline-flex;align-items:center;gap:8px;font-size:12px;font-weight:600;letter-spacing:.04em;text-transform:uppercase;color:#14b8a6;margin-bottom:14px}
  h1{margin:0 0 6px;font-size:20px;font-weight:600;line-height:1.3}
  .sub{margin:0 0 18px;font-size:13.5px;color:#93a6b8;line-height:1.5}
  .acct{background:#0c1218;border:1px solid #1e2a36;border-radius:8px;padding:10px 12px;margin-bottom:18px;font-size:13px}
  .acct strong{display:block;color:#e5eef5}
  .acct span{color:#8ea2b4;font-size:12px}
  .scopes-label{font-size:12px;font-weight:600;color:#93a6b8;text-transform:uppercase;letter-spacing:.04em;margin:0 0 8px}
  ul{list-style:none;margin:0 0 22px;padding:0;display:grid;gap:8px}
  li{background:#0c1218;border:1px solid #1e2a36;border-radius:8px;padding:10px 12px;display:grid;gap:3px}
  .scope-code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;color:#5eead4}
  .scope-desc{font-size:13px;color:#cfdbe6;line-height:1.4}
  .actions{display:flex;gap:10px;justify-content:flex-end}
  button{appearance:none;border-radius:8px;padding:10px 16px;font-size:13.5px;font-weight:600;cursor:pointer;border:1px solid transparent}
  .btn-deny{background:transparent;border-color:#2a3948;color:#c6d4e1}
  .btn-deny:hover{background:#18222c}
  .btn-allow{background:#14b8a6;color:#041311}
  .btn-allow:hover{background:#2dd4bf}
  .foot{margin:16px 0 0;font-size:12px;color:#788c9e;line-height:1.4}
</style>
</head>
<body>
<main class="card">
  <div class="brand">VisiCal</div>
  <h1>%s</h1>
  <p class="sub">%s</p>
  <div class="acct">
    <strong>%s</strong>
    <span>%s</span>
  </div>
  <div class="scopes-label">Permissions requested</div>
  <ul>%s</ul>
  <form method="POST" action="/oauth/authorize">
    %s
    <div class="actions">
      <button type="submit" name="decision" value="deny" class="btn-deny">Cancel</button>
      <button type="submit" name="decision" value="approve" class="btn-allow">Allow access</button>
    </div>
  </form>
  <p class="foot">You can revoke access at any time from VisiCal Settings &rarr; Connected apps.</p>
</main>
</body>
</html>`,
		html.EscapeString(heading),
		html.EscapeString(heading),
		html.EscapeString(sub),
		html.EscapeString(acc.Name),
		html.EscapeString(acc.Email),
		scopeItems.String(),
		hiddenInputs.String(),
	)
}

// --- POST /oauth/authorize ---

func (s *Server) handleOAuthAuthorizePost(w http.ResponseWriter, r *http.Request) {
	setOAuthNoStore(w)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")

	if err := r.ParseForm(); err != nil {
		renderOAuthErrorPage(w, http.StatusBadRequest, "Invalid request", "Could not parse form submission.")
		return
	}

	clientID := strings.TrimSpace(r.PostFormValue("client_id"))
	redirectURI := strings.TrimSpace(r.PostFormValue("redirect_uri"))
	responseType := strings.TrimSpace(r.PostFormValue("response_type"))
	scopeRaw := strings.TrimSpace(r.PostFormValue("scope"))
	state := r.PostFormValue("state")
	codeChallenge := strings.TrimSpace(r.PostFormValue("code_challenge"))
	codeChallengeMethod := strings.TrimSpace(r.PostFormValue("code_challenge_method"))
	decision := strings.TrimSpace(r.PostFormValue("decision"))
	csrfForm := r.PostFormValue("csrf_token")

	if clientID == "" || redirectURI == "" {
		renderOAuthErrorPage(w, http.StatusBadRequest, "Invalid authorization request", "Missing client_id or redirect_uri.")
		return
	}
	cli, err := s.store.GetOAuthClientByClientID(r.Context(), clientID)
	if err != nil {
		renderOAuthErrorPage(w, http.StatusBadRequest, "Unknown application", "This OAuth client is not registered or has been revoked.")
		return
	}
	if !s.matchRegisteredRedirectURI(cli, redirectURI) {
		renderOAuthErrorPage(w, http.StatusBadRequest, "Invalid redirect URI", "The redirect_uri does not match a registered callback for this application.")
		return
	}

	p, err := s.auth.AuthenticateBrowser(r)
	if err != nil {
		renderOAuthErrorPage(w, http.StatusUnauthorized, "Session expired", "Sign in to VisiCal and start the connection again.")
		return
	}

	// Verify CSRF cookie and clear it.
	csrfName := s.oauthCSRFCookie()
	csrfCookie, cErr := r.Cookie(csrfName)
	http.SetCookie(w, &http.Cookie{
		Name:     csrfName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	if cErr != nil || csrfForm == "" || subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(csrfForm)) != 1 {
		renderOAuthErrorPage(w, http.StatusForbidden, "Invalid authorization session", "Please go back and try connecting again.")
		return
	}

	if responseType != "code" {
		s.redirectOAuthError(w, r, redirectURI, state, "unsupported_response_type", "only response_type=code is supported")
		return
	}
	if codeChallenge == "" || codeChallengeMethod != "S256" {
		s.redirectOAuthError(w, r, redirectURI, state, "invalid_request", "PKCE S256 is required")
		return
	}
	if scopeRaw == "" && cli.AllowedScopes != "" {
		scopeRaw = defaultRequestedOAuthScopes(cli.AllowedScopes)
	}
	scopes, err := parseAndValidateOAuthScopes(scopeRaw, cli.AllowedScopes)
	if err != nil {
		s.redirectOAuthError(w, r, redirectURI, state, "invalid_scope", err.Error())
		return
	}
	canonicalScope := strings.Join(scopes, " ")

	if decision != "approve" {
		s.redirectOAuthError(w, r, redirectURI, state, "access_denied", "the user denied the request")
		return
	}

	grant, err := s.upsertActiveOAuthGrant(r, p.Account.ID, cli.ClientID, scopes, canonicalScope)
	if err != nil {
		s.redirectOAuthError(w, r, redirectURI, state, "server_error", "could not save grant")
		return
	}

	rawCode, err := s.issueOAuthAuthCode(r, cli.ClientID, p.Account.ID, grant.ID, redirectURI, canonicalScope, codeChallenge)
	if err != nil {
		s.redirectOAuthError(w, r, redirectURI, state, "server_error", "could not issue authorization code")
		return
	}
	s.redirectOAuthCode(w, r, redirectURI, rawCode, state)
}

func (s *Server) issueOAuthAuthCode(r *http.Request, clientID, accountID, grantID, redirectURI, scope, codeChallenge string) (string, error) {
	rawCode := randomOAuthToken("vc_ac_")
	now := s.nowFunc().Unix()
	code := &store.OAuthAuthCode{
		CodeHash:            auth.HashToken(rawCode),
		ClientID:            clientID,
		AccountID:           accountID,
		GrantID:             grantID,
		RedirectURI:         redirectURI,
		Scopes:              scope,
		CodeChallenge:       codeChallenge,
		CodeChallengeMethod: "S256",
		ExpiresAt:           now + oauthAuthCodeTTLSec,
		CreatedAt:           now,
	}
	if err := s.store.CreateOAuthAuthCode(r.Context(), code); err != nil {
		return "", err
	}
	return rawCode, nil
}

// parseOAuthClientAuth enforces HTTP Basic authentication only and rejects any
// client_secret sent in the form body, JSON body, or URL query string.
func (s *Server) parseOAuthFormAndClient(w http.ResponseWriter, r *http.Request) (*store.OAuthClient, url.Values, bool) {
	// Reject client_secret in query string.
	if r.URL.Query().Has("client_secret") {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "client_secret must be sent via HTTP Basic authentication only")
		return nil, nil, false
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "could not read request body")
		return nil, nil, false
	}

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	var vals url.Values
	if strings.HasPrefix(ct, "application/json") {
		// Reject JSON client_secret explicitly; also require application/x-www-form-urlencoded per RFC 6749.
		var obj map[string]any
		if json.Unmarshal(rawBody, &obj) == nil {
			if _, hasSecret := obj["client_secret"]; hasSecret {
				writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "client_secret must be sent via HTTP Basic authentication only")
				return nil, nil, false
			}
		}
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "Content-Type must be application/x-www-form-urlencoded")
		return nil, nil, false
	}

	vals, err = url.ParseQuery(string(rawBody))
	if err != nil {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return nil, nil, false
	}
	if vals.Has("client_secret") {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "client_secret must be sent via HTTP Basic authentication only")
		return nil, nil, false
	}

	clientID, clientSecret, ok := r.BasicAuth()
	if !ok {
		// Allow public PKCE clients (token_endpoint_auth_method="none") authenticated via form client_id.
		bodyClientID := strings.TrimSpace(vals.Get("client_id"))
		if bodyClientID != "" {
			cli, err := s.store.GetOAuthClientByClientID(r.Context(), bodyClientID)
			if err == nil && cli.IsPublic() {
				return cli, vals, true
			}
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="VisiCal OAuth"`)
		writeOAuthErr(w, http.StatusUnauthorized, "invalid_client", "HTTP Basic client authentication is required")
		return nil, nil, false
	}
	if clientID == "" || clientSecret == "" {
		w.Header().Set("WWW-Authenticate", `Basic realm="VisiCal OAuth"`)
		writeOAuthErr(w, http.StatusUnauthorized, "invalid_client", "HTTP Basic client authentication is required")
		return nil, nil, false
	}
	// RFC 6749 §2.3.1 allows form-urlencoded Basic credentials.
	if decID, err := url.QueryUnescape(clientID); err == nil {
		clientID = decID
	}
	if decSec, err := url.QueryUnescape(clientSecret); err == nil {
		clientSecret = decSec
	}

	if bodyClientID := strings.TrimSpace(vals.Get("client_id")); bodyClientID != "" && bodyClientID != clientID {
		writeOAuthErr(w, http.StatusUnauthorized, "invalid_client", "client_id does not match Basic credentials")
		return nil, nil, false
	}

	cli, err := s.store.GetOAuthClientByClientID(r.Context(), clientID)
	if err != nil || cli.IsPublic() {
		w.Header().Set("WWW-Authenticate", `Basic realm="VisiCal OAuth"`)
		writeOAuthErr(w, http.StatusUnauthorized, "invalid_client", "invalid client credentials")
		return nil, nil, false
	}
	presentedHash := auth.HashToken(clientSecret)
	if subtle.ConstantTimeCompare([]byte(cli.ClientSecretHash), []byte(presentedHash)) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="VisiCal OAuth"`)
		writeOAuthErr(w, http.StatusUnauthorized, "invalid_client", "invalid client credentials")
		return nil, nil, false
	}
	return cli, vals, true
}

// --- POST /oauth/token ---

func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	setOAuthNoStore(w)
	cli, form, ok := s.parseOAuthFormAndClient(w, r)
	if !ok {
		return
	}

	if allowed, retryAfter := s.oauthLimiter.allow(cli.ClientID, s.nowFunc()); !allowed {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
		writeOAuthErr(w, http.StatusTooManyRequests, "rate_limit_exceeded", "too many token requests for this client")
		return
	}

	grantType := strings.TrimSpace(form.Get("grant_type"))
	switch grantType {
	case "authorization_code":
		s.handleOAuthTokenAuthCode(w, r, cli, form)
	case "refresh_token":
		s.handleOAuthTokenRefresh(w, r, cli, form)
	default:
		writeOAuthErr(w, http.StatusBadRequest, "unsupported_grant_type", "supported grant types: authorization_code, refresh_token")
	}
}

func (s *Server) handleOAuthTokenAuthCode(w http.ResponseWriter, r *http.Request, cli *store.OAuthClient, form url.Values) {
	rawCode := strings.TrimSpace(form.Get("code"))
	redirectURI := strings.TrimSpace(form.Get("redirect_uri"))
	codeVerifier := strings.TrimSpace(form.Get("code_verifier"))
	if rawCode == "" || redirectURI == "" || codeVerifier == "" {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "code, redirect_uri, and code_verifier are required")
		return
	}

	now := s.nowFunc().Unix()
	var resp oauthTokenResponse
	var verifyErrMsg string

	_, err := s.store.ExchangeOAuthAuthCodeAtomic(
		r.Context(),
		auth.HashToken(rawCode),
		now,
		func(c *store.OAuthAuthCode) error {
			if c.ClientID != cli.ClientID {
				verifyErrMsg = "authorization code was issued to a different client"
				return errors.New(verifyErrMsg)
			}
			if c.RedirectURI != redirectURI {
				verifyErrMsg = "redirect_uri mismatch"
				return errors.New(verifyErrMsg)
			}
			if c.CodeChallengeMethod != "S256" || !verifyPKCES256(codeVerifier, c.CodeChallenge) {
				verifyErrMsg = "invalid PKCE code_verifier"
				return errors.New(verifyErrMsg)
			}
			return nil
		},
		func(c *store.OAuthAuthCode) (*store.OAuthAccessToken, *store.OAuthRefreshToken, error) {
			rawAT := randomOAuthToken("vc_at_")
			rawRT := randomOAuthToken("vc_rt_")
			resp = oauthTokenResponse{
				AccessToken:  rawAT,
				TokenType:    "Bearer",
				ExpiresIn:    oauthAccessTokenTTLSec,
				RefreshToken: rawRT,
				Scope:        c.Scopes,
			}
			at := &store.OAuthAccessToken{
				TokenHash: auth.HashToken(rawAT),
				GrantID:   c.GrantID,
				AccountID: c.AccountID,
				ClientID:  c.ClientID,
				Scopes:    c.Scopes,
				ExpiresAt: now + oauthAccessTokenTTLSec,
				CreatedAt: now,
			}
			rt := &store.OAuthRefreshToken{
				TokenHash: auth.HashToken(rawRT),
				GrantID:   c.GrantID,
				AccountID: c.AccountID,
				ClientID:  c.ClientID,
				Scopes:    c.Scopes,
				ExpiresAt: now + oauthRefreshTokenTTLSec,
				CreatedAt: now,
			}
			return at, rt, nil
		},
	)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrOAuthCodeReused):
			writeOAuthErr(w, http.StatusBadRequest, "invalid_grant", "authorization code already used; grant revoked")
		case errors.Is(err, store.ErrOAuthCodeExpired):
			writeOAuthErr(w, http.StatusBadRequest, "invalid_grant", "authorization code expired")
		case errors.Is(err, store.ErrOAuthTokenRevoked), errors.Is(err, store.ErrNotFound):
			writeOAuthErr(w, http.StatusBadRequest, "invalid_grant", "invalid authorization code")
		case verifyErrMsg != "":
			writeOAuthErr(w, http.StatusBadRequest, "invalid_grant", verifyErrMsg)
		default:
			writeOAuthErr(w, http.StatusInternalServerError, "server_error", "token exchange failed")
		}
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleOAuthTokenRefresh(w http.ResponseWriter, r *http.Request, cli *store.OAuthClient, form url.Values) {
	rawRT := strings.TrimSpace(form.Get("refresh_token"))
	if rawRT == "" {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}
	reqScopeRaw := strings.TrimSpace(form.Get("scope"))

	now := s.nowFunc().Unix()
	var resp oauthTokenResponse
	var scopeErr error

	res, err := s.store.RotateOAuthRefreshTokenAtomic(
		r.Context(),
		auth.HashToken(rawRT),
		cli.ClientID,
		now,
		oauthRefreshGraceSec,
		func(rt *store.OAuthRefreshToken) (*store.OAuthAccessToken, *store.OAuthRefreshToken, string, error) {
			effectiveScope := rt.Scopes
			if reqScopeRaw != "" {
				parsed, err := parseAndValidateOAuthScopes(reqScopeRaw, cli.AllowedScopes)
				if err != nil || !scopesSubset(parsed, rt.Scopes) {
					scopeErr = errors.New("requested scope exceeds original grant")
					return nil, nil, "", scopeErr
				}
				effectiveScope = strings.Join(parsed, " ")
			}

			newRawAT := randomOAuthToken("vc_at_")
			newRawRT := randomOAuthToken("vc_rt_")
			resp = oauthTokenResponse{
				AccessToken:  newRawAT,
				TokenType:    "Bearer",
				ExpiresIn:    oauthAccessTokenTTLSec,
				RefreshToken: newRawRT,
				Scope:        effectiveScope,
			}
			payloadBytes, err := json.Marshal(resp)
			if err != nil {
				return nil, nil, "", err
			}
			encPayload, err := s.box.Encrypt(payloadBytes)
			if err != nil {
				return nil, nil, "", err
			}

			at := &store.OAuthAccessToken{
				TokenHash: auth.HashToken(newRawAT),
				GrantID:   rt.GrantID,
				AccountID: rt.AccountID,
				ClientID:  rt.ClientID,
				Scopes:    effectiveScope,
				ExpiresAt: now + oauthAccessTokenTTLSec,
				CreatedAt: now,
			}
			nextRT := &store.OAuthRefreshToken{
				TokenHash: auth.HashToken(newRawRT),
				GrantID:   rt.GrantID,
				AccountID: rt.AccountID,
				ClientID:  rt.ClientID,
				Scopes:    effectiveScope,
				ExpiresAt: now + oauthRefreshTokenTTLSec,
				CreatedAt: now,
			}
			return at, nextRT, encPayload, nil
		},
	)
	if err != nil {
		switch {
		case scopeErr != nil:
			writeOAuthErr(w, http.StatusBadRequest, "invalid_scope", scopeErr.Error())
		case errors.Is(err, store.ErrOAuthRefreshReplay):
			writeOAuthErr(w, http.StatusBadRequest, "invalid_grant", "refresh token already rotated; grant revoked")
		case errors.Is(err, store.ErrOAuthTokenRevoked), errors.Is(err, store.ErrOAuthTokenExpired),
			errors.Is(err, store.ErrOAuthClientMismatch), errors.Is(err, store.ErrNotFound):
			writeOAuthErr(w, http.StatusBadRequest, "invalid_grant", "invalid or expired refresh token")
		default:
			writeOAuthErr(w, http.StatusInternalServerError, "server_error", "token refresh failed")
		}
		return
	}

	if res.GraceHit {
		plain, err := s.box.Decrypt(res.GracePayloadEnc)
		if err != nil {
			writeOAuthErr(w, http.StatusInternalServerError, "server_error", "could not replay grace response")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(plain)
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

// --- POST /oauth/revoke (RFC 7009) ---

func (s *Server) handleOAuthRevoke(w http.ResponseWriter, r *http.Request) {
	setOAuthNoStore(w)
	cli, form, ok := s.parseOAuthFormAndClient(w, r)
	if !ok {
		return
	}
	rawTok := strings.TrimSpace(form.Get("token"))
	if rawTok == "" {
		writeOAuthErr(w, http.StatusBadRequest, "invalid_request", "token is required")
		return
	}
	if err := s.store.RevokeOAuthTokenByHash(r.Context(), cli.ClientID, auth.HashToken(rawTok), s.nowFunc().Unix()); err != nil {
		writeOAuthErr(w, http.StatusInternalServerError, "server_error", "revocation failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

// --- Settings -> Connected Apps ---

func (s *Server) handleListOAuthGrants(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	grants, err := s.store.ListOAuthGrantsByAccount(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
}

func (s *Server) handleRevokeOAuthGrant(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "grant id required")
		return
	}
	if err := s.store.RevokeOAuthGrant(r.Context(), id, p.Account.ID, s.nowFunc().Unix()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "connected app not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}
