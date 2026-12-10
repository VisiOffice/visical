package calendar

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/store"
)

type oauthPending struct {
	AccountID string
	Provider  string
	ExpiresAt time.Time
}

type BookingChangeFunc func(ctx context.Context, eventType string, booking *store.Booking)

type ServiceConfig struct {
	PublicURL        string
	WebhookSecretKey string // used to sign/verify provider push channel tokens
	Now              func() time.Time
	OnBookingChanged BookingChangeFunc
}

type Service struct {
	store     store.Store
	box       *crypto.Box
	cfg       ServiceConfig
	providers map[string]Provider

	mu      sync.Mutex
	pending map[string]oauthPending
}

func NewService(st store.Store, box *crypto.Box, cfg ServiceConfig, providers ...Provider) *Service {
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	if cfg.WebhookSecretKey == "" {
		cfg.WebhookSecretKey = store.NewSecretToken()
	}
	pm := make(map[string]Provider, len(providers))
	for _, p := range providers {
		if p != nil {
			pm[p.Name()] = p
		}
	}
	return &Service{
		store:     st,
		box:       box,
		cfg:       cfg,
		providers: pm,
		pending:   make(map[string]oauthPending),
	}
}

func (s *Service) SetOnBookingChanged(fn BookingChangeFunc) {
	s.cfg.OnBookingChanged = fn
}

func (s *Service) Provider(name string) (Provider, error) {
	p, ok := s.providers[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, ErrUnsupportedProvider
	}
	if !p.Configured() {
		return nil, ErrProviderNotConfigured
	}
	return p, nil
}

func (s *Service) RedirectURI(providerName string) string {
	return fmt.Sprintf("%s/api/v1/connections/%s/callback", s.cfg.PublicURL, providerName)
}

func (s *Service) WebhookURL(providerName string) string {
	return fmt.Sprintf("%s/api/v1/calendar-webhooks/%s", s.cfg.PublicURL, providerName)
}

func (s *Service) ChannelToken(calendarID string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.WebhookSecretKey))
	mac.Write([]byte("cal-watch:" + calendarID))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) VerifyChannelToken(calendarID, token string) bool {
	expected := s.ChannelToken(calendarID)
	return hmac.Equal([]byte(expected), []byte(token))
}

// StartConnect generates an OAuth consent link for the host (or an agent to hand to the host).
func (s *Service) StartConnect(accountID, providerName string) (authorizeURL string, state string, err error) {
	p, err := s.Provider(providerName)
	if err != nil {
		return "", "", err
	}
	state = store.NewSecretToken()
	s.mu.Lock()
	now := s.cfg.Now()
	for k, v := range s.pending {
		if now.After(v.ExpiresAt) {
			delete(s.pending, k)
		}
	}
	s.pending[state] = oauthPending{
		AccountID: accountID,
		Provider:  p.Name(),
		ExpiresAt: now.Add(15 * time.Minute),
	}
	s.mu.Unlock()

	return p.AuthURL(state, s.RedirectURI(p.Name())), state, nil
}

// FinishConnect completes the OAuth callback, encrypts tokens at rest, discovers calendars,
// and starts a push watch channel when a public HTTPS URL is configured.
func (s *Service) FinishConnect(ctx context.Context, providerName, code, state string) (*store.Connection, error) {
	p, err := s.Provider(providerName)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	pend, ok := s.pending[state]
	delete(s.pending, state)
	s.mu.Unlock()
	if !ok || pend.Provider != p.Name() || s.cfg.Now().After(pend.ExpiresAt) {
		return nil, errors.New("invalid or expired oauth state")
	}

	tokens, email, err := p.ExchangeCode(ctx, code, s.RedirectURI(p.Name()))
	if err != nil {
		return nil, fmt.Errorf("oauth code exchange: %w", err)
	}
	encTokens, err := s.encryptTokens(tokens)
	if err != nil {
		return nil, err
	}

	actor := store.Actor{Type: "host", ID: pend.AccountID, AccountID: pend.AccountID}
	conn := &store.Connection{
		AccountID:       pend.AccountID,
		Provider:        p.Name(),
		ProviderEmail:   email,
		EncryptedTokens: encTokens,
		Status:          "active",
	}
	if err := s.store.CreateConnection(ctx, conn, actor); err != nil {
		return nil, err
	}

	if err := s.SyncCalendars(ctx, conn); err != nil {
		return conn, err
	}
	return s.store.GetConnectionByID(ctx, conn.ID)
}

func (s *Service) encryptTokens(t TokenSet) (string, error) {
	raw, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	return s.box.Encrypt(raw)
}

