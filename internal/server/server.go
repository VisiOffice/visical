package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/VisiOffice/visical/api"
	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/calendar"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/notify"
	"github.com/VisiOffice/visical/internal/store"
	"github.com/VisiOffice/webauth"
)

type Config struct {
	PublicURL             string   // runtime site address for booking links, e.g. https://visical.app
	AppURL                string   // host app origin for OAuth redirects, e.g. https://cal.visioffice.app (defaults to PublicURL)
	AltAppURLs            []string // optional legacy/alternate app origins accepted during domain transitions (e.g. https://app.visical.app)
	WebDir                string   // optional built SPA directory
	Production            bool     // enforces https-only redirect URIs and Secure cookies
	Calendar              *calendar.Service
	Notify                *notify.Service
	EncryptionBox         *crypto.Box
	DefaultTwilio         notify.TwilioConfig
	MailURL               string       // optional VisiMail base URL (VISICAL_MAIL_URL) for sending iTIP replies when answered in VisiCal
	MailSecret            string       // optional shared Bearer secret for VisiMail reply hook (VISICAL_MAIL_SECRET)
	MailHTTPClient        *http.Client // optional HTTP client for VisiMail reply hook (tests)
	TrustedOAuthClientIDs []string     // pre-registered confidential OAuth client_ids that skip consent for calendar scopes (VISICAL_OAUTH_TRUSTED_CLIENTS)
}

type RegisteredRoute struct {
	Method string
	Path   string
}

type Server struct {
	store             store.Store
	engine            *core.Engine
	auth              *auth.Manager
	cal               *calendar.Service
	notify            *notify.Service
	box               *crypto.Box
	cfg               Config
	mux               *http.ServeMux
	routes            []RegisteredRoute
	webhookHTTPClient *http.Client
	nowFunc           func() time.Time
	oauthLimiter      *oauthRateLimiter
	oauthRegLimiter   *oauthRateLimiter
	apiLimiter        *apiRateLimiter
	idempotency       *idempotencyStore
}

func New(st store.Store, eng *core.Engine, authMgr *auth.Manager, cfg Config) *Server {
	box := cfg.EncryptionBox
	if box == nil {
		box, _ = crypto.NewRandomBox()
	}
	s := &Server{
		store:           st,
		engine:          eng,
		auth:            authMgr,
		cal:             cfg.Calendar,
		notify:          cfg.Notify,
		box:             box,
		cfg:             cfg,
		mux:             http.NewServeMux(),
		nowFunc:         func() time.Time { return time.Now().UTC() },
		oauthLimiter:    newOAuthRateLimiter(oauthDefaultRateMax, oauthDefaultRateWindow),
		oauthRegLimiter: newOAuthRateLimiter(10, time.Minute),
		apiLimiter:      newAPIRateLimiter(apiDefaultRateLimit, apiDefaultRateWindow),
		idempotency:     newIdempotencyStore(),
	}
	if s.cal != nil {
		s.cal.SetOnBookingChanged(func(ctx context.Context, eventType string, b *store.Booking) {
			s.dispatchWebhookEvent(ctx, b.OwnerType, b.OwnerID, eventType, b)
			if s.notify != nil {
				if et, err := s.store.GetEventTypeByID(ctx, b.EventTypeID); err == nil {
					switch eventType {
					case "booking.rescheduled":
						_ = s.notify.SendBookingRescheduled(ctx, et, b)
					case "booking.cancelled":
						_ = s.notify.SendBookingCancelled(ctx, et, b)
					}
				}
			}
		})
	}
	if s.cfg.PublicURL == "" {
		s.cfg.PublicURL = "http://localhost:8080"
	}
	s.cfg.PublicURL = strings.TrimRight(s.cfg.PublicURL, "/")
	if s.cfg.AppURL == "" {
		s.cfg.AppURL = s.cfg.PublicURL
	}
	s.cfg.AppURL = strings.TrimRight(s.cfg.AppURL, "/")
	for i := range s.cfg.AltAppURLs {
		s.cfg.AltAppURLs[i] = strings.TrimRight(strings.TrimSpace(s.cfg.AltAppURLs[i]), "/")
	}

	s.auth.MountOIDCRoutes(s.mux)
	s.registerSuiteAuthRoutes()
	s.registerOAuthProtocolRoutes()
	s.registerMCPRoutes()
	s.registerAPIRoutes()

	// Health probe for kamal-proxy / load balancers.
	s.mux.HandleFunc("GET /up", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	// Serve OpenAPI spec at /openapi.yaml (public routes by default; pass ?include_internal=1 for full spec).
	s.mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.URL.Query().Get("include_internal") == "1" {
			_, _ = w.Write(api.OpenAPIYAML)
			return
		}
		pub, err := api.PublicOpenAPIYAML()
		if err != nil {
			_, _ = w.Write(api.OpenAPIYAML)
			return
		}
		_, _ = w.Write(pub)
	})

	// Optional static web UI fallback (SPA).
	if s.cfg.WebDir != "" {
		s.mux.HandleFunc("/", s.serveSPA)
	}

	return s
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := sanitizeRequestID(r.Header.Get("X-Request-Id"))
		if reqID == "" {
			reqID = newRequestID()
		}
		w.Header().Set("X-Request-Id", reqID)

		// CORS for public booking, OAuth discovery/token/register, and remote MCP endpoints.
		if strings.HasPrefix(r.URL.Path, "/api/v1/public/") ||
			strings.HasPrefix(r.URL.Path, "/.well-known/") ||
			r.URL.Path == "/oauth/register" ||
			r.URL.Path == "/oauth/token" ||
			r.URL.Path == "/oauth/revoke" ||
			r.URL.Path == "/mcp" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key, X-Request-Id, Mcp-Session-Id, MCP-Protocol-Version")
			w.Header().Set("Access-Control-Expose-Headers", "WWW-Authenticate, X-Request-Id, Mcp-Session-Id")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}

		// Per-principal / per-IP sliding-window rate limit on /api/v1/* routes.
		if strings.HasPrefix(r.URL.Path, "/api/v1/") && r.URL.Path != "/api/v1/health" && s.apiLimiter != nil {
			allowed, limit, remaining, resetUnix, retryAfter := s.apiLimiter.check(apiRateBucketKey(r), s.nowFunc())
			if limit > 0 {
				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
				w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(resetUnix, 10))
			}
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				writeErrCode(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded; retry after "+strconv.Itoa(retryAfter)+"s")
				return
			}
		}

		s.serveWithIdempotency(w, r, s.mux)
	})
}

func (s *Server) RegisteredAPIRoutes() []RegisteredRoute {
	out := make([]RegisteredRoute, len(s.routes))
	copy(out, s.routes)
	return out
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	clean := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	candidate := filepath.Join(s.cfg.WebDir, clean)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		http.ServeFile(w, r, candidate)
		return
	}
	indexPath := filepath.Join(s.cfg.WebDir, "index.html")
	if _, err := os.Stat(indexPath); err == nil {
		http.ServeFile(w, r, indexPath)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handlePublic(method, path string, h http.HandlerFunc) {
	s.routes = append(s.routes, RegisteredRoute{Method: method, Path: path})
	s.mux.HandleFunc(method+" "+path, h)
}

func (s *Server) authenticateRequest(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	p, err := s.auth.Authenticate(r)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidToken) {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"error":             "invalid_token",
				"error_description": "access token is invalid, expired, or revoked",
			})
			return nil, false
		}
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	if p.ActorType == "host" && !s.browserWriteAllowed(r) {
		writeErrCode(w, http.StatusForbidden, "origin_denied", "this request must come from the VisiCal app")
		return nil, false
	}
	return p, true
}

// browserWriteAllowed guards cookie-authenticated writes. In production the
// app shares its site with every other *.visioffice.app app, and SameSite=Lax
// sends the session cookie on their requests too; so a POST, PUT, PATCH or
// DELETE on a browser session must carry the app's own Origin, and
// Sec-Fetch-Site, when the browser sends it, must be same-origin. Bearer,
// API-key and client credentials are not cookies and are not checked.
func (s *Server) browserWriteAllowed(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if !s.cfg.Production {
		return true
	}
	if r.Header.Get("Origin") != s.cfg.AppURL {
		return false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "" || site == "same-origin"
}

func (s *Server) handleAuthed(method, path, requiredScope string, h func(w http.ResponseWriter, r *http.Request, p *auth.Principal)) {
	s.routes = append(s.routes, RegisteredRoute{Method: method, Path: path})
	s.mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticateRequest(w, r)
		if !ok {
			return
		}
		if p.ActorType == "oauth" {
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope"`)
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error":             "insufficient_scope",
				"error_description": "OAuth tokens cannot access this endpoint",
			})
			return
		}
		if !p.AllowsScope(requiredScope) {
			writeErr(w, http.StatusForbidden, "token scope "+p.Scope+" does not allow this action (requires "+requiredScope+")")
			return
		}
		h(w, r, p)
	})
}

func (s *Server) handleOAuthAuthed(method, path, legacyScope, oauthScope string, h func(w http.ResponseWriter, r *http.Request, p *auth.Principal)) {
	s.routes = append(s.routes, RegisteredRoute{Method: method, Path: path})
	s.mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticateRequest(w, r)
		if !ok {
			return
		}
		if p.ActorType == "oauth" {
			if !p.HasOAuthScope(oauthScope) {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_scope", scope="%s"`, oauthScope))
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error":             "insufficient_scope",
					"error_description": "token requires scope " + oauthScope,
				})
				return
			}
			h(w, r, p)
			return
		}
		if !p.AllowsScope(legacyScope) {
			writeErr(w, http.StatusForbidden, "token scope "+p.Scope+" does not allow this action (requires "+legacyScope+")")
			return
		}
		h(w, r, p)
	})
}

