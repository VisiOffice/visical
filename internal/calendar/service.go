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
		if cal.CheckConflicts || cal.WriteBookings {
			_, _ = s.SyncCalendarEvents(ctx, conn, cal)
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
	Checked      int `json:"checked"`
	Moved        int `json:"moved"`
	Cancelled    int `json:"cancelled"`
	EventsSynced int `json:"events_synced"`
}

// SyncCalendarEvents runs incremental two-way event sync (syncToken / deltaLink) for `cal`,
// caching all events in calendar_events. Automatically resets and re-syncs if the provider returns 410 Gone.
func (s *Service) SyncCalendarEvents(ctx context.Context, conn *store.Connection, cal *store.Calendar) (int, error) {
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return 0, err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return 0, err
	}

	now := s.cfg.Now().UTC()
	winStart := now.Add(-30 * 24 * time.Hour)
	winEnd := now.Add(180 * 24 * time.Hour)

	res, err := p.SyncEvents(ctx, accessToken, cal.ExternalID, cal.SyncToken, conn.ProviderEmail, winStart, winEnd)
	if err != nil {
		return 0, err
	}
	if res.ResetRequired {
		_ = s.store.DeleteSyncedEventsForCalendar(ctx, conn.AccountID, conn.Provider, cal.ID)
		cal.SyncToken = ""
		_ = s.store.UpdateCalendarSyncState(ctx, cal.ID, "", cal.WebhookChannelID, cal.WebhookExpiresAt)
		res, err = p.SyncEvents(ctx, accessToken, cal.ExternalID, "", conn.ProviderEmail, winStart, winEnd)
		if err != nil {
			return 0, err
		}
	}

	applied := 0
	for _, sev := range res.Events {
		if sev.Deleted {
			// If a single recurring occurrence was cancelled in Google, append its original start
			// timestamp to the master series' ExDates so the cancelled instance is never shown again.
			if sev.RecurrenceID != "" {
				if at := strings.LastIndexByte(sev.RecurrenceID, '@'); at > 0 {
					masterExtID := sev.RecurrenceID[:at]
					var origStart int64
					if _, scanErr := fmt.Sscanf(sev.RecurrenceID[at+1:], "%d", &origStart); scanErr == nil && origStart > 0 {
						if calEvents, lErr := s.store.ListCalendarEventsByCalendar(ctx, cal.ID); lErr == nil {
							for i := range calEvents {
								if calEvents[i].ExternalEventID == masterExtID {
									dup := false
									for _, ex := range calEvents[i].ExDates {
										if ex == origStart {
											dup = true
											break
										}
									}
									if !dup {
										calEvents[i].ExDates = append(calEvents[i].ExDates, origStart)
										_ = s.store.UpsertSyncedCalendarEvent(ctx, &calEvents[i])
									}
									break
								}
							}
						}
					}
				}
			}
			_ = s.store.DeleteSyncedCalendarEventByExternalID(ctx, conn.AccountID, conn.Provider, cal.ID, sev.ExternalID)
			applied++
			continue
		}
		ce := &store.CalendarEvent{
			AccountID:       conn.AccountID,
			CalendarSource:  conn.Provider,
			CalendarID:      cal.ID,
			ExternalEventID: sev.ExternalID,
			ETag:            sev.ETag,
			Title:           sev.Title,
			Description:     sev.Description,
			Location:        sev.Location,
			MeetingURL:      sev.MeetingURL,
			StartUTC:        sev.StartUTC,
			EndUTC:          sev.EndUTC,
			AllDay:          sev.AllDay,
			Timezone:        sev.Timezone,
			RRule:           sev.RRule,
			ExDates:         sev.ExDates,
			RecurrenceID:    sev.RecurrenceID,
			Status:          sev.Status,
			Busy:            sev.Busy,
			OrganizerName:   sev.OrganizerName,
			OrganizerEmail:  sev.OrganizerEmail,
			Attendees:       sev.Attendees,
			RSVPStatus:      sev.RSVPStatus,
		}
		if err := s.store.UpsertSyncedCalendarEvent(ctx, ce); err == nil {
			applied++
		}
	}

	if res.NextSyncToken != "" && res.NextSyncToken != cal.SyncToken {
		cal.SyncToken = res.NextSyncToken
		_ = s.store.UpdateCalendarSyncState(ctx, cal.ID, cal.SyncToken, cal.WebhookChannelID, cal.WebhookExpiresAt)
	}
	return applied, nil
}

// CreateExternalEvent writes a new event to a connected Google/Microsoft calendar and caches it locally.
func (s *Service) CreateExternalEvent(ctx context.Context, accountID, calendarRowID string, ev *store.CalendarEvent) error {
	return s.CreateExternalEventWithConference(ctx, accountID, calendarRowID, ev, "")
}