func (s *Service) decryptTokens(enc string) (TokenSet, error) {
	raw, err := s.box.Decrypt(enc)
	if err != nil {
		return TokenSet{}, err
	}
	var t TokenSet
	if err := json.Unmarshal(raw, &t); err != nil {
		return TokenSet{}, err
	}
	return t, nil
}

func (s *Service) accessTokenFor(ctx context.Context, conn *store.Connection, p Provider) (string, error) {
	tok, err := s.decryptTokens(conn.EncryptedTokens)
	if err != nil {
		return "", fmt.Errorf("decrypt tokens for %s: %w", conn.ID, err)
	}
	if !tok.NeedsRefresh(s.cfg.Now()) {
		return tok.AccessToken, nil
	}
	refreshed, err := p.RefreshToken(ctx, tok.RefreshToken)
	if err != nil {
		_ = s.store.UpdateConnectionTokens(ctx, conn.ID, conn.EncryptedTokens, "error")
		return "", fmt.Errorf("refresh token for %s: %w", conn.ID, err)
	}
	enc, err := s.encryptTokens(refreshed)
	if err != nil {
		return "", err
	}
	conn.EncryptedTokens = enc
	conn.Status = "active"
	if err := s.store.UpdateConnectionTokens(ctx, conn.ID, enc, "active"); err != nil {
		return "", err
	}
	return refreshed.AccessToken, nil
}

// SyncCalendars fetches the connection's calendar list and upserts them in the store.
// Primary calendar defaults to check_conflicts=true, and becomes write_bookings=true
// if the account does not yet have a write calendar.
func (s *Service) SyncCalendars(ctx context.Context, conn *store.Connection) error {
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	remoteCals, err := p.ListCalendars(ctx, accessToken)
	if err != nil {
		return err
	}

	existingAccountCals, _ := s.store.ListCalendarsByAccount(ctx, conn.AccountID)
	hasWriteCal := false
	for _, c := range existingAccountCals {
		if c.WriteBookings {
			hasWriteCal = true
			break
		}
	}

	for _, rc := range remoteCals {
		write := false
		if !hasWriteCal && rc.Primary && rc.Writable {
			write = true
			hasWriteCal = true
		}
		cal := &store.Calendar{
			ConnectionID:   conn.ID,
			ExternalID:     rc.ExternalID,
			Name:           rc.Name,
			CheckConflicts: rc.Primary,
			WriteBookings:  write,
		}
		if err := s.store.UpsertCalendar(ctx, cal); err != nil {
			return err
		}
		if write && strings.HasPrefix(s.cfg.PublicURL, "https://") {
			_ = s.EnsureWatch(ctx, conn, cal)
		}
	}
	return nil
}

// EnsureWatch registers or renews a provider push notification channel for a calendar.
func (s *Service) EnsureWatch(ctx context.Context, conn *store.Connection, cal *store.Calendar) error {
	if cal.WebhookChannelID != "" && cal.WebhookExpiresAt > s.cfg.Now().Add(12*time.Hour).Unix() {
		return nil
	}
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	ch, err := p.WatchCalendar(ctx, accessToken, cal.ExternalID, s.WebhookURL(conn.Provider), s.ChannelToken(cal.ID))
	if err != nil {
		return err
	}
	cal.WebhookChannelID = ch.ChannelID
	cal.WebhookExpiresAt = ch.ExpiresAtUTC
	return s.store.UpdateCalendarSyncState(ctx, cal.ID, cal.SyncToken, ch.ChannelID, ch.ExpiresAtUTC)
}

