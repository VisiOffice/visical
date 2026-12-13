package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/store"
	"github.com/VisiOffice/webauth"
	"golang.org/x/crypto/bcrypt"
)

const (
	SessionCookieName = "visical_session"
	DefaultSessionTTL = 30 * 24 * time.Hour
)

var (
	ErrUnauthenticated = errors.New("unauthenticated")
	ErrInvalidToken    = errors.New("invalid_token")
)

type Principal struct {
	Account      *store.Account
	ActorType    string // "host" | "token" | "client" | "oauth"
	ActorID      string
	Scope        string   // "read" | "propose" | "act" (host / agent token / embed client)
	OAuthScopes  []string // non-empty when ActorType == "oauth"
	OAuthGrantID string
	EventTypeIDs []string
	ClientID     string // non-empty when authenticated via embedding product or OAuth client
}

func (p *Principal) AllowsScope(required string) bool {
	if p.ActorType == "oauth" {
		return false
	}
	switch required {
	case "", store.ScopeRead:
		return p.Scope == store.ScopeRead || p.Scope == store.ScopePropose || p.Scope == store.ScopeAct
	case store.ScopePropose:
		return p.Scope == store.ScopePropose || p.Scope == store.ScopeAct
	case store.ScopeAct:
		return p.Scope == store.ScopeAct
	default:
		return false
	}
}

func (p *Principal) HasOAuthScope(required string) bool {
	if p.ActorType != "oauth" {
		return false
	}
	if required == "*" {
		return len(p.OAuthScopes) > 0
	}
	for _, sc := range p.OAuthScopes {
		if sc == required {
			return true
		}
		// bookings:write implies bookings:propose (full write tokens can also propose/reschedule).
		if required == store.OAuthScopeBookingsPropose && sc == store.OAuthScopeBookingsWrite {
			return true
		}
	}
	return false
}

func (p *Principal) AllowsEventType(eventTypeID string) bool {
	if len(p.EventTypeIDs) == 0 {
		return true
	}
	for _, id := range p.EventTypeIDs {
		if id == eventTypeID {
			return true
		}
	}
	return false
}

func (p *Principal) Actor() store.Actor {
	return store.Actor{
		Type:      p.ActorType,
		ID:        p.ActorID,
		AccountID: p.Account.ID,
	}
}

type Config struct {
	OIDCIssuer        string
	OIDCClientID      string
	OIDCClientSecret  string
	TrustedAuth       bool // headless API-only sign-in against issuer's /api/apps/auth/* (e.g. VisiGrid)
	TurnstileSiteKey  string
	TrustedHTTPClient *http.Client
	OIDCHTTPClient    *http.Client
	SessionTTL        time.Duration
	Now               func() time.Time
	PublicOrigin      string
	Production        bool
}

type Manager struct {
	store   store.Store
	cfg     Config
	oidc    *webauth.Auth
	trusted *TrustedClient
	suite   *suiteSSO
}

func NewManager(ctx context.Context, st store.Store, cfg Config) (*Manager, error) {
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = DefaultSessionTTL
	}
	m := &Manager{store: st, cfg: cfg}
	if cfg.TrustedAuth && cfg.OIDCIssuer != "" && cfg.OIDCClientID != "" && cfg.OIDCClientSecret != "" {
		m.trusted = &TrustedClient{
			Issuer:       strings.TrimRight(cfg.OIDCIssuer, "/"),
			ClientID:     cfg.OIDCClientID,
			ClientSecret: cfg.OIDCClientSecret,
			HTTPClient:   cfg.TrustedHTTPClient,
		}
		m.suite = newSuiteSSO(cfg)
		return m, nil
	}
	if cfg.OIDCIssuer != "" {
		wa, err := webauth.New(ctx, webauth.Config{
			Issuer:       cfg.OIDCIssuer,
			ClientID:     cfg.OIDCClientID,
			ClientSecret: cfg.OIDCClientSecret,
			PublicOrigin: cfg.PublicOrigin,
			Production:   cfg.Production,
			CookiePrefix: "visical",
			SessionTTL:   cfg.SessionTTL,
			Sessions:     st.WebSessions(),
			ValidCache:   -1, // disable in-memory positive cache so back-channel logout takes effect immediately
			HTTPClient:   cfg.OIDCHTTPClient,
			Now:          cfg.Now,
		}, webauth.Hooks{})
		if err != nil {
			return nil, err
		}
		m.oidc = wa
		if cfg.OIDCClientID != "" {
			m.suite = newSuiteSSO(cfg)
		}
	}
	return m, nil
}

