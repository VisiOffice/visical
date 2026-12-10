package calendar_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/calendar"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/store"
)

func setupAccount(t *testing.T) (store.Store, *store.Account, *store.EventType) {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	acc := &store.Account{
		Issuer:   "local",
		Subject:  "owner",
		Slug:     "robert",
		Email:    "robert@example.com",
		Name:     "Robert",
		Timezone: "UTC",
		IsOwner:  true,
	}
	if err := st.CreateAccount(ctx, acc); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	actor := store.Actor{Type: "host", ID: acc.ID, AccountID: acc.ID}
	sch := &store.Schedule{
		OwnerType: store.OwnerAccount,
		OwnerID:   acc.ID,
		Name:      "Work",
		Timezone:  "UTC",
		IsDefault: true,
		Weekly:    []core.WeeklyWindow{{Weekday: 3, StartMin: 9 * 60, EndMin: 17 * 60}},
	}
	_ = st.CreateSchedule(ctx, sch, actor)
	et := &store.EventType{
		OwnerType:   store.OwnerAccount,
		OwnerID:     acc.ID,
		ScheduleID:  sch.ID,
		Slug:        "30min",
		Name:        "30 Min Chat",
		DurationMin: 30,
		Active:      true,
	}
	_ = st.CreateEventType(ctx, et, actor)
	return st, acc, et
}