// FetchBusy reads busy intervals across ALL active connections and ALL calendars marked
// check_conflicts=true for an account (primary + secondary). Fails closed if any active
// provider cannot be reached so stale/unreachable calendars never cause double bookings.
func (s *Service) FetchBusy(ctx context.Context, accountID string, startUTC, endUTC time.Time) ([]core.Interval, error) {
	conns, err := s.store.ListConnections(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if len(conns) == 0 {
		return nil, nil
	}

	var allBusy []core.Interval
	for i := range conns {
		conn := &conns[i]
		if conn.Status != "active" {
			return nil, fmt.Errorf("calendar connection %s (%s) is in status %q; reconnect required", conn.ProviderEmail, conn.Provider, conn.Status)
		}
		var checkedIDs []string
		for _, cal := range conn.Calendars {
			if cal.CheckConflicts {
				checkedIDs = append(checkedIDs, cal.ExternalID)
			}
		}
		if len(checkedIDs) == 0 {
			continue
		}
		p, err := s.Provider(conn.Provider)
		if err != nil {
			return nil, err
		}
		accessToken, err := s.accessTokenFor(ctx, conn, p)
		if err != nil {
			return nil, err
		}
		busy, err := p.FetchBusy(ctx, accessToken, checkedIDs, startUTC, endUTC)
		if err != nil {
			return nil, fmt.Errorf("fetch busy from %s (%s): %w", conn.Provider, conn.ProviderEmail, err)
		}
		allBusy = append(allBusy, busy...)
	}
	return allBusy, nil
}

func (s *Service) findWriteTarget(ctx context.Context, accountID string) (*store.Connection, *store.Calendar, Provider, error) {
	conns, err := s.store.ListConnections(ctx, accountID)
	if err != nil {
		return nil, nil, nil, err
	}
	for i := range conns {
		conn := &conns[i]
		if conn.Status != "active" {
			continue
		}
		for j := range conn.Calendars {
			cal := &conn.Calendars[j]
			if cal.WriteBookings {
				p, err := s.Provider(conn.Provider)
				if err != nil {
					return nil, nil, nil, err
				}
				return conn, cal, p, nil
			}
		}
	}
	return nil, nil, nil, nil
}

func (s *Service) findCalendarTarget(ctx context.Context, accountID, externalCalendarID string) (*store.Connection, *store.Calendar, Provider, error) {
	conns, err := s.store.ListConnections(ctx, accountID)
	if err != nil {
		return nil, nil, nil, err
	}
	for i := range conns {
		conn := &conns[i]
		for j := range conn.Calendars {
			cal := &conn.Calendars[j]
			if cal.ExternalID == externalCalendarID {
				p, err := s.Provider(conn.Provider)
				if err != nil {
					return nil, nil, nil, err
				}
				return conn, cal, p, nil
			}
		}
	}
	return nil, nil, nil, store.ErrNotFound
}

// WriteBooking creates the booked event on the host's designated write calendar (if connected).
// Resources or accounts without a connected write calendar cleanly no-op.
func (s *Service) WriteBooking(ctx context.Context, accountID string, et *store.EventType, b *store.Booking) error {
	if b.OwnerType != store.OwnerAccount || b.Status != store.BookingConfirmed {
		return nil
	}
	conn, cal, p, err := s.findWriteTarget(ctx, accountID)
	if err != nil || conn == nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}

	attendees := make([]EventAttendee, 0, len(b.Attendees))
	for _, a := range b.Attendees {
		attendees = append(attendees, EventAttendee{Name: a.Name, Email: a.Email})
	}
	summary := et.Name
	if len(attendees) > 0 && attendees[0].Name != "" {
		summary = fmt.Sprintf("%s — %s", et.Name, attendees[0].Name)
	}
	createConf := ""
	if et.LocationType == "google_meet" && conn.Provider == ProviderGoogle {
		createConf = "google_meet"
	} else if et.LocationType == "teams" && conn.Provider == ProviderMicrosoft {
		createConf = "teams"
	}
	created, err := p.CreateEvent(ctx, accessToken, cal.ExternalID, EventInput{
		Summary:          summary,
		Description:      b.Notes,
		Location:         et.LocationValue,
		StartUTC:         time.Unix(b.StartUTC, 0).UTC(),
		EndUTC:           time.Unix(b.EndUTC, 0).UTC(),
		Attendees:        attendees,
		ExternalRef:      b.ID,
		CreateConference: createConf,
	})
	if err != nil {
		return err
	}
	b.ExternalEventID = created.ExternalID
	b.ExternalCalendarID = cal.ExternalID
	b.MeetingURL = created.MeetingURL
	return s.store.SetBookingExternalEvent(ctx, b.ID, created.ExternalID, cal.ExternalID, created.MeetingURL)
}

// UpdateBookingEvent updates the provider event when a booking is rescheduled.
func (s *Service) UpdateBookingEvent(ctx context.Context, b *store.Booking) error {
	if b.OwnerType != store.OwnerAccount || b.ExternalEventID == "" || b.ExternalCalendarID == "" {
		return nil
	}
	conn, cal, p, err := s.findCalendarTarget(ctx, b.OwnerID, b.ExternalCalendarID)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	return p.UpdateEvent(ctx, accessToken, cal.ExternalID, b.ExternalEventID, time.Unix(b.StartUTC, 0).UTC(), time.Unix(b.EndUTC, 0).UTC())
}

// DeleteBookingEvent removes the provider event when a booking is cancelled or declined.
func (s *Service) DeleteBookingEvent(ctx context.Context, b *store.Booking) error {
	if b.OwnerType != store.OwnerAccount || b.ExternalEventID == "" || b.ExternalCalendarID == "" {
		return nil
	}
	conn, cal, p, err := s.findCalendarTarget(ctx, b.OwnerID, b.ExternalCalendarID)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	return p.DeleteEvent(ctx, accessToken, cal.ExternalID, b.ExternalEventID)
}