// Close stops any background session sweep goroutines.
func (m *Manager) Close() {
	if m != nil && m.oidc != nil {
		m.oidc.Close()
	}
}

func (m *Manager) Mode() string {
	if m.trusted != nil {
		return "trusted"
	}
	if m.oidc != nil {
		return "oidc"
	}
	return "local"
}

func (m *Manager) Trusted() *TrustedClient { return m.trusted }

func (m *Manager) TurnstileSiteKey() string { return m.cfg.TurnstileSiteKey }

func (m *Manager) Issuer() string { return strings.TrimRight(m.cfg.OIDCIssuer, "/") }

func (m *Manager) ClientID() string { return m.cfg.OIDCClientID }

func (m *Manager) CallbackURL() string {
	if m.oidc != nil {
		return m.oidc.Callback()
	}
	return strings.TrimRight(m.cfg.PublicOrigin, "/") + webauth.CallbackPath
}

func (m *Manager) sessionCookieName() string {
	if m.cfg.Production {
		return "__Host-" + SessionCookieName
	}
	return SessionCookieName
}

func (m *Manager) mfaCookieName() string {
	if m.cfg.Production {
		return "__Host-" + MFACookieName
	}
	return MFACookieName
}

func (m *Manager) SetMFACookie(w http.ResponseWriter, challengeID string) {
	http.SetCookie(w, &http.Cookie{
		Name:     m.mfaCookieName(),
		Value:    challengeID,
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
}

func (m *Manager) ClearMFACookie(w http.ResponseWriter) {
	if m.cfg.Production {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-" + MFACookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
	http.SetCookie(w, &http.Cookie{
		Name:     MFACookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (m *Manager) MFAChallenge(r *http.Request) string {
	if c, err := r.Cookie(m.mfaCookieName()); err == nil {
		return c.Value
	}
	return ""
}

// FindOrProvisionAccount resolves an existing account by (issuer, subject) or
// creates one with a default Mon-Fri 9:00-17:00 schedule and starter 30min event type.
func (m *Manager) FindOrProvisionAccount(ctx context.Context, issuer, subject, email, name string) (*store.Account, error) {
	return m.FindOrProvisionAccountWithTZ(ctx, issuer, subject, email, name, "UTC")
}

// FindOrProvisionAccountWithTZ is like FindOrProvisionAccount but initializes a newly
// provisioned account (and its starter default schedule) in the supplied IANA timezone
// when valid, falling back to UTC.
func (m *Manager) FindOrProvisionAccountWithTZ(ctx context.Context, issuer, subject, email, name, timezone string) (*store.Account, error) {
	acc, err := m.store.GetAccountByIssuerSubject(ctx, issuer, subject)
	if !errors.Is(err, store.ErrNotFound) {
		return acc, err
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "UTC"
	} else if _, tzErr := time.LoadLocation(tz); tzErr != nil {
		tz = "UTC"
	}
	slug := defaultSlugFromEmail(email)
	if name == "" {
		name = slug
	}
	acc = &store.Account{
		Issuer:   issuer,
		Subject:  subject,
		Slug:     slug,
		Email:    email,
		Name:     name,
		Timezone: tz,
	}
	if err := m.store.CreateAccount(ctx, acc); err != nil {
		acc.Slug = slug + "-" + store.NewID("u")[2:8]
		if err := m.store.CreateAccount(ctx, acc); err != nil {
			return nil, err
		}
	}
	actor := store.Actor{Type: "host", ID: acc.ID, AccountID: acc.ID}
	defaultSch := &store.Schedule{
		OwnerType: store.OwnerAccount,
		OwnerID:   acc.ID,
		Name:      "Working Hours",
		Timezone:  acc.Timezone,
		IsDefault: true,
		Weekly: []core.WeeklyWindow{
			{Weekday: 1, StartMin: 9 * 60, EndMin: 17 * 60},
			{Weekday: 2, StartMin: 9 * 60, EndMin: 17 * 60},
			{Weekday: 3, StartMin: 9 * 60, EndMin: 17 * 60},
			{Weekday: 4, StartMin: 9 * 60, EndMin: 17 * 60},
			{Weekday: 5, StartMin: 9 * 60, EndMin: 17 * 60},
		},
	}
	if err := m.store.CreateSchedule(ctx, defaultSch, actor); err == nil {
		_ = m.store.CreateEventType(ctx, &store.EventType{
			OwnerType:      store.OwnerAccount,
			OwnerID:        acc.ID,
			ScheduleID:     defaultSch.ID,
			Slug:           "30min",
			Name:           "30 Minute Meeting",
			Description:    "A quick 30-minute conversation.",
			DurationMin:    30,
			StepMin:        30,
			MaxAdvanceDays: 60,
			LocationType:   "custom",
			LocationValue:  "Video call",
			Active:         true,
		}, actor)
	}
	return acc, nil
}

func (m *Manager) MountOIDCRoutes(mux *http.ServeMux) {
	if m.oidc != nil {
		m.oidc.Routes(mux)
	}
}

func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func (m *Manager) IssueLocalSession(ctx context.Context, w http.ResponseWriter, accountID string) error {
	return m.IssueLocalSessionWithSID(ctx, w, accountID, "")
}

func (m *Manager) IssueLocalSessionWithSID(ctx context.Context, w http.ResponseWriter, accountID, sid string) error {
	raw := store.NewSecretToken()
	now := store.NowUnix()
	ttl := m.cfg.SessionTTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	sess := &store.Session{
		AccountID: accountID,
		TokenHash: HashToken(raw),
		SID:       strings.TrimSpace(sid),
		ExpiresAt: now + int64(ttl.Seconds()),
		CreatedAt: now,
	}
	if err := m.store.CreateSession(ctx, sess); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     m.sessionCookieName(),
		Value:    raw,
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
	return nil
}

// AttachSessionSID associates an OIDC sid with the request's current local session cookie.
func (m *Manager) AttachSessionSID(ctx context.Context, r *http.Request, sid string) error {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return nil
	}
	c, err := r.Cookie(m.sessionCookieName())
	if err != nil || c.Value == "" {
		return nil
	}
	return m.store.UpdateSessionSIDByTokenHash(ctx, HashToken(c.Value), sid)
}

func (m *Manager) ClearLocalSession(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(m.sessionCookieName()); err == nil && c.Value != "" {
		_ = m.store.DeleteSessionByTokenHash(ctx, HashToken(c.Value))
	}
	if m.cfg.Production {
		if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
			_ = m.store.DeleteSessionByTokenHash(ctx, HashToken(c.Value))
		}
	}
	if m.oidc != nil {
		if sess, ok := m.oidc.Current(r); ok {
			_, _ = m.store.WebSessions().Delete(ctx, sess.ID)
		}
	}
	if m.cfg.Production {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-" + SessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.cfg.Production,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// ClearAllSessions ends every browser session of acc across both local/headless
// sessions and webauth OIDC sessions ("Sign out everywhere").
func (m *Manager) ClearAllSessions(ctx context.Context, w http.ResponseWriter, r *http.Request, acc *store.Account) (int64, error) {
	var total int64
	if n, err := m.store.DeleteSessionsByAccount(ctx, acc.ID); err != nil {
		return 0, err
	} else {
		total += n
	}
	if acc.Issuer != "" && acc.Subject != "" {
		if n, err := m.store.WebSessions().DeleteFor(ctx, acc.Issuer, acc.Subject); err != nil {
			return total, err
		} else {
			total += n
		}
	}
	m.ClearLocalSession(ctx, w, r)
	return total, nil
}

func (m *Manager) nowUnix() int64 {
	if m.cfg.Now != nil {
		return m.cfg.Now().UTC().Unix()
	}
	return store.NowUnix()
}

// SetNowFunc overrides the clock used for token/session expiry checks (for tests).
func (m *Manager) SetNowFunc(fn func() time.Time) {
	m.cfg.Now = fn
	if m.suite != nil {
		m.suite.now = fn
	}
}

// AuthenticateBrowser authenticates ONLY a browser session cookie (OIDC webauth
// session or local/trusted session cookie). Used by /oauth/authorize so bearer
// tokens and client credentials can never drive interactive OAuth consent.
func (m *Manager) AuthenticateBrowser(r *http.Request) (*Principal, error) {
	ctx := r.Context()

	// OIDC session via VisiOffice/webauth
	if m.oidc != nil {
		if sess, ok := m.oidc.Current(r); ok {
			acc, err := m.FindOrProvisionAccount(ctx, sess.Identity.Issuer, sess.Identity.Subject, sess.Identity.Email, sess.Identity.Name)
			if err != nil {
				return nil, err
			}
			return &Principal{
				Account:   acc,
				ActorType: "host",
				ActorID:   acc.ID,
				Scope:     store.ScopeAct,
			}, nil
		}
	}

	// Built-in local / headless trusted session cookie (strictly __Host- in production)
	if c, err := r.Cookie(m.sessionCookieName()); err == nil && c.Value != "" {
		sess, err := m.store.GetSessionByTokenHash(ctx, HashToken(c.Value))
		if err == nil && sess.ExpiresAt > m.nowUnix() {
			acc, err := m.store.GetAccountByID(ctx, sess.AccountID)
			if err == nil {
				return &Principal{
					Account:   acc,
					ActorType: "host",
					ActorID:   acc.ID,
					Scope:     store.ScopeAct,
				}, nil
			}
		}
	}

	return nil, ErrUnauthenticated
}

// Authenticate inspects Bearer OAuth/agent tokens, Basic embedding client credentials,
// OIDC webauth sessions, and local owner session cookies.
func (m *Manager) Authenticate(r *http.Request) (*Principal, error) {
	ctx := r.Context()

	// 1. Bearer token: OAuth access token (vc_at_...) or Agent API token (vcal_...)
	if hdr := r.Header.Get("Authorization"); hdr != "" {
		if strings.HasPrefix(hdr, "Bearer ") {
			raw := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
			if raw == "" {
				return nil, ErrInvalidToken
			}
			if strings.HasPrefix(raw, "vc_at_") {
				now := m.nowUnix()
				tok, err := m.store.GetOAuthAccessTokenByHash(ctx, HashToken(raw), now)
				if err != nil {
					return nil, ErrInvalidToken
				}
				acc, err := m.store.GetAccountByID(ctx, tok.AccountID)
				if err != nil {
					return nil, ErrInvalidToken
				}
				_ = m.store.TouchOAuthGrant(ctx, tok.GrantID, now)
				return &Principal{
					Account:      acc,
					ActorType:    "oauth",
					ActorID:      tok.GrantID,
					OAuthScopes:  strings.Fields(tok.Scopes),
					OAuthGrantID: tok.GrantID,
					ClientID:     tok.ClientID,
				}, nil
			}

			tok, err := m.store.GetAgentTokenByHash(ctx, HashToken(raw))
			if err != nil {
				return nil, ErrInvalidToken
			}
			acc, err := m.store.GetAccountByID(ctx, tok.AccountID)
			if err != nil {
				return nil, ErrInvalidToken
			}
			_ = m.store.TouchAgentToken(ctx, tok.ID, m.nowUnix())
			return &Principal{
				Account:      acc,
				ActorType:    "token",
				ActorID:      tok.ID,
				Scope:        tok.Scope,
				EventTypeIDs: tok.EventTypeIDs,
			}, nil
		}

		// 2. Embedding product Basic auth: client_id:client_secret
		if clientID, clientSecret, ok := r.BasicAuth(); ok && clientID != "" {
			cli, err := m.store.GetEmbedClientByClientID(ctx, clientID)
			if err != nil || !CheckPassword(cli.ClientSecretHash, clientSecret) {
				return nil, ErrInvalidToken
			}
			acc, err := m.store.GetAccountByID(ctx, cli.OwnerAccountID)
			if err != nil {
				return nil, ErrInvalidToken
			}
			return &Principal{
				Account:   acc,
				ActorType: "client",
				ActorID:   cli.ID,
				Scope:     store.ScopeAct,
				ClientID:  cli.ClientID,
			}, nil
		}
	}

	// 3 & 4. Browser session (webauth OIDC or local/headless session cookie)
	return m.AuthenticateBrowser(r)
}

func defaultSlugFromEmail(email string) string {
	local := strings.Split(strings.ToLower(email), "@")[0]
	var b strings.Builder
	for _, r := range local {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '.' || r == '_' {
			b.WriteRune('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) < 2 {
		return "host-" + store.NewID("h")[2:8]
	}
	return s
}