func (s *Server) registerAPIRoutes() {
	// Health & auth
	s.handlePublic("GET", "/api/v1/health", s.handleHealth)
	s.handlePublic("GET", "/api/v1/auth/status", s.handleAuthStatus)
	s.handlePublic("POST", "/api/v1/auth/setup", s.handleAuthSetup)
	s.handlePublic("POST", "/api/v1/auth/login", s.handleAuthLogin)
	s.handlePublic("POST", "/api/v1/auth/mfa", s.handleAuthMFA)
	s.handlePublic("POST", "/api/v1/auth/register", s.handleAuthRegister)
	s.handlePublic("POST", "/api/v1/auth/resend", s.handleAuthResend)
	s.handlePublic("POST", "/api/v1/auth/forgot", s.handleAuthForgot)
	s.handlePublic("POST", "/api/v1/auth/reset", s.handleAuthReset)
	s.handlePublic("POST", "/api/v1/auth/logout", s.handleAuthLogout)
	s.handleAuthed("POST", "/api/v1/auth/logout-all", store.ScopeAct, s.handleAuthLogoutAll)

	// Account
	s.handleOAuthAuthed("GET", "/api/v1/me", store.ScopeRead, "*", s.handleGetMe)
	s.handleAuthed("PATCH", "/api/v1/me", store.ScopeAct, s.handleUpdateMe)

	// Connected OAuth apps (host-only management in Settings)
	s.handleAuthed("GET", "/api/v1/oauth/grants", store.ScopeRead, s.handleListOAuthGrants)
	s.handleAuthed("DELETE", "/api/v1/oauth/grants/{id}", store.ScopeAct, s.handleRevokeOAuthGrant)

	// Schedules
	s.handleOAuthAuthed("GET", "/api/v1/schedules", store.ScopeRead, store.OAuthScopeSchedulingRead, s.handleListSchedules)
	s.handleOAuthAuthed("POST", "/api/v1/schedules", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleCreateSchedule)
	s.handleOAuthAuthed("GET", "/api/v1/schedules/{id}", store.ScopeRead, store.OAuthScopeSchedulingRead, s.handleGetSchedule)
	s.handleOAuthAuthed("PATCH", "/api/v1/schedules/{id}", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleUpdateSchedule)
	s.handleOAuthAuthed("DELETE", "/api/v1/schedules/{id}", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleDeleteSchedule)

	// Resources
	s.handleOAuthAuthed("GET", "/api/v1/resources", store.ScopeRead, store.OAuthScopeSchedulingRead, s.handleListResources)
	s.handleOAuthAuthed("POST", "/api/v1/resources", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleCreateResource)
	s.handleOAuthAuthed("GET", "/api/v1/resources/{id}", store.ScopeRead, store.OAuthScopeSchedulingRead, s.handleGetResource)
	s.handleOAuthAuthed("PATCH", "/api/v1/resources/{id}", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleUpdateResource)
	s.handleOAuthAuthed("DELETE", "/api/v1/resources/{id}", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleDeleteResource)

	// Event types
	s.handleOAuthAuthed("GET", "/api/v1/event-types", store.ScopeRead, store.OAuthScopeSchedulingRead, s.handleListEventTypes)
	s.handleOAuthAuthed("POST", "/api/v1/event-types", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleCreateEventType)
	s.handleOAuthAuthed("GET", "/api/v1/event-types/{id}", store.ScopeRead, store.OAuthScopeSchedulingRead, s.handleGetEventType)
	s.handleOAuthAuthed("PATCH", "/api/v1/event-types/{id}", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleUpdateEventType)
	s.handleOAuthAuthed("DELETE", "/api/v1/event-types/{id}", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleDeleteEventType)
	s.handleOAuthAuthed("GET", "/api/v1/event-types/{id}/single-use-links", store.ScopeRead, store.OAuthScopeSchedulingRead, s.handleListSingleUseLinks)
	s.handleOAuthAuthed("POST", "/api/v1/event-types/{id}/single-use-links", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleCreateSingleUseLink)
	s.handleOAuthAuthed("DELETE", "/api/v1/single-use-links/{id}", store.ScopeAct, store.OAuthScopeSchedulingWrite, s.handleDeleteSingleUseLink)

	// Public booking endpoints
	s.handlePublic("GET", "/api/v1/public/hosts/{owner_slug}", s.handleGetPublicHost)
	s.handlePublic("GET", "/api/v1/public/events/{owner_slug}/{event_slug}", s.handleGetPublicEventType)
	s.handlePublic("GET", "/api/v1/public/events/{owner_slug}/{event_slug}/slots", s.handleGetPublicSlots)
	s.handlePublic("POST", "/api/v1/public/events/{owner_slug}/{event_slug}/bookings", s.handleCreatePublicBooking)
	s.handlePublic("GET", "/api/v1/public/bookings/token/{token}", s.handleGetBookingByToken)
	s.handlePublic("POST", "/api/v1/public/bookings/cancel/{token}", s.handleCancelBookingByToken)
	s.handlePublic("POST", "/api/v1/public/bookings/reschedule/{token}", s.handleRescheduleBookingByToken)

	// Slots availability, formatter & Vimcal-style Slot Offers
	s.handleOAuthAuthed("GET", "/api/v1/slots/free", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleGetFreeSlots)
	s.handleOAuthAuthed("POST", "/api/v1/slots/format", store.ScopePropose, store.OAuthScopeCalendarRead, s.handleFormatSlotsText)
	s.handleOAuthAuthed("GET", "/api/v1/slot-offers", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleListSlotOffers)
	s.handleOAuthAuthed("POST", "/api/v1/slot-offers", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleCreateSlotOffer)
	s.handleOAuthAuthed("DELETE", "/api/v1/slot-offers/{id}", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleDeleteSlotOffer)
	s.handlePublic("GET", "/api/v1/public/slot-offers/{owner_slug}/{token}", s.handleGetPublicSlotOffer)
	s.handlePublic("POST", "/api/v1/public/slot-offers/{owner_slug}/{token}/book", s.handleBookPublicSlotOffer)

	// Bookings management
	s.handleOAuthAuthed("GET", "/api/v1/bookings", store.ScopeRead, store.OAuthScopeBookingsRead, s.handleListBookings)
	s.handleOAuthAuthed("POST", "/api/v1/bookings", store.ScopePropose, store.OAuthScopeBookingsPropose, s.handleCreateBooking)
	s.handleOAuthAuthed("GET", "/api/v1/bookings/{id}", store.ScopeRead, store.OAuthScopeBookingsRead, s.handleGetBooking)
	s.handleOAuthAuthed("POST", "/api/v1/bookings/{id}/approve", store.ScopeAct, store.OAuthScopeBookingsWrite, s.handleApproveBooking)
	s.handleOAuthAuthed("POST", "/api/v1/bookings/{id}/decline", store.ScopeAct, store.OAuthScopeBookingsWrite, s.handleDeclineBooking)
	s.handleOAuthAuthed("POST", "/api/v1/bookings/{id}/cancel", store.ScopeAct, store.OAuthScopeBookingsWrite, s.handleCancelBooking)
	s.handleOAuthAuthed("POST", "/api/v1/bookings/{id}/reschedule", store.ScopePropose, store.OAuthScopeBookingsPropose, s.handleRescheduleBooking)
	s.handleOAuthAuthed("POST", "/api/v1/bookings/{id}/no-show", store.ScopeAct, store.OAuthScopeBookingsWrite, s.handleMarkNoShow)

	// Tokens & embedding clients
	s.handleAuthed("GET", "/api/v1/tokens", store.ScopeRead, s.handleListTokens)
	s.handleAuthed("POST", "/api/v1/tokens", store.ScopeAct, s.handleCreateToken)
	s.handleAuthed("DELETE", "/api/v1/tokens/{id}", store.ScopeAct, s.handleRevokeToken)
	s.handleAuthed("GET", "/api/v1/clients", store.ScopeRead, s.handleListClients)
	s.handleAuthed("POST", "/api/v1/clients", store.ScopeAct, s.handleCreateClient)
	s.handleAuthed("DELETE", "/api/v1/clients/{id}", store.ScopeAct, s.handleRevokeClient)

	// Webhooks & custom domains
	s.handleOAuthAuthed("GET", "/api/v1/webhooks", store.ScopeRead, store.OAuthScopeAutomationsRead, s.handleListWebhooks)
	s.handleOAuthAuthed("POST", "/api/v1/webhooks", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleCreateWebhook)
	s.handleOAuthAuthed("DELETE", "/api/v1/webhooks/{id}", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleDeleteWebhook)
	s.handleOAuthAuthed("POST", "/api/v1/webhooks/{id}/test", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleTestWebhook)
	s.handleOAuthAuthed("GET", "/api/v1/webhooks/{id}/deliveries", store.ScopeRead, store.OAuthScopeAutomationsRead, s.handleListWebhookDeliveries)
	s.handleOAuthAuthed("POST", "/api/v1/webhooks/deliveries/{delivery_id}/replay", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleReplayWebhookDelivery)

	s.handleAuthed("GET", "/api/v1/custom-domains", store.ScopeRead, s.handleListCustomDomains)
	s.handleAuthed("POST", "/api/v1/custom-domains", store.ScopeAct, s.handleCreateCustomDomain)
	s.handleAuthed("DELETE", "/api/v1/custom-domains/{id}", store.ScopeAct, s.handleDeleteCustomDomain)

	// Unified calendars + native calendars, unified events & secret .ics subscription feed
	s.handleOAuthAuthed("GET", "/api/v1/calendars", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleListCalendars)
	s.handleOAuthAuthed("GET", "/api/v1/native-calendars", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleListNativeCalendars)
	s.handleOAuthAuthed("POST", "/api/v1/native-calendars", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleCreateNativeCalendar)
	s.handleOAuthAuthed("PATCH", "/api/v1/native-calendars/{id}", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleUpdateNativeCalendar)
	s.handleOAuthAuthed("DELETE", "/api/v1/native-calendars/{id}", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleDeleteNativeCalendar)
	s.handleOAuthAuthed("GET", "/api/v1/events", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleListEvents)
	s.handleOAuthAuthed("POST", "/api/v1/events", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleCreateEvent)
	s.handleOAuthAuthed("GET", "/api/v1/events/{id}", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleGetEvent)
	s.handleOAuthAuthed("PATCH", "/api/v1/events/{id}", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleUpdateEvent)
	s.handleOAuthAuthed("DELETE", "/api/v1/events/{id}", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleDeleteEvent)
	s.handleOAuthAuthed("POST", "/api/v1/events/{id}/rsvp", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleRSVPEvent)
	s.handleOAuthAuthed("POST", "/api/v1/invites", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleSaveICSInvite)
	s.handleOAuthAuthed("GET", "/api/v1/invites/lookup", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleLookupInvite)
	s.handleOAuthAuthed("POST", "/api/v1/invites/ingest", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleIngestICSInvite)
	s.handleOAuthAuthed("POST", "/api/v1/invites/rsvp", store.ScopeAct, store.OAuthScopeCalendarWrite, s.handleRSVPICSInvite)
	s.handlePublic("GET", "/api/v1/public/feeds/{token}", s.handleGetPublicCalendarFeed)

	// Calendar connections & push webhooks
	s.handleOAuthAuthed("GET", "/api/v1/connections", store.ScopeRead, store.OAuthScopeCalendarRead, s.handleListConnections)
	s.handleAuthed("POST", "/api/v1/connections/{provider}/start", store.ScopeAct, s.handleStartCalendarConnect)
	s.handlePublic("GET", "/api/v1/connections/{provider}/callback", s.handleFinishCalendarConnect)
	s.handleAuthed("DELETE", "/api/v1/connections/{id}", store.ScopeAct, s.handleDeleteConnection)
	s.handleAuthed("POST", "/api/v1/connections/{id}/sync", store.ScopeAct, s.handleSyncConnection)
	s.handleAuthed("PATCH", "/api/v1/calendars/{id}", store.ScopeAct, s.handleUpdateCalendar)
	s.handlePublic("POST", "/api/v1/calendar-webhooks/google", s.handleGoogleWebhook)
	s.handlePublic("POST", "/api/v1/calendar-webhooks/microsoft", s.handleMicrosoftWebhook)

	// Routing forms, workflow automations & Twilio SMS settings
	s.handleOAuthAuthed("GET", "/api/v1/routing-forms", store.ScopeRead, store.OAuthScopeAutomationsRead, s.handleListRoutingForms)
	s.handleOAuthAuthed("POST", "/api/v1/routing-forms", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleCreateRoutingForm)
	s.handleOAuthAuthed("GET", "/api/v1/routing-forms/{id}", store.ScopeRead, store.OAuthScopeAutomationsRead, s.handleGetRoutingForm)
	s.handleOAuthAuthed("PATCH", "/api/v1/routing-forms/{id}", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleUpdateRoutingForm)
	s.handleOAuthAuthed("DELETE", "/api/v1/routing-forms/{id}", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleDeleteRoutingForm)
	s.handleOAuthAuthed("GET", "/api/v1/routing-forms/{id}/submissions", store.ScopeRead, store.OAuthScopeAutomationsRead, s.handleListRoutingSubmissions)
	s.handlePublic("GET", "/api/v1/public/routing/{owner_slug}/{form_slug}", s.handleGetPublicRoutingForm)
	s.handlePublic("POST", "/api/v1/public/routing/{owner_slug}/{form_slug}/submit", s.handleSubmitPublicRoutingForm)

	s.handleOAuthAuthed("GET", "/api/v1/workflows", store.ScopeRead, store.OAuthScopeAutomationsRead, s.handleListWorkflows)
	s.handleOAuthAuthed("POST", "/api/v1/workflows", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleCreateWorkflow)
	s.handleOAuthAuthed("PATCH", "/api/v1/workflows/{id}", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleUpdateWorkflow)
	s.handleOAuthAuthed("DELETE", "/api/v1/workflows/{id}", store.ScopeAct, store.OAuthScopeAutomationsWrite, s.handleDeleteWorkflow)
	s.handleOAuthAuthed("GET", "/api/v1/workflow-runs", store.ScopeRead, store.OAuthScopeAutomationsRead, s.handleListWorkflowRuns)

	s.handleAuthed("GET", "/api/v1/sms-settings", store.ScopeRead, s.handleGetSMSSettings)
	s.handleAuthed("PUT", "/api/v1/sms-settings", store.ScopeAct, s.handleUpdateSMSSettings)
	s.handleAuthed("POST", "/api/v1/sms-settings/test", store.ScopeAct, s.handleTestSMS)

	// Audit & export
	s.handleAuthed("GET", "/api/v1/audit", store.ScopeRead, s.handleListAudit)
	s.handleAuthed("POST", "/api/v1/audit/{id}/undo", store.ScopeAct, s.handleUndoAudit)
	s.handleAuthed("GET", "/api/v1/export", store.ScopeRead, s.handleExportData)
}