func TestGoogleCalendarLifecycleSecondaryRefreshAndReconcile(t *testing.T) {
	ctx := context.Background()
	st, acc, et := setupAccount(t)
	box, _ := crypto.NewRandomBox()

	var mu sync.Mutex
	failSecondary := false
	refreshCount := 0
	createdEventStart := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	createdEventEnd := createdEventStart.Add(30 * time.Minute)
	createdEventStatus := "confirmed"
	var lastAccessToken string

	googleMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.FormValue("grant_type") == "refresh_token" {
				refreshCount++
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "goog_access_refreshed",
					"expires_in":   3600,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "goog_access_initial",
				"refresh_token": "goog_refresh_secret",
				"expires_in":    1800, // valid for 30m; advancing clock +1h triggers refresh!
			})
		case r.URL.Path == "/oauth2/v2/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"email": "robert@gmail.com"})
		case r.URL.Path == "/calendar/v3/users/me/calendarList":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "primary", "summary": "Primary", "primary": true, "accessRole": "owner"},
					{"id": "secondary@group.calendar.google.com", "summary": "Family", "primary": false, "accessRole": "reader"},
				},
			})
		case r.URL.Path == "/calendar/v3/freeBusy":
			lastAccessToken = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			secEntry := map[string]any{
				"busy": []map[string]string{
					{"start": "2026-12-16T10:00:00Z", "end": "2026-12-16T11:00:00Z"},
				},
			}
			if failSecondary {
				secEntry = map[string]any{
					"errors": []map[string]string{{"domain": "global", "reason": "notFound"}},
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"primary": map[string]any{
						"busy": []map[string]string{
							{"start": "2026-12-16T09:00:00Z", "end": "2026-12-16T09:30:00Z"},
						},
					},
					"secondary@group.calendar.google.com": secEntry,
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events"):
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "gev_123"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events/gev_123"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "gev_123",
				"status": createdEventStatus,
				"start":  map[string]string{"dateTime": createdEventStart.Format(time.RFC3339)},
				"end":    map[string]string{"dateTime": createdEventEnd.Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer googleMock.Close()

	var changeEvents []string
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	svc := calendar.NewService(
		st,
		box,
		calendar.ServiceConfig{
			PublicURL: "http://localhost:8080",
			Now:       func() time.Time { return now },
			OnBookingChanged: func(_ context.Context, ev string, _ *store.Booking) {
				changeEvents = append(changeEvents, ev)
			},
		},
		calendar.NewGoogleProvider(calendar.GoogleConfig{
			ClientID:     "gid",
			ClientSecret: "gsec",
			AuthBaseURL:  googleMock.URL + "/auth",
			TokenURL:     googleMock.URL + "/token",
			APIBaseURL:   googleMock.URL,
			Now:          func() time.Time { return now },
		}),
	)

	// 1. OAuth connect + verify tokens encrypted at rest & hidden from JSON.
	authURL, state, err := svc.StartConnect(acc.ID, calendar.ProviderGoogle)
	if err != nil || !strings.Contains(authURL, "access_type=offline") {
		t.Fatalf("StartConnect: %v (%s)", err, authURL)
	}
	conn, err := svc.FinishConnect(ctx, calendar.ProviderGoogle, "code123", state)
	if err != nil {
		t.Fatalf("FinishConnect: %v", err)
	}
	if strings.Contains(conn.EncryptedTokens, "goog_refresh_secret") {
		t.Fatalf("refresh token stored in plaintext!")
	}
	rawJSON, _ := json.Marshal(conn)
	if strings.Contains(string(rawJSON), "EncryptedTokens") || strings.Contains(string(rawJSON), "v1:") {
		t.Fatalf("encrypted tokens leaked into JSON serialization: %s", rawJSON)
	}
	if len(conn.Calendars) != 2 {
		t.Fatalf("expected 2 discovered calendars, got %d", len(conn.Calendars))
	}

	// Enable conflict checking on the secondary calendar.
	var secCal store.Calendar
	for _, c := range conn.Calendars {
		if c.ExternalID == "secondary@group.calendar.google.com" {
			secCal = c
		}
	}
	_, err = st.UpdateCalendarSettings(ctx, secCal.ID, acc.ID, true, false, store.Actor{Type: "host", ID: acc.ID, AccountID: acc.ID})
	if err != nil {
		t.Fatalf("UpdateCalendarSettings: %v", err)
	}

	// 2. Advance clock past token expiry -> FetchBusy auto-refreshes token and returns busy from BOTH primary and secondary calendars!
	now = now.Add(time.Hour)
	busy, err := svc.FetchBusy(ctx, acc.ID, time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("FetchBusy: %v", err)
	}
	if refreshCount != 1 || lastAccessToken != "goog_access_refreshed" {
		t.Fatalf("expected auto token refresh (count=%d, tok=%q)", refreshCount, lastAccessToken)
	}
	if len(busy) != 2 {
		t.Fatalf("expected 2 busy intervals (primary + secondary), got %d", len(busy))
	}

	// 3. Fail-closed on Google per-calendar freeBusy error (Cal.com #23391).
	mu.Lock()
	failSecondary = true
	mu.Unlock()
	if _, err := svc.FetchBusy(ctx, acc.ID, time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Fatalf("expected FetchBusy to fail closed when secondary calendar has freeBusy error")
	}
	mu.Lock()
	failSecondary = false
	mu.Unlock()

	// 4. WriteBooking -> host moves event -> ReconcileCalendar updates booking; host deletes -> cancels booking!
	b := &store.Booking{
		EventTypeID:     et.ID,
		OwnerType:       store.OwnerAccount,
		OwnerID:         acc.ID,
		StartUTC:        createdEventStart.Unix(),
		EndUTC:          createdEventEnd.Unix(),
		HostTimezone:    "UTC",
		InviteeTimezone: "UTC",
		Status:          store.BookingConfirmed,
	}
	if err := st.CreateBookingAtomic(ctx, b, []store.Attendee{{Name: "Alice", Email: "alice@example.com"}}, 0, 0, now.Unix(), nil, store.Actor{Type: "invitee", AccountID: acc.ID}); err != nil {
		t.Fatalf("CreateBookingAtomic: %v", err)
	}
	if err := svc.WriteBooking(ctx, acc.ID, et, b); err != nil {
		t.Fatalf("WriteBooking: %v", err)
	}
	if b.ExternalEventID != "gev_123" {
		t.Fatalf("expected external_event_id gev_123, got %q", b.ExternalEventID)
	}

	// Host moves the meeting +1 hour in Google Calendar.
	mu.Lock()
	createdEventStart = createdEventStart.Add(time.Hour)
	createdEventEnd = createdEventEnd.Add(time.Hour)
	mu.Unlock()

	res, err := svc.ReconcileConnection(ctx, conn.ID)
	if err != nil || res.Moved != 1 {
		t.Fatalf("expected 1 moved booking, got res=%+v err=%v", res, err)
	}
	reloaded, _ := st.GetBookingByID(ctx, b.ID)
	if reloaded.StartUTC != createdEventStart.Unix() {
		t.Fatalf("booking did not follow host move: got %d want %d", reloaded.StartUTC, createdEventStart.Unix())
	}

	// Host deletes/cancels the event in Google Calendar.
	mu.Lock()
	createdEventStatus = "cancelled"
	mu.Unlock()

	res, err = svc.ReconcileConnection(ctx, conn.ID)
	if err != nil || res.Cancelled != 1 {
		t.Fatalf("expected 1 cancelled booking, got res=%+v err=%v", res, err)
	}
	reloaded, _ = st.GetBookingByID(ctx, b.ID)
	if reloaded.Status != store.BookingCancelled {
		t.Fatalf("expected booking to be cancelled after host delete, got %q", reloaded.Status)
	}
	if len(changeEvents) != 2 || changeEvents[0] != "booking.rescheduled" || changeEvents[1] != "booking.cancelled" {
		t.Fatalf("unexpected change events: %+v", changeEvents)
	}
}

func TestMicrosoftGraphFirstClassSecondaryCalendarsAndSync(t *testing.T) {
	ctx := context.Background()
	st, acc, et := setupAccount(t)
	box, _ := crypto.NewRandomBox()

	var mu sync.Mutex
	msEventStart := "2026-12-16T14:00:00.0000000"
	msEventEnd := "2026-12-16T14:30:00.0000000"
	msDeleted := false
	patched := false
	deletedViaAPI := false

	msMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "ms_access_1",
				"refresh_token": "ms_refresh_1",
				"expires_in":    3600,
			})
		case r.URL.Path == "/v1.0/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"mail":              "robert@contoso.com",
				"userPrincipalName": "robert@contoso.com",
			})
		case r.URL.Path == "/v1.0/me/calendars":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "ms_cal_primary", "name": "Calendar", "isDefaultCalendar": true, "canEdit": true},
					{"id": "ms_cal_secondary", "name": "Project Syncs", "isDefaultCalendar": false, "canEdit": true},
				},
			})
		case r.URL.Path == "/v1.0/me/calendars/ms_cal_primary/calendarView":
			if r.Header.Get("Prefer") != `outlook.timezone="UTC"` {
				t.Errorf("expected Prefer outlook.timezone=UTC header")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					// Busy event with non-Z Graph timestamp
					{"id": "e1", "showAs": "busy", "isCancelled": false, "start": map[string]string{"dateTime": "2026-12-16T09:00:00.0000000"}, "end": map[string]string{"dateTime": "2026-12-16T10:00:00.0000000"}},
					// Free event -> MUST NOT block!
					{"id": "e2", "showAs": "free", "isCancelled": false, "start": map[string]string{"dateTime": "2026-12-16T11:00:00.0000000"}, "end": map[string]string{"dateTime": "2026-12-16T12:00:00.0000000"}},
					// Cancelled event -> MUST NOT block!
					{"id": "e3", "showAs": "busy", "isCancelled": true, "start": map[string]string{"dateTime": "2026-12-16T12:00:00.0000000"}, "end": map[string]string{"dateTime": "2026-12-16T13:00:00.0000000"}},
				},
			})
		case r.URL.Path == "/v1.0/me/calendars/ms_cal_secondary/calendarView":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "e4", "showAs": "oof", "isCancelled": false, "start": map[string]string{"dateTime": "2026-12-16T15:00:00.0000000"}, "end": map[string]string{"dateTime": "2026-12-16T16:00:00.0000000"}},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/calendars/ms_cal_primary/events":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "msev_99"})
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/calendars/ms_cal_primary/events/msev_99":
			patched = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.0/me/calendars/ms_cal_primary/events/msev_99":
			deletedViaAPI = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/calendars/ms_cal_primary/events/msev_99":
			if msDeleted {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msev_99",
				"isCancelled": false,
				"start":       map[string]string{"dateTime": msEventStart},
				"end":         map[string]string{"dateTime": msEventEnd},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer msMock.Close()

	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	svc := calendar.NewService(
		st,
		box,
		calendar.ServiceConfig{
			PublicURL: "http://localhost:8080",
			Now:       func() time.Time { return now },
		},
		calendar.NewMicrosoftProvider(calendar.MicrosoftConfig{
			ClientID:     "msid",
			ClientSecret: "mssec",
			AuthBaseURL:  msMock.URL + "/authorize",
			TokenURL:     msMock.URL + "/token",
			GraphBaseURL: msMock.URL + "/v1.0",
		}),
	)

	_, state, err := svc.StartConnect(acc.ID, calendar.ProviderMicrosoft)
	if err != nil {
		t.Fatalf("StartConnect MS: %v", err)
	}
	conn, err := svc.FinishConnect(ctx, calendar.ProviderMicrosoft, "mscode", state)
	if err != nil {
		t.Fatalf("FinishConnect MS: %v", err)
	}
	if conn.ProviderEmail != "robert@contoso.com" || len(conn.Calendars) != 2 {
		t.Fatalf("unexpected MS connection: %+v", conn)
	}

	// Enable secondary Outlook calendar for conflict checking!
	for _, c := range conn.Calendars {
		if c.ExternalID == "ms_cal_secondary" {
			_, _ = st.UpdateCalendarSettings(ctx, c.ID, acc.ID, true, false, store.Actor{Type: "host", ID: acc.ID, AccountID: acc.ID})
		}
	}

	busy, err := svc.FetchBusy(ctx, acc.ID, time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("FetchBusy MS: %v", err)
	}
	// Should include e1 (primary busy) and e4 (secondary oof), excluding e2 (free) and e3 (cancelled).
	if len(busy) != 2 {
		t.Fatalf("expected 2 MS busy blocks across primary+secondary, got %d: %+v", len(busy), busy)
	}

	// Write -> Update -> Reconcile host move -> Reconcile host delete -> Delete API.
	startUTC := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	b := &store.Booking{
		EventTypeID:     et.ID,
		OwnerType:       store.OwnerAccount,
		OwnerID:         acc.ID,
		StartUTC:        startUTC.Unix(),
		EndUTC:          startUTC.Add(30 * time.Minute).Unix(),
		HostTimezone:    "UTC",
		InviteeTimezone: "UTC",
		Status:          store.BookingConfirmed,
	}
	_ = st.CreateBookingAtomic(ctx, b, []store.Attendee{{Name: "Sam", Email: "sam@example.com"}}, 0, 0, now.Unix(), nil, store.Actor{Type: "invitee", AccountID: acc.ID})
	if err := svc.WriteBooking(ctx, acc.ID, et, b); err != nil {
		t.Fatalf("WriteBooking MS: %v", err)
	}
	if err := svc.UpdateBookingEvent(ctx, b); err != nil || !patched {
		t.Fatalf("UpdateBookingEvent MS failed: err=%v patched=%v", err, patched)
	}

	// Host moves event in Outlook to 16:00-16:30 UTC.
	mu.Lock()
	msEventStart = "2026-12-16T16:00:00.0000000"
	msEventEnd = "2026-12-16T16:30:00.0000000"
	mu.Unlock()
	res, err := svc.ReconcileConnection(ctx, conn.ID)
	if err != nil || res.Moved != 1 {
		t.Fatalf("expected MS reconcile moved=1, got %+v err=%v", res, err)
	}

	// Host deletes event in Outlook -> 404 -> VisiCal booking cancelled.
	mu.Lock()
	msDeleted = true
	mu.Unlock()
	res, err = svc.ReconcileConnection(ctx, conn.ID)
	if err != nil || res.Cancelled != 1 {
		t.Fatalf("expected MS reconcile cancelled=1, got %+v err=%v", res, err)
	}
	if err := svc.DeleteBookingEvent(ctx, b); err != nil || !deletedViaAPI {
		t.Fatalf("DeleteBookingEvent MS failed: err=%v deleted=%v", err, deletedViaAPI)
	}
}