type ReconcileResult struct {
	Checked   int `json:"checked"`
	Moved     int `json:"moved"`
	Cancelled int `json:"cancelled"`
}

// ReconcileCalendar inspects ONLY active future VisiCal bookings on `cal` so that
// if the host moves or deletes the event in Google Calendar or Outlook, the booking follows.
func (s *Service) ReconcileCalendar(ctx context.Context, conn *store.Connection, cal *store.Calendar) (ReconcileResult, error) {
	var res ReconcileResult
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return res, err
	}
	bookings, err := s.store.ListFutureExternalBookings(ctx, conn.AccountID, cal.ExternalID, s.cfg.Now().Unix())
	if err != nil {
		return res, err
	}
	if len(bookings) == 0 {
		return res, nil
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return res, err
	}

	actor := store.Actor{Type: "system", ID: "calendar_sync:" + conn.Provider, AccountID: conn.AccountID}
	for _, b := range bookings {
		res.Checked++
		remote, err := p.GetEvent(ctx, accessToken, cal.ExternalID, b.ExternalEventID)
		if err != nil {
			continue
		}
		if remote.Cancelled || remote.NotFound {
			updated, err := s.store.UpdateBookingStatus(ctx, b.ID, store.BookingCancelled, actor)
			if err == nil {
				res.Cancelled++
				if s.cfg.OnBookingChanged != nil {
					s.cfg.OnBookingChanged(ctx, "booking.cancelled", updated)
				}
			}
			continue
		}
		if remote.StartUTC != b.StartUTC || remote.EndUTC != b.EndUTC {
			updated, err := s.store.SyncBookingTimesFromCalendar(ctx, b.ID, remote.StartUTC, remote.EndUTC, actor)
			if err == nil {
				res.Moved++
				if s.cfg.OnBookingChanged != nil {
					s.cfg.OnBookingChanged(ctx, "booking.rescheduled", updated)
				}
			}
		}
	}
	return res, nil
}

// ReconcileConnection syncs the calendar list and reconciles all watched VisiCal bookings on the connection.
func (s *Service) ReconcileConnection(ctx context.Context, connectionID string) (ReconcileResult, error) {
	var total ReconcileResult
	conn, err := s.store.GetConnectionByID(ctx, connectionID)
	if err != nil {
		return total, err
	}
	_ = s.SyncCalendars(ctx, conn)
	conn, err = s.store.GetConnectionByID(ctx, connectionID)
	if err != nil {
		return total, err
	}
	for i := range conn.Calendars {
		cal := &conn.Calendars[i]
		r, err := s.ReconcileCalendar(ctx, conn, cal)
		if err != nil {
			log.Printf("reconcile calendar %s: %v", cal.ID, err)
			continue
		}
		total.Checked += r.Checked
		total.Moved += r.Moved
		total.Cancelled += r.Cancelled
	}
	return total, nil
}

// HandleWebhookChannel verifies a provider push notification and reconciles the matching calendar.
func (s *Service) HandleWebhookChannel(ctx context.Context, channelID, channelToken string) (ReconcileResult, error) {
	cal, err := s.store.GetCalendarByWebhookChannel(ctx, channelID)
	if err != nil {
		return ReconcileResult{}, store.ErrNotFound
	}
	if !s.VerifyChannelToken(cal.ID, channelToken) {
		return ReconcileResult{}, errors.New("invalid webhook channel token")
	}
	conn, err := s.store.GetConnectionByID(ctx, cal.ConnectionID)
	if err != nil {
		return ReconcileResult{}, err
	}
	return s.ReconcileCalendar(ctx, conn, cal)
}

// ReconcileAll runs fallback polling and watch channel renewal across all active connections.
func (s *Service) ReconcileAll(ctx context.Context) (ReconcileResult, error) {
	var total ReconcileResult
	conns, err := s.store.ListAllActiveConnections(ctx)
	if err != nil {
		return total, err
	}
	for i := range conns {
		conn := &conns[i]
		for j := range conn.Calendars {
			cal := &conn.Calendars[j]
			if cal.WriteBookings && strings.HasPrefix(s.cfg.PublicURL, "https://") {
				_ = s.EnsureWatch(ctx, conn, cal)
			}
			r, err := s.ReconcileCalendar(ctx, conn, cal)
			if err != nil {
				log.Printf("poll reconcile calendar %s: %v", cal.ID, err)
				continue
			}
			total.Checked += r.Checked
			total.Moved += r.Moved
			total.Cancelled += r.Cancelled
		}
	}
	return total, nil
}