// CreateExternalEventWithConference writes a new event to a connected Google/Microsoft calendar
// with an optional conferencing request ("google_meet" or "teams") and caches it locally.
func (s *Service) CreateExternalEventWithConference(ctx context.Context, accountID, calendarRowID string, ev *store.CalendarEvent, createConference string) error {
	cal, err := s.store.GetCalendarByID(ctx, calendarRowID)
	if err != nil {
		return err
	}
	conn, err := s.store.GetConnectionByID(ctx, cal.ConnectionID)
	if err != nil || conn.AccountID != accountID {
		return store.ErrNotFound
	}
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	atts := make([]EventAttendee, 0, len(ev.Attendees))
	for _, a := range ev.Attendees {
		atts = append(atts, EventAttendee{Name: a.Name, Email: a.Email})
	}
	created, err := p.CreateEvent(ctx, accessToken, cal.ExternalID, EventInput{
		Summary:          ev.Title,
		Description:      ev.Description,
		Location:         ev.Location,
		StartUTC:         time.Unix(ev.StartUTC, 0).UTC(),
		EndUTC:           time.Unix(ev.EndUTC, 0).UTC(),
		AllDay:           ev.AllDay,
		Timezone:         ev.Timezone,
		RRule:            ev.RRule,
		Busy:             ev.Busy,
		Attendees:        atts,
		CreateConference: createConference,
	})
	if err != nil {
		return err
	}
	ev.CalendarSource = conn.Provider
	ev.CalendarID = cal.ID
	ev.ExternalEventID = created.ExternalID
	if created.MeetingURL != "" {
		ev.MeetingURL = created.MeetingURL
	}
	return s.store.UpsertSyncedCalendarEvent(ctx, ev)
}

// UpdateExternalEvent writes edits (title, time, drag-move, resize, location, attendees) back to Google/Microsoft.
func (s *Service) UpdateExternalEvent(ctx context.Context, accountID string, ev *store.CalendarEvent, patch FullEventPatch) error {
	if ev.CalendarSource == "native" || ev.ExternalEventID == "" {
		return nil
	}
	cal, err := s.store.GetCalendarByID(ctx, ev.CalendarID)
	if err != nil {
		return err
	}
	conn, err := s.store.GetConnectionByID(ctx, cal.ConnectionID)
	if err != nil || conn.AccountID != accountID {
		return store.ErrNotFound
	}
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	return p.PatchEvent(ctx, accessToken, cal.ExternalID, ev.ExternalEventID, patch)
}

// DeleteExternalEvent deletes a synced event on Google/Microsoft.
func (s *Service) DeleteExternalEvent(ctx context.Context, accountID string, ev *store.CalendarEvent) error {
	if ev.CalendarSource == "native" || ev.ExternalEventID == "" {
		return nil
	}
	cal, err := s.store.GetCalendarByID(ctx, ev.CalendarID)
	if err != nil {
		return err
	}
	conn, err := s.store.GetConnectionByID(ctx, cal.ConnectionID)
	if err != nil || conn.AccountID != accountID {
		return store.ErrNotFound
	}
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	return p.DeleteEvent(ctx, accessToken, cal.ExternalID, ev.ExternalEventID)
}

// RSVPExternalEvent sends an RSVP (accepted/tentative/declined) back to Google/Microsoft.
func (s *Service) RSVPExternalEvent(ctx context.Context, accountID string, ev *store.CalendarEvent, rsvpStatus string) error {
	if ev.CalendarSource == "native" || ev.ExternalEventID == "" {
		return nil
	}
	cal, err := s.store.GetCalendarByID(ctx, ev.CalendarID)
	if err != nil {
		return err
	}
	conn, err := s.store.GetConnectionByID(ctx, cal.ConnectionID)
	if err != nil || conn.AccountID != accountID {
		return store.ErrNotFound
	}
	p, err := s.Provider(conn.Provider)
	if err != nil {
		return err
	}
	accessToken, err := s.accessTokenFor(ctx, conn, p)
	if err != nil {
		return err
	}
	return p.RespondToEvent(ctx, accessToken, cal.ExternalID, ev.ExternalEventID, conn.ProviderEmail, rsvpStatus)
}

// ReconcileCalendar inspects active future VisiCal bookings on `cal` AND runs incremental event sync
// so both booking-follows-event and the unified calendar cache stay live.
func (s *Service) ReconcileCalendar(ctx context.Context, conn *store.Connection, cal *store.Calendar) (ReconcileResult, error) {
	var res ReconcileResult
	if synced, err := s.SyncCalendarEvents(ctx, conn, cal); err == nil {
		res.EventsSynced = synced
	}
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
		total.EventsSynced += r.EventsSynced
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
			total.EventsSynced += r.EventsSynced
		}
	}
	return total, nil
}