func TestAutoGeneratedConferenceLinks(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	box, _ := crypto.NewRandomBox()

	acc := &store.Account{
		Issuer: "local", Subject: "owner", Slug: "robert",
		Email: "robert@example.com", Name: "Robert", Timezone: "UTC", IsOwner: true,
	}
	_ = st.CreateAccount(ctx, acc)
	actor := store.Actor{Type: "host", ID: acc.ID, AccountID: acc.ID}
	sch := &store.Schedule{
		OwnerType: store.OwnerAccount, OwnerID: acc.ID, Name: "Work", Timezone: "UTC", IsDefault: true,
		Weekly: []core.WeeklyWindow{{Weekday: 3, StartMin: 540, EndMin: 1020}},
	}
	_ = st.CreateSchedule(ctx, sch, actor)

	// 1. Google Meet auto-generation
	var gotConfVersion string
	var gotConfPayload bool
	googleMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gtok", "refresh_token": "gref", "expires_in": 3600})
		case r.URL.Path == "/oauth2/v2/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"email": "robert@gmail.com"})
		case r.URL.Path == "/calendar/v3/users/me/calendarList":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "primary", "summary": "Primary", "primary": true, "accessRole": "owner"}}})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/events"):
			gotConfVersion = r.URL.Query().Get("conferenceDataVersion")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, gotConfPayload = body["conferenceData"]
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "gev_meet_1", "hangoutLink": "https://meet.google.com/abc-defg-hij"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer googleMock.Close()

	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	svcG := calendar.NewService(st, box, calendar.ServiceConfig{PublicURL: "http://localhost:8080", Now: func() time.Time { return now }},
		calendar.NewGoogleProvider(calendar.GoogleConfig{
			ClientID: "cid", ClientSecret: "csec",
			AuthBaseURL: googleMock.URL + "/auth", TokenURL: googleMock.URL + "/token", APIBaseURL: googleMock.URL,
		}),
	)
	_, stateG, _ := svcG.StartConnect(acc.ID, calendar.ProviderGoogle)
	if _, err := svcG.FinishConnect(ctx, calendar.ProviderGoogle, "code", stateG); err != nil {
		t.Fatalf("FinishConnect Google: %v", err)
	}
	etMeet := &store.EventType{
		OwnerType: store.OwnerAccount, OwnerID: acc.ID, ScheduleID: sch.ID,
		Slug: "meet30", Name: "Meet Call", DurationMin: 30, LocationType: "google_meet", LocationValue: "Google Meet", Active: true,
	}
	_ = st.CreateEventType(ctx, etMeet, actor)
	bMeet := &store.Booking{
		EventTypeID: etMeet.ID, OwnerType: store.OwnerAccount, OwnerID: acc.ID,
		StartUTC: now.Add(2 * time.Hour).Unix(), EndUTC: now.Add(150 * time.Minute).Unix(),
		HostTimezone: "UTC", InviteeTimezone: "UTC", Status: store.BookingConfirmed,
	}
	_ = st.CreateBookingAtomic(ctx, bMeet, []store.Attendee{{Name: "Alice", Email: "alice@example.com"}}, 0, 0, now.Unix(), nil, actor)
	if err := svcG.WriteBooking(ctx, acc.ID, etMeet, bMeet); err != nil {
		t.Fatalf("WriteBooking Meet: %v", err)
	}
	if gotConfVersion != "1" || !gotConfPayload || bMeet.MeetingURL != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("expected Google Meet link, got ver=%q payload=%v url=%q", gotConfVersion, gotConfPayload, bMeet.MeetingURL)
	}
	reloaded, _ := st.GetBookingByID(ctx, bMeet.ID)
	if reloaded.MeetingURL != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("expected persisted meeting_url, got %q", reloaded.MeetingURL)
	}

	// 2. Microsoft Teams auto-generation
	var gotOnlineMeeting bool
	msMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "mstok", "refresh_token": "msref", "expires_in": 3600})
		case r.URL.Path == "/v1.0/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"mail": "robert@contoso.com"})
		case r.URL.Path == "/v1.0/me/calendars":
			_ = json.NewEncoder(w).Encode(map[string]any{"value": []map[string]any{{"id": "ms_primary", "name": "Calendar", "isDefaultCalendar": true, "canEdit": true}}})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/events"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotOnlineMeeting, _ = body["isOnlineMeeting"].(bool)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            "msev_teams_1",
				"onlineMeeting": map[string]any{"joinUrl": "https://teams.microsoft.com/l/meetup-join/xyz"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer msMock.Close()

	acc2 := &store.Account{
		Issuer: "local", Subject: "owner2", Slug: "robert2",
		Email: "robert2@contoso.com", Name: "Robert 2", Timezone: "UTC", IsOwner: false,
	}
	_ = st.CreateAccount(ctx, acc2)
	actor2 := store.Actor{Type: "host", ID: acc2.ID, AccountID: acc2.ID}
	sch2 := &store.Schedule{
		OwnerType: store.OwnerAccount, OwnerID: acc2.ID, Name: "Work", Timezone: "UTC", IsDefault: true,
		Weekly: []core.WeeklyWindow{{Weekday: 3, StartMin: 540, EndMin: 1020}},
	}
	_ = st.CreateSchedule(ctx, sch2, actor2)
	svcM := calendar.NewService(st, box, calendar.ServiceConfig{PublicURL: "http://localhost:8080", Now: func() time.Time { return now }},
		calendar.NewMicrosoftProvider(calendar.MicrosoftConfig{
			ClientID: "msid", ClientSecret: "mssec",
			AuthBaseURL: msMock.URL + "/auth", TokenURL: msMock.URL + "/token", GraphBaseURL: msMock.URL + "/v1.0",
		}),
	)
	_, stateM, _ := svcM.StartConnect(acc2.ID, calendar.ProviderMicrosoft)
	if _, err := svcM.FinishConnect(ctx, calendar.ProviderMicrosoft, "code", stateM); err != nil {
		t.Fatalf("FinishConnect MS: %v", err)
	}
	etTeams := &store.EventType{
		OwnerType: store.OwnerAccount, OwnerID: acc2.ID, ScheduleID: sch2.ID,
		Slug: "teams30", Name: "Teams Call", DurationMin: 30, LocationType: "teams", LocationValue: "Microsoft Teams", Active: true,
	}
	_ = st.CreateEventType(ctx, etTeams, actor2)
	bTeams := &store.Booking{
		EventTypeID: etTeams.ID, OwnerType: store.OwnerAccount, OwnerID: acc2.ID,
		StartUTC: now.Add(2 * time.Hour).Unix(), EndUTC: now.Add(150 * time.Minute).Unix(),
		HostTimezone: "UTC", InviteeTimezone: "UTC", Status: store.BookingConfirmed,
	}
	_ = st.CreateBookingAtomic(ctx, bTeams, []store.Attendee{{Name: "Bob", Email: "bob@example.com"}}, 0, 0, now.Unix(), nil, actor2)
	if err := svcM.WriteBooking(ctx, acc2.ID, etTeams, bTeams); err != nil {
		t.Fatalf("WriteBooking Teams: %v", err)
	}
	if !gotOnlineMeeting || bTeams.MeetingURL != "https://teams.microsoft.com/l/meetup-join/xyz" {
		t.Fatalf("expected Teams joinUrl, got online=%v url=%q", gotOnlineMeeting, bTeams.MeetingURL)
	}
}