// --- JSON helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeErrCode(w, status, inferErrorCode(status, msg), msg)
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(dst)
}

// resolveOwner determines whether a request targets the authenticated host account or an owned resource.
func (s *Server) resolveOwner(ctx context.Context, p *auth.Principal, resourceID string) (string, string, error) {
	if resourceID == "" {
		return store.OwnerAccount, p.Account.ID, nil
	}
	res, err := s.store.GetResourceByID(ctx, resourceID)
	if err != nil {
		return "", "", err
	}
	if res.OwnerType == store.OwnerAccount && res.OwnerID == p.Account.ID {
		return store.OwnerResource, res.ID, nil
	}
	if res.OwnerType == store.OwnerClient && p.ClientID != "" && res.OwnerID == p.ClientID {
		return store.OwnerResource, res.ID, nil
	}
	return "", "", store.ErrNotFound
}

// --- Handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"public_url": s.cfg.PublicURL,
		"auth_mode":  s.auth.Mode(),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	webauth.NoStore(w)
	count, _ := s.store.CountAccounts(r.Context())
	resp := map[string]any{
		"mode":        s.auth.Mode(),
		"needs_setup": s.auth.Mode() == "local" && count == 0,
		"signed_in":   false,
	}
	if key := s.auth.TurnstileSiteKey(); key != "" {
		resp["turnstile_site_key"] = key
	}
	if p, err := s.auth.Authenticate(r); err == nil {
		resp["signed_in"] = true
		resp["account"] = p.Account
	} else if s.auth.Mode() == "trusted" && !s.auth.HasSSOChecked(r) {
		resp["sso_check_url"] = "/auth/sso"
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if s.auth.Mode() != "local" {
		writeErr(w, http.StatusBadRequest, "setup is only available in local sign-in mode")
		return
	}
	count, err := s.store.CountAccounts(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if count > 0 {
		writeErr(w, http.StatusConflict, "owner account already configured")
		return
	}
	var in struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Slug     string `json:"slug"`
		Password string `json:"password"`
		Timezone string `json:"timezone"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if _, err := mail.ParseAddress(in.Email); err != nil {
		writeErr(w, http.StatusBadRequest, "valid email required")
		return
	}
	if len(in.Password) < 8 {
		writeErr(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	if !ValidateSlug(in.Slug) {
		writeErr(w, http.StatusBadRequest, "invalid or reserved slug")
		return
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	acc := &store.Account{
		Issuer:       "local",
		Subject:      "owner",
		Slug:         in.Slug,
		Email:        strings.TrimSpace(in.Email),
		Name:         strings.TrimSpace(in.Name),
		Timezone:     in.Timezone,
		PasswordHash: hash,
		IsOwner:      true,
	}
	if acc.Name == "" {
		acc.Name = in.Slug
	}
	if err := s.store.CreateAccount(r.Context(), acc); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}

	// Provision a sensible Mon-Fri 9:00-17:00 default schedule + 30-min event type.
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
	if err := s.store.CreateSchedule(r.Context(), defaultSch, actor); err == nil {
		_ = s.store.CreateEventType(r.Context(), &store.EventType{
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

	_ = s.auth.IssueLocalSession(r.Context(), w, acc.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"account": acc})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email          string `json:"email"`
		Password       string `json:"password"`
		TurnstileToken string `json:"turnstile_token"`
		Timezone       string `json:"timezone"`
		Next           string `json:"next"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if s.auth.Mode() == "trusted" {
		s.handleTrustedLogin(w, r, in.Email, in.Password, in.TurnstileToken, in.Timezone, in.Next)
		return
	}
	if s.auth.Mode() != "local" {
		writeErr(w, http.StatusBadRequest, "use OIDC sign-in at /auth/login")
		return
	}
	acc, err := s.store.GetAccountByEmail(r.Context(), strings.TrimSpace(in.Email))
	if err != nil || acc.PasswordHash == "" || !auth.CheckPassword(acc.PasswordHash, in.Password) {
		writeErr(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	if err := s.auth.IssueLocalSession(r.Context(), w, acc.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": acc})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if !s.browserWriteAllowed(r) {
		writeErrCode(w, http.StatusForbidden, "origin_denied", "this request must come from the VisiCal app")
		return
	}
	s.auth.ClearLocalSession(r.Context(), w, r)
	resp := map[string]any{"ok": true}
	if signoutURL := s.suiteSignoutURL(); signoutURL != "" {
		s.auth.SetSSOCheckedCookie(w)
		resp["signout_url"] = signoutURL
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthLogoutAll(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	n, err := s.auth.ClearAllSessions(r.Context(), w, r, p.Account)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := map[string]any{"ok": true, "revoked_sessions": n}
	if signoutURL := s.suiteSignoutURL(); signoutURL != "" {
		s.auth.SetSSOCheckedCookie(w)
		resp["signout_url"] = signoutURL
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	writeJSON(w, http.StatusOK, p.Account)
}

func isValidHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Slug           *string              `json:"slug"`
		Name           *string              `json:"name"`
		Timezone       *string              `json:"timezone"`
		WelcomeMessage *string              `json:"welcome_message"`
		BrandColor     *string              `json:"brand_color"`
		BookingTheme   *string              `json:"booking_theme"`
		HideBranding   *bool                `json:"hide_branding"`
		LogoURL        *string              `json:"logo_url"`
		TimeFormat     *string              `json:"time_format"`
		CalendarPrefs  *store.CalendarPrefs `json:"calendar_prefs"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	oldTimezone := p.Account.Timezone
	acc := *p.Account
	if in.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*in.Slug))
		if !ValidateSlug(slug) {
			writeErr(w, http.StatusBadRequest, "invalid or reserved slug")
			return
		}
		acc.Slug = slug
	}
	if in.Name != nil {
		acc.Name = strings.TrimSpace(*in.Name)
	}
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid timezone")
			return
		}
		acc.Timezone = *in.Timezone
	}
	if in.WelcomeMessage != nil {
		msg := strings.TrimSpace(*in.WelcomeMessage)
		if len(msg) > 400 {
			writeErr(w, http.StatusBadRequest, "welcome_message must be 400 characters or fewer")
			return
		}
		acc.WelcomeMessage = msg
	}
	if in.BrandColor != nil {
		col := strings.TrimSpace(*in.BrandColor)
		if !isValidHexColor(col) {
			writeErr(w, http.StatusBadRequest, "brand_color must be a #RRGGBB hex color")
			return
		}
		acc.BrandColor = strings.ToLower(col)
	}
	if in.BookingTheme != nil {
		th := strings.ToLower(strings.TrimSpace(*in.BookingTheme))
		if th != "auto" && th != "light" && th != "dark" {
			writeErr(w, http.StatusBadRequest, "booking_theme must be auto, light, or dark")
			return
		}
		acc.BookingTheme = th
	}
	if in.HideBranding != nil {
		acc.HideBranding = *in.HideBranding
	}
	if in.LogoURL != nil {
		u := strings.TrimSpace(*in.LogoURL)
		if u != "" && !strings.HasPrefix(u, "https://") {
			writeErr(w, http.StatusBadRequest, "logo_url must start with https://")
			return
		}
		if len(u) > 500 {
			writeErr(w, http.StatusBadRequest, "logo_url too long")
			return
		}
		acc.LogoURL = u
	}
	if in.TimeFormat != nil {
		tf := strings.ToLower(strings.TrimSpace(*in.TimeFormat))
		if tf != "12h" && tf != "24h" {
			writeErr(w, http.StatusBadRequest, "time_format must be 12h or 24h")
			return
		}
		acc.TimeFormat = tf
	}
	if in.CalendarPrefs != nil {
		cp := store.NormalizeCalendarPrefs(*in.CalendarPrefs)
		cleanDomains := make([]string, 0, len(cp.InternalDomains))
		seenDom := map[string]bool{}
		for _, raw := range cp.InternalDomains {
			entry := strings.ToLower(strings.TrimSpace(raw))
			entry = strings.TrimPrefix(entry, "@")
			if entry == "" || len(entry) > 160 || strings.ContainsAny(entry, " \t\r\n/") {
				continue
			}
			if !seenDom[entry] {
				seenDom[entry] = true
				cleanDomains = append(cleanDomains, entry)
			}
			if len(cleanDomains) >= 50 {
				break
			}
		}
		cp.InternalDomains = cleanDomains
		acc.CalendarPrefs = cp
	}
	if err := s.store.UpdateAccount(r.Context(), &acc, p.Actor()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "slug already taken")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// When the host updates their default timezone, also keep schedules and native calendars
	// that still followed the previous timezone (or untouched UTC default) in sync.
	if in.Timezone != nil && acc.Timezone != "" {
		if schedules, err := s.store.ListSchedules(r.Context(), store.OwnerAccount, acc.ID); err == nil {
			for i := range schedules {
				sch := schedules[i]
				if sch.Timezone != acc.Timezone && (sch.Timezone == oldTimezone || (sch.IsDefault && sch.Timezone == "UTC")) {
					sch.Timezone = acc.Timezone
					_ = s.store.UpdateSchedule(r.Context(), &sch, p.Actor())
				}
			}
		}
		if cals, err := s.store.ListNativeCalendars(r.Context(), acc.ID); err == nil {
			for i := range cals {
				cal := cals[i]
				if cal.Timezone != acc.Timezone && (cal.Timezone == oldTimezone || (cal.IsDefault && cal.Timezone == "UTC")) {
					cal.Timezone = acc.Timezone
					_ = s.store.UpdateNativeCalendar(r.Context(), &cal, p.Actor())
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, acc)
}

// --- Schedules ---

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ownerType, ownerID, err := s.resolveOwner(r.Context(), p, r.URL.Query().Get("resource_id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	list, err := s.store.ListSchedules(r.Context(), ownerType, ownerID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": list})
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		ResourceID string              `json:"resource_id"`
		Name       string              `json:"name"`
		Timezone   string              `json:"timezone"`
		IsDefault  bool                `json:"is_default"`
		Weekly     []core.WeeklyWindow `json:"weekly"`
		Overrides  []core.DateOverride `json:"overrides"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ownerType, ownerID, err := s.resolveOwner(r.Context(), p, in.ResourceID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	if in.Timezone == "" {
		in.Timezone = p.Account.Timezone
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}
	sch := &store.Schedule{
		OwnerType: ownerType,
		OwnerID:   ownerID,
		Name:      strings.TrimSpace(in.Name),
		Timezone:  in.Timezone,
		IsDefault: in.IsDefault,
		Weekly:    in.Weekly,
		Overrides: in.Overrides,
	}
	if sch.Name == "" {
		sch.Name = "Schedule"
	}
	if err := s.store.CreateSchedule(r.Context(), sch, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sch)
}

func (s *Server) checkScheduleOwnership(ctx context.Context, p *auth.Principal, sch *store.Schedule) bool {
	if sch.OwnerType == store.OwnerAccount {
		return sch.OwnerID == p.Account.ID
	}
	if sch.OwnerType == store.OwnerResource {
		_, _, err := s.resolveOwner(ctx, p, sch.OwnerID)
		return err == nil
	}
	return false
}

func (s *Server) handleGetSchedule(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	sch, err := s.store.GetScheduleByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkScheduleOwnership(r.Context(), p, sch) {
		writeErr(w, http.StatusNotFound, "schedule not found")
		return
	}
	writeJSON(w, http.StatusOK, sch)
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	sch, err := s.store.GetScheduleByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkScheduleOwnership(r.Context(), p, sch) {
		writeErr(w, http.StatusNotFound, "schedule not found")
		return
	}
	var in struct {
		Name      *string              `json:"name"`
		Timezone  *string              `json:"timezone"`
		IsDefault *bool                `json:"is_default"`
		Weekly    *[]core.WeeklyWindow `json:"weekly"`
		Overrides *[]core.DateOverride `json:"overrides"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Name != nil {
		sch.Name = strings.TrimSpace(*in.Name)
	}
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid timezone")
			return
		}
		sch.Timezone = *in.Timezone
	}
	if in.IsDefault != nil {
		sch.IsDefault = *in.IsDefault
	}
	if in.Weekly != nil {
		sch.Weekly = *in.Weekly
	}
	if in.Overrides != nil {
		sch.Overrides = *in.Overrides
	}
	if err := s.store.UpdateSchedule(r.Context(), sch, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sch)
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	sch, err := s.store.GetScheduleByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkScheduleOwnership(r.Context(), p, sch) {
		writeErr(w, http.StatusNotFound, "schedule not found")
		return
	}
	if err := s.store.DeleteSchedule(r.Context(), sch.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Resources ---

func (s *Server) handleListResources(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ownerType, ownerID := store.OwnerAccount, p.Account.ID
	if p.ClientID != "" {
		ownerType, ownerID = store.OwnerClient, p.ClientID
	}
	list, err := s.store.ListResources(r.Context(), ownerType, ownerID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resources": list})
}

func (s *Server) handleCreateResource(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Slug     string         `json:"slug"`
		Name     string         `json:"name"`
		Timezone string         `json:"timezone"`
		Metadata map[string]any `json:"metadata"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	if !ValidateSlug(in.Slug) {
		writeErr(w, http.StatusBadRequest, "invalid or reserved slug")
		return
	}
	if in.Timezone == "" {
		in.Timezone = p.Account.Timezone
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}
	ownerType, ownerID := store.OwnerAccount, p.Account.ID
	if p.ClientID != "" {
		ownerType, ownerID = store.OwnerClient, p.ClientID
	}
	res := &store.Resource{
		OwnerType: ownerType,
		OwnerID:   ownerID,
		Slug:      in.Slug,
		Name:      strings.TrimSpace(in.Name),
		Timezone:  in.Timezone,
		Metadata:  in.Metadata,
	}
	if res.Name == "" {
		res.Name = res.Slug
	}
	if err := s.store.CreateResource(r.Context(), res, p.Actor()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "slug already taken")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleGetResource(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if _, _, err := s.resolveOwner(r.Context(), p, r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	res, err := s.store.GetResourceByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateResource(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if _, _, err := s.resolveOwner(r.Context(), p, r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	res, err := s.store.GetResourceByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	var in struct {
		Slug     *string        `json:"slug"`
		Name     *string        `json:"name"`
		Timezone *string        `json:"timezone"`
		Metadata map[string]any `json:"metadata"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*in.Slug))
		if !ValidateSlug(slug) {
			writeErr(w, http.StatusBadRequest, "invalid or reserved slug")
			return
		}
		res.Slug = slug
	}
	if in.Name != nil {
		res.Name = strings.TrimSpace(*in.Name)
	}
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid timezone")
			return
		}
		res.Timezone = *in.Timezone
	}
	if in.Metadata != nil {
		res.Metadata = in.Metadata
	}
	if err := s.store.UpdateResource(r.Context(), res, p.Actor()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "slug already taken")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteResource(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if _, _, err := s.resolveOwner(r.Context(), p, r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	if err := s.store.DeleteResource(r.Context(), r.PathValue("id"), p.Actor()); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Event Types ---

func (s *Server) handleListEventTypes(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ownerType, ownerID, err := s.resolveOwner(r.Context(), p, r.URL.Query().Get("resource_id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	list, err := s.store.ListEventTypes(r.Context(), ownerType, ownerID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	filtered := make([]store.EventType, 0, len(list))
	for _, et := range list {
		if p.AllowsEventType(et.ID) {
			filtered = append(filtered, et)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"event_types": filtered})
}

func validateRedirectURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("redirect_url must be a valid https:// URL")
	}
	return s, nil
}

func sanitizeReminderOffsets(offsets []int32) []int32 {
	if offsets == nil {
		return nil
	}
	seen := make(map[int32]bool, len(offsets))
	out := make([]int32, 0, len(offsets))
	for _, m := range offsets {
		if m <= 0 || m > 10080 || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

func (s *Server) handleCreateEventType(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		ResourceID         string           `json:"resource_id"`
		ScheduleID         string           `json:"schedule_id"`
		Slug               string           `json:"slug"`
		Name               string           `json:"name"`
		Description        string           `json:"description"`
		DurationMin        int32            `json:"duration_min"`
		StepMin            int32            `json:"step_min"`
		BufferBeforeMin    int32            `json:"buffer_before_min"`
		BufferAfterMin     int32            `json:"buffer_after_min"`
		MinNoticeMin       int32            `json:"min_notice_min"`
		MaxAdvanceDays     int32            `json:"max_advance_days"`
		MaxBookingsPerDay  int32            `json:"max_bookings_per_day"`
		LocationType       string           `json:"location_type"`
		LocationValue      string           `json:"location_value"`
		Questions          []store.Question `json:"questions"`
		RequiresApproval   bool             `json:"requires_approval"`
		HoldExpiryMin      int32            `json:"hold_expiry_min"`
		ReminderOffsetsMin []int32          `json:"reminder_offsets_min"`
		FollowupOffsetMin  int32            `json:"followup_offset_min"`
		RedirectURL        string           `json:"redirect_url"`
		Active             *bool            `json:"active"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ownerType, ownerID, err := s.resolveOwner(r.Context(), p, in.ResourceID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	if in.DurationMin <= 0 {
		writeErr(w, http.StatusBadRequest, "duration_min must be positive")
		return
	}
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	if !slugPattern.MatchString(in.Slug) {
		writeErr(w, http.StatusBadRequest, "invalid event slug")
		return
	}
	redirectURL, err := validateRedirectURL(in.RedirectURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.FollowupOffsetMin < 0 || in.FollowupOffsetMin > 10080 {
		writeErr(w, http.StatusBadRequest, "followup_offset_min must be between 0 and 10080")
		return
	}
	if in.ScheduleID == "" {
		schedules, _ := s.store.ListSchedules(r.Context(), ownerType, ownerID)
		if len(schedules) == 0 {
			writeErr(w, http.StatusBadRequest, "schedule_id required (no default schedule found)")
			return
		}
		in.ScheduleID = schedules[0].ID
	}
	active := true
	if in.Active != nil {
		active = *in.Active
	}
	et := &store.EventType{
		OwnerType:          ownerType,
		OwnerID:            ownerID,
		ScheduleID:         in.ScheduleID,
		Slug:               in.Slug,
		Name:               strings.TrimSpace(in.Name),
		Description:        in.Description,
		DurationMin:        in.DurationMin,
		StepMin:            in.StepMin,
		BufferBeforeMin:    in.BufferBeforeMin,
		BufferAfterMin:     in.BufferAfterMin,
		MinNoticeMin:       in.MinNoticeMin,
		MaxAdvanceDays:     in.MaxAdvanceDays,
		MaxBookingsPerDay:  in.MaxBookingsPerDay,
		LocationType:       in.LocationType,
		LocationValue:      in.LocationValue,
		Questions:          in.Questions,
		RequiresApproval:   in.RequiresApproval,
		HoldExpiryMin:      in.HoldExpiryMin,
		ReminderOffsetsMin: sanitizeReminderOffsets(in.ReminderOffsetsMin),
		FollowupOffsetMin:  in.FollowupOffsetMin,
		RedirectURL:        redirectURL,
		Active:             active,
	}
	if et.Name == "" {
		et.Name = et.Slug
	}
	if err := s.store.CreateEventType(r.Context(), et, p.Actor()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "event slug already exists for owner")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, et)
}

func (s *Server) checkEventTypeOwnership(ctx context.Context, p *auth.Principal, et *store.EventType) bool {
	if !p.AllowsEventType(et.ID) {
		return false
	}
	if et.OwnerType == store.OwnerAccount {
		return et.OwnerID == p.Account.ID
	}
	if et.OwnerType == store.OwnerResource {
		_, _, err := s.resolveOwner(ctx, p, et.OwnerID)
		return err == nil
	}
	return false
}

func (s *Server) handleGetEventType(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	et, err := s.store.GetEventTypeByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	writeJSON(w, http.StatusOK, et)
}

func (s *Server) handleUpdateEventType(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	et, err := s.store.GetEventTypeByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	var in struct {
		ScheduleID         *string           `json:"schedule_id"`
		Slug               *string           `json:"slug"`
		Name               *string           `json:"name"`
		Description        *string           `json:"description"`
		DurationMin        *int32            `json:"duration_min"`
		StepMin            *int32            `json:"step_min"`
		BufferBeforeMin    *int32            `json:"buffer_before_min"`
		BufferAfterMin     *int32            `json:"buffer_after_min"`
		MinNoticeMin       *int32            `json:"min_notice_min"`
		MaxAdvanceDays     *int32            `json:"max_advance_days"`
		MaxBookingsPerDay  *int32            `json:"max_bookings_per_day"`
		LocationType       *string           `json:"location_type"`
		LocationValue      *string           `json:"location_value"`
		Questions          *[]store.Question `json:"questions"`
		RequiresApproval   *bool             `json:"requires_approval"`
		HoldExpiryMin      *int32            `json:"hold_expiry_min"`
		ReminderOffsetsMin *[]int32          `json:"reminder_offsets_min"`
		FollowupOffsetMin  *int32            `json:"followup_offset_min"`
		RedirectURL        *string           `json:"redirect_url"`
		Active             *bool             `json:"active"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.ScheduleID != nil {
		et.ScheduleID = *in.ScheduleID
	}
	if in.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*in.Slug))
		if !slugPattern.MatchString(slug) {
			writeErr(w, http.StatusBadRequest, "invalid event slug")
			return
		}
		et.Slug = slug
	}
	if in.Name != nil {
		et.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		et.Description = *in.Description
	}
	if in.DurationMin != nil {
		et.DurationMin = *in.DurationMin
	}
	if in.StepMin != nil {
		et.StepMin = *in.StepMin
	}
	if in.BufferBeforeMin != nil {
		et.BufferBeforeMin = *in.BufferBeforeMin
	}
	if in.BufferAfterMin != nil {
		et.BufferAfterMin = *in.BufferAfterMin
	}
	if in.MinNoticeMin != nil {
		et.MinNoticeMin = *in.MinNoticeMin
	}
	if in.MaxAdvanceDays != nil {
		et.MaxAdvanceDays = *in.MaxAdvanceDays
	}
	if in.MaxBookingsPerDay != nil {
		et.MaxBookingsPerDay = *in.MaxBookingsPerDay
	}
	if in.LocationType != nil {
		et.LocationType = *in.LocationType
	}
	if in.LocationValue != nil {
		et.LocationValue = *in.LocationValue
	}
	if in.Questions != nil {
		et.Questions = *in.Questions
	}
	if in.RequiresApproval != nil {
		et.RequiresApproval = *in.RequiresApproval
	}
	if in.HoldExpiryMin != nil {
		et.HoldExpiryMin = *in.HoldExpiryMin
	}
	if in.ReminderOffsetsMin != nil {
		et.ReminderOffsetsMin = sanitizeReminderOffsets(*in.ReminderOffsetsMin)
	}
	if in.FollowupOffsetMin != nil {
		if *in.FollowupOffsetMin < 0 || *in.FollowupOffsetMin > 10080 {
			writeErr(w, http.StatusBadRequest, "followup_offset_min must be between 0 and 10080")
			return
		}
		et.FollowupOffsetMin = *in.FollowupOffsetMin
	}
	if in.RedirectURL != nil {
		cleanURL, err := validateRedirectURL(*in.RedirectURL)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		et.RedirectURL = cleanURL
	}
	if in.Active != nil {
		et.Active = *in.Active
	}
	if err := s.store.UpdateEventType(r.Context(), et, p.Actor()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "event slug already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, et)
}

func (s *Server) handleDeleteEventType(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	et, err := s.store.GetEventTypeByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	if err := s.store.DeleteEventType(r.Context(), et.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) ownerSlugForEventType(ctx context.Context, et *store.EventType) string {
	if et.OwnerType == store.OwnerAccount {
		if acc, err := s.store.GetAccountByID(ctx, et.OwnerID); err == nil {
			return acc.Slug
		}
	}
	if et.OwnerType == store.OwnerResource {
		if res, err := s.store.GetResourceByID(ctx, et.OwnerID); err == nil {
			return res.Slug
		}
	}
	return ""
}

func (s *Server) handleListSingleUseLinks(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	et, err := s.store.GetEventTypeByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	links, err := s.store.ListSingleUseLinks(r.Context(), et.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ownerSlug := s.ownerSlugForEventType(r.Context(), et)
	items := make([]map[string]any, 0, len(links))
	for _, l := range links {
		items = append(items, map[string]any{
			"id":              l.ID,
			"event_type_id":   l.EventTypeID,
			"token":           l.Token,
			"url":             fmt.Sprintf("%s/%s/%s?token=%s", s.cfg.PublicURL, ownerSlug, et.Slug, l.Token),
			"expires_at":      l.ExpiresAt,
			"used_booking_id": l.UsedBookingID,
			"used_at":         l.UsedAt,
			"created_at":      l.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"single_use_links": items})
}

func (s *Server) handleCreateSingleUseLink(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	et, err := s.store.GetEventTypeByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	var in struct {
		ExpiresInHours int64 `json:"expires_in_hours"`
	}
	// Body is optional for creating a single-use link.
	_ = decodeJSON(r, &in)
	var expiresAt int64
	if in.ExpiresInHours > 0 {
		expiresAt = s.nowFunc().Add(time.Duration(in.ExpiresInHours) * time.Hour).Unix()
	}
	link := &store.SingleUseLink{
		EventTypeID: et.ID,
		OwnerType:   et.OwnerType,
		OwnerID:     et.OwnerID,
		ExpiresAt:   expiresAt,
	}
	if err := s.store.CreateSingleUseLink(r.Context(), link, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ownerSlug := s.ownerSlugForEventType(r.Context(), et)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":            link.ID,
		"event_type_id": link.EventTypeID,
		"token":         link.Token,
		"url":           fmt.Sprintf("%s/%s/%s?token=%s", s.cfg.PublicURL, ownerSlug, et.Slug, link.Token),
		"expires_at":    link.ExpiresAt,
		"created_at":    link.CreatedAt,
	})
}

func (s *Server) handleDeleteSingleUseLink(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	link, err := s.store.GetSingleUseLinkByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "single-use link not found")
		return
	}
	et, err := s.store.GetEventTypeByID(r.Context(), link.EventTypeID)
	if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
		writeErr(w, http.StatusNotFound, "single-use link not found")
		return
	}
	if err := s.store.DeleteSingleUseLink(r.Context(), link.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Public Booking & Availability ---

func (s *Server) lookupPublicEventType(ctx context.Context, ownerSlug, eventSlug string) (ownerType, ownerID, ownerName, ownerTZ string, et *store.EventType, err error) {
	ownerSlug = strings.ToLower(strings.TrimSpace(ownerSlug))
	eventSlug = strings.ToLower(strings.TrimSpace(eventSlug))

	if acc, aErr := s.store.GetAccountBySlug(ctx, ownerSlug); aErr == nil {
		et, err = s.store.GetEventTypeByOwnerSlug(ctx, store.OwnerAccount, acc.ID, eventSlug)
		return store.OwnerAccount, acc.ID, acc.Name, acc.Timezone, et, err
	}
	if res, rErr := s.store.GetResourceBySlug(ctx, ownerSlug); rErr == nil {
		et, err = s.store.GetEventTypeByOwnerSlug(ctx, store.OwnerResource, res.ID, eventSlug)
		return store.OwnerResource, res.ID, res.Name, res.Timezone, et, err
	}
	return "", "", "", "", nil, store.ErrNotFound
}

func (s *Server) buildAvailabilityRequest(ctx context.Context, et *store.EventType, sch *store.Schedule, rangeStart, rangeEnd, now time.Time, existing []store.Booking, externalBusy []core.Interval) core.Request {
	busy := make([]core.Interval, 0, len(existing)+len(externalBusy))
	existingIntervals := make([]core.Interval, 0, len(existing))
	for _, b := range existing {
		iv := core.Interval{StartUTC: b.StartUTC, EndUTC: b.EndUTC}
		busy = append(busy, iv)
		existingIntervals = append(existingIntervals, iv)
	}
	busy = append(busy, externalBusy...)
	return core.Request{
		RangeStart:        rangeStart,
		RangeEnd:          rangeEnd,
		Now:               now,
		HostTimezone:      sch.Timezone,
		DurationMin:       et.DurationMin,
		StepMin:           et.StepMin,
		BufferBeforeMin:   et.BufferBeforeMin,
		BufferAfterMin:    et.BufferAfterMin,
		MinNoticeMin:      et.MinNoticeMin,
		MaxAdvanceDays:    et.MaxAdvanceDays,
		MaxBookingsPerDay: et.MaxBookingsPerDay,
		Weekly:            sch.Weekly,
		Overrides:         sch.Overrides,
		Busy:              busy,
		ExistingBookings:  existingIntervals,
	}
}

func (s *Server) publicBrandingForOwner(ctx context.Context, ownerType, ownerID string) map[string]any {
	branding := map[string]any{
		"welcome_message": "",
		"brand_color":     "#14b8a6",
		"booking_theme":   "auto",
		"hide_branding":   false,
		"logo_url":        "",
		"time_format":     "12h",
	}
	if ownerType == store.OwnerAccount {
		if acc, err := s.store.GetAccountByID(ctx, ownerID); err == nil {
			branding["welcome_message"] = acc.WelcomeMessage
			if acc.BrandColor != "" {
				branding["brand_color"] = acc.BrandColor
			}
			if acc.BookingTheme != "" {
				branding["booking_theme"] = acc.BookingTheme
			}
			branding["hide_branding"] = acc.HideBranding
			branding["logo_url"] = acc.LogoURL
			if acc.TimeFormat != "" {
				branding["time_format"] = acc.TimeFormat
			}
		}
	}
	return branding
}

func (s *Server) handleGetPublicHost(w http.ResponseWriter, r *http.Request) {
	ownerSlug := strings.ToLower(strings.TrimSpace(r.PathValue("owner_slug")))
	if ownerSlug == "" {
		writeErr(w, http.StatusNotFound, "host not found")
		return
	}

	var ownerType, ownerID, ownerName, ownerTZ, resolvedSlug string
	if acc, err := s.store.GetAccountBySlug(r.Context(), ownerSlug); err == nil {
		ownerType = store.OwnerAccount
		ownerID = acc.ID
		ownerName = acc.Name
		ownerTZ = acc.Timezone
		resolvedSlug = acc.Slug
	} else if res, err := s.store.GetResourceBySlug(r.Context(), ownerSlug); err == nil {
		ownerType = store.OwnerResource
		ownerID = res.ID
		ownerName = res.Name
		ownerTZ = res.Timezone
		resolvedSlug = res.Slug
	} else {
		writeErr(w, http.StatusNotFound, "host not found")
		return
	}

	allEventTypes, err := s.store.ListEventTypes(r.Context(), ownerType, ownerID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	active := make([]store.EventType, 0, len(allEventTypes))
	for _, et := range allEventTypes {
		if et.Active {
			active = append(active, et)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"owner_type":     ownerType,
		"owner_slug":     resolvedSlug,
		"owner_name":     ownerName,
		"owner_timezone": ownerTZ,
		"branding":       s.publicBrandingForOwner(r.Context(), ownerType, ownerID),
		"event_types":    active,
	})
}

func (s *Server) handleGetPublicEventType(w http.ResponseWriter, r *http.Request) {
	ownerType, ownerID, ownerName, ownerTZ, et, err := s.lookupPublicEventType(r.Context(), r.PathValue("owner_slug"), r.PathValue("event_slug"))
	if err != nil || !et.Active {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	singleUseValid := false
	if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
		link, lErr := s.store.GetSingleUseLinkByToken(r.Context(), tok)
		now := s.nowFunc().Unix()
		if lErr != nil || link.EventTypeID != et.ID || link.UsedAt != 0 || (link.ExpiresAt > 0 && link.ExpiresAt <= now) {
			writeErr(w, http.StatusGone, "this single-use booking link has already been used or expired")
			return
		}
		singleUseValid = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"owner_name":       ownerName,
		"owner_timezone":   ownerTZ,
		"branding":         s.publicBrandingForOwner(r.Context(), ownerType, ownerID),
		"event_type":       et,
		"single_use_valid": singleUseValid,
	})
}

func parseTimeParam(raw string, fallback time.Time) (time.Time, error) {
	if raw == "" {
		return fallback, nil
	}
	if sec, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(sec, 0).UTC(), nil
	}
	return time.Parse(time.RFC3339, raw)
}

func (s *Server) handleGetPublicSlots(w http.ResponseWriter, r *http.Request) {
	ownerType, ownerID, _, _, et, err := s.lookupPublicEventType(r.Context(), r.PathValue("owner_slug"), r.PathValue("event_slug"))
	if err != nil || !et.Active {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	sch, err := s.store.GetScheduleByID(r.Context(), et.ScheduleID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "schedule missing")
		return
	}
	now := s.nowFunc()
	rangeStart, err := parseTimeParam(r.URL.Query().Get("start"), now)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid start parameter (RFC3339 or unix seconds)")
		return
	}
	rangeEnd, err := parseTimeParam(r.URL.Query().Get("end"), rangeStart.Add(14*24*time.Hour))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid end parameter (RFC3339 or unix seconds)")
		return
	}
	if !rangeEnd.After(rangeStart) || rangeEnd.Sub(rangeStart) > 90*24*time.Hour {
		writeErr(w, http.StatusBadRequest, "range must be positive and at most 90 days")
		return
	}

	bufBeforeSec := int64(et.BufferBeforeMin) * 60
	bufAfterSec := int64(et.BufferAfterMin) * 60
	existing, err := s.store.ListActiveBookingsInRange(r.Context(), ownerType, ownerID, rangeStart.Unix()-86400-bufBeforeSec, rangeEnd.Unix()+86400+bufAfterSec, now.Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	externalBusy, err := s.allBusyIntervals(r.Context(), ownerType, ownerID, rangeStart.Add(-24*time.Hour), rangeEnd.Add(24*time.Hour))
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "unable to check connected calendar availability: "+err.Error())
		return
	}

	req := s.buildAvailabilityRequest(r.Context(), et, sch, rangeStart, rangeEnd, now, existing, externalBusy)
	slots, err := s.engine.ComputeSlots(r.Context(), req)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host_timezone": sch.Timezone,
		"slots":         slots,
	})
}

type bookingInput struct {
	EventTypeID     string            `json:"event_type_id"`
	StartUTC        int64             `json:"start_utc"`
	InviteeName     string            `json:"invitee_name"`
	InviteeEmail    string            `json:"invitee_email"`
	InviteeTimezone string            `json:"invitee_timezone"`
	Guests          []string          `json:"guests"`
	Answers         map[string]string `json:"answers"`
	Notes           string            `json:"notes"`
	ExternalRef     string            `json:"external_ref"`
	SingleUseToken  string            `json:"single_use_token"`
}

func (s *Server) createBookingForEventType(ctx context.Context, et *store.EventType, in bookingInput, forcePending bool, clientID string, actor store.Actor) (*store.Booking, int, error) {
	primaryAddr, err := mail.ParseAddress(strings.TrimSpace(in.InviteeEmail))
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("valid invitee_email required")
	}
	if strings.TrimSpace(in.InviteeName) == "" {
		return nil, http.StatusBadRequest, errors.New("invitee_name required")
	}
	if in.InviteeTimezone == "" {
		in.InviteeTimezone = "UTC"
	}
	if _, err := time.LoadLocation(in.InviteeTimezone); err != nil {
		return nil, http.StatusBadRequest, errors.New("invalid invitee_timezone")
	}

	// Validate up to 10 unique additional guest email addresses.
	if len(in.Guests) > 10 {
		return nil, http.StatusBadRequest, errors.New("at most 10 additional guests are allowed")
	}
	attendees := make([]store.Attendee, 0, 1+len(in.Guests))
	primaryEmail := strings.ToLower(strings.TrimSpace(primaryAddr.Address))
	attendees = append(attendees, store.Attendee{
		Name:     strings.TrimSpace(in.InviteeName),
		Email:    primaryEmail,
		Timezone: in.InviteeTimezone,
	})
	seenEmails := map[string]bool{primaryEmail: true}
	for _, rawGuest := range in.Guests {
		rawGuest = strings.TrimSpace(rawGuest)
		if rawGuest == "" {
			continue
		}
		ga, gErr := mail.ParseAddress(rawGuest)
		if gErr != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("invalid guest email %q", rawGuest)
		}
		gEmail := strings.ToLower(strings.TrimSpace(ga.Address))
		if seenEmails[gEmail] {
			continue
		}
		seenEmails[gEmail] = true
		gName := strings.TrimSpace(ga.Name)
		if gName == "" {
			gName = gEmail
		}
		attendees = append(attendees, store.Attendee{
			Name:     gName,
			Email:    gEmail,
			Timezone: in.InviteeTimezone,
		})
	}

	now := s.nowFunc()
	suToken := strings.TrimSpace(in.SingleUseToken)
	if suToken != "" {
		link, lErr := s.store.GetSingleUseLinkByToken(ctx, suToken)
		if lErr != nil || link.EventTypeID != et.ID || link.UsedAt != 0 || (link.ExpiresAt > 0 && link.ExpiresAt <= now.Unix()) {
			return nil, http.StatusGone, errors.New("this single-use booking link has already been used or expired")
		}
	}

	sch, err := s.store.GetScheduleByID(ctx, et.ScheduleID)
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New("schedule missing")
	}

	startTime := time.Unix(in.StartUTC, 0).UTC()
	endTime := startTime.Add(time.Duration(et.DurationMin) * time.Minute)

	status := store.BookingConfirmed
	var holdExpires int64
	if et.RequiresApproval || forcePending {
		status = store.BookingPendingApproval
		expMin := et.HoldExpiryMin
		if expMin <= 0 {
			expMin = 1440
		}
		holdExpires = now.Unix() + int64(expMin)*60
	}

	b := &store.Booking{
		EventTypeID:     et.ID,
		OwnerType:       et.OwnerType,
		OwnerID:         et.OwnerID,
		StartUTC:        startTime.Unix(),
		EndUTC:          endTime.Unix(),
		HostTimezone:    sch.Timezone,
		InviteeTimezone: in.InviteeTimezone,
		Status:          status,
		HoldExpiresAt:   holdExpires,
		ClientID:        clientID,
		ExternalRef:     in.ExternalRef,
		Answers:         in.Answers,
		Notes:           in.Notes,
	}

	bufBefore := int64(et.BufferBeforeMin) * 60
	bufAfter := int64(et.BufferAfterMin) * 60

	externalBusy, err := s.allBusyIntervals(ctx, et.OwnerType, et.OwnerID, startTime.Add(-24*time.Hour), endTime.Add(24*time.Hour))
	if err != nil {
		return nil, http.StatusServiceUnavailable, fmt.Errorf("unable to verify connected calendar availability: %w", err)
	}

	// Re-verify using the exact same Odin WASM core inside the atomic booking transaction.
	recheck := func(txCtx context.Context, existingActive []store.Booking) error {
		req := s.buildAvailabilityRequest(txCtx, et, sch, startTime.Add(-24*time.Hour), endTime.Add(24*time.Hour), now, existingActive, externalBusy)
		ok, err := s.engine.IsSlotAvailable(txCtx, req, startTime, endTime)
		if err != nil {
			return err
		}
		if !ok {
			return store.ErrSlotConflict
		}
		return nil
	}

	if err := s.store.CreateBookingAtomic(ctx, b, attendees, bufBefore, bufAfter, now.Unix(), recheck, actor); err != nil {
		if errors.Is(err, store.ErrSlotConflict) {
			return nil, http.StatusConflict, store.ErrSlotConflict
		}
		return nil, http.StatusInternalServerError, err
	}

	if suToken != "" {
		consumed, cErr := s.store.ConsumeSingleUseLink(ctx, suToken, et.ID, b.ID, now.Unix())
		if cErr != nil || !consumed {
			_, _ = s.store.UpdateBookingStatus(ctx, b.ID, store.BookingCancelled, actor)
			return nil, http.StatusGone, errors.New("this single-use booking link has already been used or expired")
		}
	}

	if s.cal != nil && b.Status == store.BookingConfirmed {
		_ = s.cal.WriteBooking(ctx, et.OwnerID, et, b)
	}
	if s.notify != nil {
		_ = s.notify.SendBookingCreated(ctx, et, b)
	}

	s.dispatchWebhookEvent(ctx, et.OwnerType, et.OwnerID, "booking.created", b)
	return b, http.StatusCreated, nil
}

func (s *Server) handleCreatePublicBooking(w http.ResponseWriter, r *http.Request) {
	_, _, _, _, et, err := s.lookupPublicEventType(r.Context(), r.PathValue("owner_slug"), r.PathValue("event_slug"))
	if err != nil || !et.Active {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	var in bookingInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.SingleUseToken == "" {
		in.SingleUseToken = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	actor := store.Actor{Type: "invitee", ID: in.InviteeEmail, AccountID: et.OwnerID}
	b, code, err := s.createBookingForEventType(r.Context(), et, in, false, "", actor)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, code, b)
}

func (s *Server) handleGetBookingByToken(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	b, err := s.store.GetBookingByCancelToken(r.Context(), token)
	tokenKind := "cancel"
	if err != nil {
		b, err = s.store.GetBookingByRescheduleToken(r.Context(), token)
		tokenKind = "reschedule"
	}
	if err != nil {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	et, err := s.store.GetEventTypeByID(r.Context(), b.EventTypeID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	var ownerSlug, ownerName string
	if b.OwnerType == store.OwnerAccount {
		if acc, err := s.store.GetAccountByID(r.Context(), b.OwnerID); err == nil {
			ownerSlug = acc.Slug
			ownerName = acc.Name
		}
	} else if b.OwnerType == store.OwnerResource {
		if res, err := s.store.GetResourceByID(r.Context(), b.OwnerID); err == nil {
			ownerSlug = res.Slug
			ownerName = res.Name
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token_kind":       tokenKind,
		"id":               b.ID,
		"status":           b.Status,
		"start_utc":        b.StartUTC,
		"end_utc":          b.EndUTC,
		"invitee_timezone": b.InviteeTimezone,
		"owner_slug":       ownerSlug,
		"owner_name":       ownerName,
		"event_slug":       et.Slug,
		"event_name":       et.Name,
		"duration_min":     et.DurationMin,
		"location_value":   et.LocationValue,
	})
}

func (s *Server) handleCancelBookingByToken(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBookingByCancelToken(r.Context(), r.PathValue("token"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	updated, err := s.store.UpdateBookingStatus(r.Context(), b.ID, store.BookingCancelled, store.Actor{Type: "invitee", ID: "cancel_token", AccountID: b.OwnerID})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.cal != nil {
		_ = s.cal.DeleteBookingEvent(r.Context(), updated)
	}
	if s.notify != nil {
		if et, err := s.store.GetEventTypeByID(r.Context(), updated.EventTypeID); err == nil {
			_ = s.notify.SendBookingCancelled(r.Context(), et, updated)
		}
	}
	s.dispatchWebhookEvent(r.Context(), b.OwnerType, b.OwnerID, "booking.cancelled", updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRescheduleBookingByToken(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBookingByRescheduleToken(r.Context(), r.PathValue("token"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	var in struct {
		StartUTC int64 `json:"start_utc"`
	}
	if err := decodeJSON(r, &in); err != nil || in.StartUTC <= 0 {
		writeErr(w, http.StatusBadRequest, "valid start_utc required")
		return
	}
	updated, code, err := s.rescheduleBooking(r.Context(), b, in.StartUTC, store.Actor{Type: "invitee", ID: "reschedule_token", AccountID: b.OwnerID})
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, code, updated)
}

func (s *Server) rescheduleBooking(ctx context.Context, b *store.Booking, newStartUTC int64, actor store.Actor) (*store.Booking, int, error) {
	et, err := s.store.GetEventTypeByID(ctx, b.EventTypeID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	sch, err := s.store.GetScheduleByID(ctx, et.ScheduleID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	now := s.nowFunc()
	startTime := time.Unix(newStartUTC, 0).UTC()
	endTime := startTime.Add(time.Duration(et.DurationMin) * time.Minute)
	bufBefore := int64(et.BufferBeforeMin) * 60
	bufAfter := int64(et.BufferAfterMin) * 60

	externalBusy, err := s.allBusyIntervals(ctx, et.OwnerType, et.OwnerID, startTime.Add(-24*time.Hour), endTime.Add(24*time.Hour))
	if err != nil {
		return nil, http.StatusServiceUnavailable, fmt.Errorf("unable to verify connected calendar availability: %w", err)
	}
	if len(externalBusy) > 0 {
		// Exclude the booking's own current event interval so moving partially overlapping itself works.
		filteredBusy := make([]core.Interval, 0, len(externalBusy))
		for _, iv := range externalBusy {
			if iv.StartUTC == b.StartUTC && iv.EndUTC == b.EndUTC {
				continue
			}
			filteredBusy = append(filteredBusy, iv)
		}
		externalBusy = filteredBusy
	}

	recheck := func(txCtx context.Context, existingActive []store.Booking) error {
		req := s.buildAvailabilityRequest(txCtx, et, sch, startTime.Add(-24*time.Hour), endTime.Add(24*time.Hour), now, existingActive, externalBusy)
		ok, err := s.engine.IsSlotAvailable(txCtx, req, startTime, endTime)
		if err != nil {
			return err
		}
		if !ok {
			return store.ErrSlotConflict
		}
		return nil
	}

	updated, err := s.store.RescheduleBookingAtomic(ctx, b.ID, startTime.Unix(), endTime.Unix(), bufBefore, bufAfter, now.Unix(), recheck, actor)
	if err != nil {
		if errors.Is(err, store.ErrSlotConflict) {
			return nil, http.StatusConflict, store.ErrSlotConflict
		}
		return nil, http.StatusInternalServerError, err
	}
	if s.cal != nil {
		_ = s.cal.UpdateBookingEvent(ctx, updated)
	}
	if s.notify != nil {
		_ = s.notify.SendBookingRescheduled(ctx, et, updated)
	}
	s.dispatchWebhookEvent(ctx, b.OwnerType, b.OwnerID, "booking.rescheduled", updated)
	return updated, http.StatusOK, nil
}

// --- Slots availability & text formatter (Vimcal idea) ---

func formatSlotLines(slots []core.Interval, loc *time.Location, use24Hour bool, baseLink string) (plain string, markdown string) {
	timeFmt := "3:04 PM"
	if use24Hour {
		timeFmt = "15:04"
	}
	plainLines := make([]string, 0, len(slots))
	markdownLines := make([]string, 0, len(slots))
	for _, sl := range slots {
		st := time.Unix(sl.StartUTC, 0).In(loc)
		en := time.Unix(sl.EndUTC, 0).In(loc)
		label := fmt.Sprintf("%s %s–%s (%s)", st.Format("Mon, Jan 2"), st.Format(timeFmt), en.Format(timeFmt), st.Format("MST"))
		if baseLink != "" {
			link := fmt.Sprintf("%s?slot=%d", baseLink, sl.StartUTC)
			plainLines = append(plainLines, fmt.Sprintf("- %s: %s", label, link))
			markdownLines = append(markdownLines, fmt.Sprintf("- [%s](%s)", label, link))
		} else {
			plainLines = append(plainLines, "- "+label)
			markdownLines = append(markdownLines, "- "+label)
		}
	}
	return strings.Join(plainLines, "\n"), strings.Join(markdownLines, "\n")
}

func (s *Server) handleGetFreeSlots(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	q := r.URL.Query()
	now := s.nowFunc()

	tzName := strings.TrimSpace(q.Get("timezone"))
	if tzName == "" {
		tzName = p.Account.Timezone
	}
	if tzName == "" {
		tzName = "UTC"
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}

	defaultStart := now.In(loc)
	defaultStart = time.Date(defaultStart.Year(), defaultStart.Month(), defaultStart.Day(), 0, 0, 0, 0, loc).UTC()
	rangeStart, err := parseTimeParam(q.Get("start"), defaultStart)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid start parameter (RFC3339 or unix seconds)")
		return
	}
	rangeEnd, err := parseTimeParam(q.Get("end"), rangeStart.Add(7*24*time.Hour))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid end parameter (RFC3339 or unix seconds)")
		return
	}
	if !rangeEnd.After(rangeStart) || rangeEnd.Sub(rangeStart) > 60*24*time.Hour {
		writeErr(w, http.StatusBadRequest, "range must be positive and at most 60 days")
		return
	}

	durationMin := int32(30)
	if raw := strings.TrimSpace(q.Get("duration_min")); raw != "" {
		d, err := strconv.Atoi(raw)
		if err != nil || d < 5 || d > 480 {
			writeErr(w, http.StatusBadRequest, "duration_min must be between 5 and 480")
			return
		}
		durationMin = int32(d)
	}
	stepMin := durationMin
	if stepMin > 30 {
		stepMin = 30
	}
	if raw := strings.TrimSpace(q.Get("step_min")); raw != "" {
		st, err := strconv.Atoi(raw)
		if err != nil || st < 5 || st > 240 {
			writeErr(w, http.StatusBadRequest, "step_min must be between 5 and 240")
			return
		}
		stepMin = int32(st)
	}

	use24h := p.Account.TimeFormat == "24h"
	if raw := strings.TrimSpace(q.Get("use_24h")); raw != "" {
		use24h = raw == "1" || strings.EqualFold(raw, "true")
	}

	// Resolve schedule: optional event_type_id -> event type's schedule + booking link;
	// otherwise account's default schedule (or Mon-Fri 9:00-17:00 fallback).
	var sch *store.Schedule
	var baseLink string
	var bufBefore, bufAfter, minNotice, maxAdvance, maxPerDay int32
	maxAdvance = 60

	if etID := strings.TrimSpace(q.Get("event_type_id")); etID != "" {
		et, err := s.store.GetEventTypeByID(r.Context(), etID)
		if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
			writeErr(w, http.StatusNotFound, "event type not found")
			return
		}
		if et.ScheduleID != "" {
			sch, _ = s.store.GetScheduleByID(r.Context(), et.ScheduleID)
		}
		bufBefore = et.BufferBeforeMin
		bufAfter = et.BufferAfterMin
		minNotice = et.MinNoticeMin
		if et.MaxAdvanceDays > 0 {
			maxAdvance = et.MaxAdvanceDays
		}
		maxPerDay = et.MaxBookingsPerDay
		if q.Get("duration_min") == "" && et.DurationMin > 0 {
			durationMin = et.DurationMin
		}
		if q.Get("step_min") == "" && et.StepMin > 0 {
			stepMin = et.StepMin
		}
		baseLink = fmt.Sprintf("%s/%s/%s", s.cfg.PublicURL, s.ownerSlugForEventType(r.Context(), et), et.Slug)
	}

	if sch == nil {
		if schedules, err := s.store.ListSchedules(r.Context(), store.OwnerAccount, p.Account.ID); err == nil && len(schedules) > 0 {
			for i := range schedules {
				if schedules[i].IsDefault {
					sch = &schedules[i]
					break
				}
			}
			if sch == nil {
				sch = &schedules[0]
			}
		}
	}
	if sch == nil {
		sch = &store.Schedule{
			Timezone: tzName,
			Weekly: []core.WeeklyWindow{
				{Weekday: 1, StartMin: 9 * 60, EndMin: 17 * 60},
				{Weekday: 2, StartMin: 9 * 60, EndMin: 17 * 60},
				{Weekday: 3, StartMin: 9 * 60, EndMin: 17 * 60},
				{Weekday: 4, StartMin: 9 * 60, EndMin: 17 * 60},
				{Weekday: 5, StartMin: 9 * 60, EndMin: 17 * 60},
			},
		}
	}

	padStart := rangeStart.Add(-24 * time.Hour)
	padEnd := rangeEnd.Add(24 * time.Hour)
	existing, err := s.store.ListActiveBookingsInRange(r.Context(), store.OwnerAccount, p.Account.ID, padStart.Unix(), padEnd.Unix(), now.Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	extBusy, err := s.allBusyIntervals(r.Context(), store.OwnerAccount, p.Account.ID, padStart, padEnd)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "failed to read connected calendar availability: "+err.Error())
		return
	}

	busy := make([]core.Interval, 0, len(existing)+len(extBusy))
	existingIntervals := make([]core.Interval, 0, len(existing))
	for _, b := range existing {
		iv := core.Interval{StartUTC: b.StartUTC, EndUTC: b.EndUTC}
		busy = append(busy, iv)
		existingIntervals = append(existingIntervals, iv)
	}
	busy = append(busy, extBusy...)

	slots, err := s.engine.ComputeSlots(r.Context(), core.Request{
		RangeStart:        rangeStart,
		RangeEnd:          rangeEnd,
		Now:               now,
		HostTimezone:      sch.Timezone,
		DurationMin:       durationMin,
		StepMin:           stepMin,
		BufferBeforeMin:   bufBefore,
		BufferAfterMin:    bufAfter,
		MinNoticeMin:      minNotice,
		MaxAdvanceDays:    maxAdvance,
		MaxBookingsPerDay: maxPerDay,
		Weekly:            sch.Weekly,
		Overrides:         sch.Overrides,
		Busy:              busy,
		ExistingBookings:  existingIntervals,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if slots == nil {
		slots = []core.Interval{}
	}

	textLimit := 20
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			textLimit = n
		}
	}
	forFormat := slots
	if len(forFormat) > textLimit {
		forFormat = forFormat[:textLimit]
	}
	plain, md := formatSlotLines(forFormat, loc, use24h, baseLink)

	writeJSON(w, http.StatusOK, map[string]any{
		"start_utc":    rangeStart.Unix(),
		"end_utc":      rangeEnd.Unix(),
		"duration_min": durationMin,
		"timezone":     tzName,
		"slots":        slots,
		"text":         plain,
		"markdown":     md,
		"count":        len(slots),
	})
}

func (s *Server) handleFormatSlotsText(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		EventTypeID string          `json:"event_type_id"`
		Timezone    string          `json:"timezone"`
		Use24Hour   bool            `json:"use_24h"`
		Slots       []core.Interval `json:"slots"`
		Grouped     bool            `json:"grouped"`
		LinkStyle   string          `json:"link_style"`
		DateFormat  string          `json:"date_format"`
		BookingURL  string          `json:"booking_url"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Timezone == "" {
		in.Timezone = p.Account.Timezone
	}
	loc, err := time.LoadLocation(in.Timezone)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}

	var baseLink string
	if in.EventTypeID != "" {
		if et, err := s.store.GetEventTypeByID(r.Context(), in.EventTypeID); err == nil && s.checkEventTypeOwnership(r.Context(), p, et) {
			ownerSlug := p.Account.Slug
			if et.OwnerType == store.OwnerResource {
				if res, err := s.store.GetResourceByID(r.Context(), et.OwnerID); err == nil {
					ownerSlug = res.Slug
				}
			}
			baseLink = fmt.Sprintf("%s/%s/%s", s.cfg.PublicURL, ownerSlug, et.Slug)
		}
	}

	if in.Grouped || in.LinkStyle != "" || in.DateFormat != "" || in.BookingURL != "" {
		df := in.DateFormat
		if df == "" && in.Use24Hour {
			df = "24h"
		}
		link := strings.TrimSpace(in.BookingURL)
		if link == "" {
			link = baseLink
		}
		plain, md, htmlOut := formatGroupedSlotOffer(in.Slots, loc, in.LinkStyle, df, link)
		writeJSON(w, http.StatusOK, map[string]any{
			"text":     plain,
			"markdown": md,
			"html":     htmlOut,
			"count":    len(in.Slots),
		})
		return
	}

	plain, md := formatSlotLines(in.Slots, loc, in.Use24Hour, baseLink)

	writeJSON(w, http.StatusOK, map[string]any{
		"text":     plain,
		"markdown": md,
		"count":    len(in.Slots),
	})
}

// --- Bookings management ---

func (s *Server) handleListBookings(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ownerType, ownerID, err := s.resolveOwner(r.Context(), p, r.URL.Query().Get("resource_id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	limit, offset, paginated, perr := parsePagination(r, 50, 200)
	if perr != "" {
		writeErr(w, http.StatusBadRequest, perr)
		return
	}
	list, err := s.store.ListBookings(r.Context(), ownerType, ownerID, r.URL.Query().Get("status"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	filtered := make([]store.Booking, 0, len(list))
	for _, b := range list {
		if p.AllowsEventType(b.EventTypeID) {
			filtered = append(filtered, b)
		}
	}
	page, nextCursor, hasMore := paginateSlice(filtered, limit, offset, paginated)
	resp := map[string]any{
		"bookings": page,
		"has_more": hasMore,
	}
	if nextCursor != "" {
		resp["next_cursor"] = nextCursor
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCreateBooking(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in bookingInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	et, err := s.store.GetEventTypeByID(r.Context(), in.EventTypeID)
	if err != nil || !s.checkEventTypeOwnership(r.Context(), p, et) {
		writeErr(w, http.StatusNotFound, "event type not found")
		return
	}
	// Propose-only agent tokens and bookings:propose-only OAuth tokens always create pending_approval bookings for host review.
	forcePending := p.Scope == store.ScopePropose || (p.ActorType == "oauth" && !p.HasOAuthScope(store.OAuthScopeBookingsWrite))
	b, code, err := s.createBookingForEventType(r.Context(), et, in, forcePending, p.ClientID, p.Actor())
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, code, b)
}

func (s *Server) checkBookingOwnership(ctx context.Context, p *auth.Principal, b *store.Booking) bool {
	if !p.AllowsEventType(b.EventTypeID) {
		return false
	}
	if b.OwnerType == store.OwnerAccount {
		return b.OwnerID == p.Account.ID
	}
	if b.OwnerType == store.OwnerResource {
		_, _, err := s.resolveOwner(ctx, p, b.OwnerID)
		return err == nil
	}
	return false
}

func (s *Server) handleGetBooking(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	b, err := s.store.GetBookingByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkBookingOwnership(r.Context(), p, b) {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleApproveBooking(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	b, err := s.store.GetBookingByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkBookingOwnership(r.Context(), p, b) {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	updated, err := s.store.UpdateBookingStatus(r.Context(), b.ID, store.BookingConfirmed, p.Actor())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.cal != nil || s.notify != nil {
		if et, err := s.store.GetEventTypeByID(r.Context(), b.EventTypeID); err == nil {
			if s.cal != nil {
				_ = s.cal.WriteBooking(r.Context(), b.OwnerID, et, updated)
			}
			if s.notify != nil {
				_ = s.notify.SendBookingConfirmed(r.Context(), et, updated)
			}
		}
	}
	s.dispatchWebhookEvent(r.Context(), b.OwnerType, b.OwnerID, "booking.approved", updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeclineBooking(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	b, err := s.store.GetBookingByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkBookingOwnership(r.Context(), p, b) {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	updated, err := s.store.UpdateBookingStatus(r.Context(), b.ID, store.BookingDeclined, p.Actor())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.cal != nil {
		_ = s.cal.DeleteBookingEvent(r.Context(), updated)
	}
	if s.notify != nil {
		if et, err := s.store.GetEventTypeByID(r.Context(), updated.EventTypeID); err == nil {
			_ = s.notify.SendBookingCancelled(r.Context(), et, updated)
		}
	}
	s.dispatchWebhookEvent(r.Context(), b.OwnerType, b.OwnerID, "booking.declined", updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleCancelBooking(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	b, err := s.store.GetBookingByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkBookingOwnership(r.Context(), p, b) {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	updated, err := s.store.UpdateBookingStatus(r.Context(), b.ID, store.BookingCancelled, p.Actor())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.cal != nil {
		_ = s.cal.DeleteBookingEvent(r.Context(), updated)
	}
	if s.notify != nil {
		if et, err := s.store.GetEventTypeByID(r.Context(), updated.EventTypeID); err == nil {
			_ = s.notify.SendBookingCancelled(r.Context(), et, updated)
		}
	}
	s.dispatchWebhookEvent(r.Context(), b.OwnerType, b.OwnerID, "booking.cancelled", updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRescheduleBooking(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	b, err := s.store.GetBookingByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkBookingOwnership(r.Context(), p, b) {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	var in struct {
		StartUTC int64 `json:"start_utc"`
	}
	if err := decodeJSON(r, &in); err != nil || in.StartUTC <= 0 {
		writeErr(w, http.StatusBadRequest, "valid start_utc required")
		return
	}
	updated, code, err := s.rescheduleBooking(r.Context(), b, in.StartUTC, p.Actor())
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, code, updated)
}

func (s *Server) handleMarkNoShow(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	b, err := s.store.GetBookingByID(r.Context(), r.PathValue("id"))
	if err != nil || !s.checkBookingOwnership(r.Context(), p, b) {
		writeErr(w, http.StatusNotFound, "booking not found")
		return
	}
	updated, err := s.store.UpdateBookingStatus(r.Context(), b.ID, store.BookingNoShow, p.Actor())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.dispatchWebhookEvent(r.Context(), b.OwnerType, b.OwnerID, "booking.no_show", updated)
	writeJSON(w, http.StatusOK, updated)
}

// --- Agent tokens & embedding clients ---

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	list, err := s.store.ListAgentTokens(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Name         string   `json:"name"`
		Scope        string   `json:"scope"`
		EventTypeIDs []string `json:"event_type_ids"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Scope == "" {
		in.Scope = store.ScopeRead
	}
	if in.Scope != store.ScopeRead && in.Scope != store.ScopePropose && in.Scope != store.ScopeAct {
		writeErr(w, http.StatusBadRequest, "scope must be read, propose, or act")
		return
	}
	rawToken := "vcal_" + store.NewSecretToken()
	tok := &store.AgentToken{
		AccountID:    p.Account.ID,
		Name:         strings.TrimSpace(in.Name),
		TokenHash:    auth.HashToken(rawToken),
		Scope:        in.Scope,
		EventTypeIDs: in.EventTypeIDs,
	}
	if tok.Name == "" {
		tok.Name = "Agent token"
	}
	if err := s.store.CreateAgentToken(r.Context(), tok, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":     tok,
		"raw_token": rawToken, // shown once only
	})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if err := s.store.RevokeAgentToken(r.Context(), r.PathValue("id"), p.Account.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusNotFound, "token not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

func (s *Server) handleListClients(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	list, err := s.store.ListEmbedClients(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": list})
}

func (s *Server) handleCreateClient(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	rawSecret := "vcs_" + store.NewSecretToken()
	secretHash, err := auth.HashPassword(rawSecret)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cli := &store.EmbedClient{
		OwnerAccountID:   p.Account.ID,
		Name:             strings.TrimSpace(in.Name),
		ClientID:         store.NewID("vcc"),
		ClientSecretHash: secretHash,
	}
	if cli.Name == "" {
		cli.Name = "Embedded Product"
	}
	if err := s.store.CreateEmbedClient(r.Context(), cli, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client":        cli,
		"client_secret": rawSecret, // shown once only
	})
}

func (s *Server) handleRevokeClient(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if err := s.store.RevokeEmbedClient(r.Context(), r.PathValue("id"), p.Account.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusNotFound, "client not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

// --- Webhooks & custom domains ---

func (s *Server) handleListWebhooks(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ownerType, ownerID, err := s.resolveOwner(r.Context(), p, r.URL.Query().Get("resource_id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	list, err := s.store.ListWebhooks(r.Context(), ownerType, ownerID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": list})
}

func (s *Server) handleCreateWebhook(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		ResourceID string   `json:"resource_id"`
		URL        string   `json:"url"`
		Events     []string `json:"events"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := ValidateWebhookURL(in.URL, s.cfg.Production); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ownerType, ownerID, err := s.resolveOwner(r.Context(), p, in.ResourceID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "resource not found")
		return
	}
	wh := &store.Webhook{
		OwnerType: ownerType,
		OwnerID:   ownerID,
		URL:       in.URL,
		Events:    in.Events,
		Active:    true,
	}
	if err := s.store.CreateWebhook(r.Context(), wh, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, wh)
}

func (s *Server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if err := s.store.DeleteWebhook(r.Context(), r.PathValue("id"), p.Actor()); err != nil {
		writeErr(w, http.StatusNotFound, "webhook not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListWebhookDeliveries(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	limit, offset, paginated, perr := parsePagination(r, 50, 200)
	if perr != "" {
		writeErr(w, http.StatusBadRequest, perr)
		return
	}
	list, err := s.store.ListWebhookDeliveries(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	page, nextCursor, hasMore := paginateSlice(list, limit, offset, paginated)
	resp := map[string]any{
		"deliveries": page,
		"has_more":   hasMore,
	}
	if nextCursor != "" {
		resp["next_cursor"] = nextCursor
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReplayWebhookDelivery(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	d, err := s.store.GetWebhookDeliveryByID(r.Context(), r.PathValue("delivery_id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "delivery not found")
		return
	}
	hooks, _ := s.store.ListWebhooks(r.Context(), store.OwnerAccount, p.Account.ID)
	var target *store.Webhook
	for i := range hooks {
		if hooks[i].ID == d.WebhookID {
			target = &hooks[i]
			break
		}
	}
	if target == nil {
		writeErr(w, http.StatusNotFound, "webhook not found")
		return
	}
	s.deliverWebhook(r.Context(), *target, d)
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleListCustomDomains(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	list, err := s.store.ListCustomDomains(r.Context(), store.OwnerAccount, p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"custom_domains": list})
}

func (s *Server) handleCreateCustomDomain(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Domain       string `json:"domain"`
		HideBranding *bool  `json:"hide_branding"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	if domain == "" || !strings.Contains(domain, ".") || strings.Contains(domain, "/") {
		writeErr(w, http.StatusBadRequest, "valid hostname required")
		return
	}
	hide := true
	if in.HideBranding != nil {
		hide = *in.HideBranding
	}
	cd := &store.CustomDomain{
		OwnerType:    store.OwnerAccount,
		OwnerID:      p.Account.ID,
		Domain:       domain,
		Verified:     false,
		HideBranding: hide,
	}
	if err := s.store.CreateCustomDomain(r.Context(), cd, p.Actor()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "domain already configured")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, cd)
}

func (s *Server) handleDeleteCustomDomain(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if err := s.store.DeleteCustomDomain(r.Context(), r.PathValue("id"), p.Actor()); err != nil {
		writeErr(w, http.StatusNotFound, "custom domain not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Audit & Export ---

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	limit, offset, paginated, perr := parsePagination(r, 50, 200)
	if perr != "" {
		writeErr(w, http.StatusBadRequest, perr)
		return
	}
	fetchLimit := limit + offset + 1
	if !paginated {
		fetchLimit = 50
	}
	list, err := s.store.ListAudit(r.Context(), p.Account.ID, fetchLimit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	page, nextCursor, hasMore := paginateSlice(list, limit, offset, paginated)
	resp := map[string]any{
		"audit":    page,
		"has_more": hasMore,
	}
	if nextCursor != "" {
		resp["next_cursor"] = nextCursor
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUndoAudit(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	entry, err := s.store.UndoAudit(r.Context(), r.PathValue("id"), p.Account.ID, p.Actor())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "audit entry not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleExportData(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ctx := r.Context()
	schedules, _ := s.store.ListSchedules(ctx, store.OwnerAccount, p.Account.ID)
	resources, _ := s.store.ListResources(ctx, store.OwnerAccount, p.Account.ID)
	eventTypes, _ := s.store.ListEventTypes(ctx, store.OwnerAccount, p.Account.ID)
	bookings, _ := s.store.ListBookings(ctx, store.OwnerAccount, p.Account.ID, "")
	webhooks, _ := s.store.ListWebhooks(ctx, store.OwnerAccount, p.Account.ID)
	domains, _ := s.store.ListCustomDomains(ctx, store.OwnerAccount, p.Account.ID)

	writeJSON(w, http.StatusOK, map[string]any{
		"exported_at":    store.NowUnix(),
		"account":        p.Account,
		"schedules":      schedules,
		"resources":      resources,
		"event_types":    eventTypes,
		"bookings":       bookings,
		"webhooks":       webhooks,
		"custom_domains": domains,
	})
}
