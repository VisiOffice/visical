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
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/store"
)

func TestGoogleIncrementalSync410ResyncAndWriteThrough(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	box, _ := crypto.NewRandomBox()

	acc := &store.Account{
		Issuer: "local", Subject: "owner", Slug: "robert",
		Email: "robert@gmail.com", Name: "Robert", Timezone: "America/Chicago", IsOwner: true,
	}
	_ = st.CreateAccount(ctx, acc)

	var mu sync.Mutex
	stage := 1 // 1=initial, 2=delta(gtok_v1), 3=410 on gtok_v2 -> reset full sync(gtok_v3)
	var patchedTitle string
	var rsvpStatusSent string
	var deletedExtID string

	googleMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		curStage := stage
		mu.Unlock()

		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gtok", "refresh_token": "gref", "expires_in": 3600})
		case r.URL.Path == "/oauth2/v2/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"email": "robert@gmail.com"})
		case r.URL.Path == "/calendar/v3/users/me/calendarList":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "primary", "summary": "Primary", "primary": true, "accessRole": "owner"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/calendar/v3/calendars/primary/events":
			tok := r.URL.Query().Get("syncToken")
			if tok == "gtok_v2" && curStage == 3 {
				w.WriteHeader(http.StatusGone)
				return
			}
			if tok == "gtok_v1" {
				// Delta: delete ev_old, add modified recurring exception
				_ = json.NewEncoder(w).Encode(map[string]any{
					"nextSyncToken": "gtok_v2",
					"items": []map[string]any{
						{"id": "ev_old", "status": "cancelled"},
						{
							"id":                "ev_rec_exc",
							"status":            "confirmed",
							"summary":           "Standup (Moved)",
							"recurringEventId":  "ev_rec_master",
							"originalStartTime": map[string]string{"dateTime": "2026-12-17T15:00:00Z"},
							"start":             map[string]string{"dateTime": "2026-12-17T16:00:00Z", "timeZone": "America/Chicago"},
							"end":               map[string]string{"dateTime": "2026-12-17T16:30:00Z", "timeZone": "America/Chicago"},
						},
					},
				})
				return
			}
			if curStage == 3 && tok == "" {
				// Full resync after 410 Gone
				_ = json.NewEncoder(w).Encode(map[string]any{
					"nextSyncToken": "gtok_v3",
					"items": []map[string]any{
						{
							"id":      "ev_fresh",
							"status":  "confirmed",
							"summary": "Fresh Event After Reset",
							"start":   map[string]string{"dateTime": "2026-12-18T15:00:00Z"},
							"end":     map[string]string{"dateTime": "2026-12-18T16:00:00Z"},
						},
					},
				})
				return
			}
			// Initial full sync (stage 1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"timeZone":      "America/Chicago",
				"nextSyncToken": "gtok_v1",
				"items": []map[string]any{
					{
						"id":          "ev_old",
						"status":      "confirmed",
						"summary":     "Design Review",
						"hangoutLink": "https://meet.google.com/des-ign-rev",
						"start":       map[string]string{"dateTime": "2026-12-16T15:00:00Z"},
						"end":         map[string]string{"dateTime": "2026-12-16T16:00:00Z"},
						"attendees": []map[string]any{
							{"email": "robert@gmail.com", "self": true, "responseStatus": "accepted"},
						},
					},
					{
						"id":         "ev_rec_master",
						"status":     "confirmed",
						"summary":    "Daily Standup",
						"recurrence": []string{"RRULE:FREQ=DAILY;COUNT=5"},
						"start":      map[string]string{"dateTime": "2026-12-16T15:00:00Z", "timeZone": "America/Chicago"},
						"end":        map[string]string{"dateTime": "2026-12-16T15:30:00Z", "timeZone": "America/Chicago"},
					},
					{
						"id":           "ev_allday",
						"status":       "confirmed",
						"summary":      "Company Holiday",
						"transparency": "transparent",
						"start":        map[string]string{"date": "2026-12-25"},
						"end":          map[string]string{"date": "2026-12-26"},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/calendar/v3/calendars/primary/events":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "ev_created_1", "hangoutLink": "https://meet.google.com/new-one"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/calendar/v3/calendars/primary/events/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        "ev_created_1",
				"attendees": []map[string]any{{"email": "robert@gmail.com", "self": true, "responseStatus": "needsAction"}},
			})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/calendar/v3/calendars/primary/events/"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if s, ok := body["summary"].(string); ok {
				patchedTitle = s
			}
			if atts, ok := body["attendees"].([]any); ok {
				for _, raw := range atts {
					m := raw.(map[string]any)
					if m["email"] == "robert@gmail.com" {
						rsvpStatusSent, _ = m["responseStatus"].(string)
					}
				}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "ev_created_1"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/calendar/v3/calendars/primary/events/"):
			mu.Lock()
			deletedExtID = strings.TrimPrefix(r.URL.Path, "/calendar/v3/calendars/primary/events/")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer googleMock.Close()

	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	svc := calendar.NewService(st, box, calendar.ServiceConfig{PublicURL: "http://localhost:8080", Now: func() time.Time { return now }},
		calendar.NewGoogleProvider(calendar.GoogleConfig{
			ClientID: "cid", ClientSecret: "csec",
			AuthBaseURL: googleMock.URL + "/auth", TokenURL: googleMock.URL + "/token", APIBaseURL: googleMock.URL,
		}),
	)

	// 1. Connect triggers initial full event sync -> 3 events cached, syncToken == gtok_v1.
	_, state, _ := svc.StartConnect(acc.ID, calendar.ProviderGoogle)
	conn, err := svc.FinishConnect(ctx, calendar.ProviderGoogle, "code", state)
	if err != nil {
		t.Fatalf("FinishConnect: %v", err)
	}
	cal := &conn.Calendars[0]
	if cal.SyncToken != "gtok_v1" {
		t.Fatalf("expected syncToken gtok_v1 after initial sync, got %q", cal.SyncToken)
	}
	cached, _ := st.ListCalendarEventsByCalendar(ctx, cal.ID)
	if len(cached) != 3 {
		t.Fatalf("expected 3 cached events after initial sync, got %d", len(cached))
	}

	// 2. Incremental sync with gtok_v1 -> removes ev_old, adds ev_rec_exc, advances to gtok_v2.
	mu.Lock()
	stage = 2
	mu.Unlock()
	n, err := svc.SyncCalendarEvents(ctx, conn, cal)
	if err != nil || n != 2 || cal.SyncToken != "gtok_v2" {
		t.Fatalf("incremental sync failed: n=%d tok=%q err=%v", n, cal.SyncToken, err)
	}
	cached, _ = st.ListCalendarEventsByCalendar(ctx, cal.ID)
	foundMoved := false
	for _, ev := range cached {
		if ev.ExternalEventID == "ev_old" {
			t.Fatalf("expected cancelled ev_old to be deleted from cache")
		}
		if ev.ExternalEventID == "ev_rec_exc" && strings.HasPrefix(ev.RecurrenceID, "ev_rec_master@") {
			foundMoved = true
		}
	}
	if !foundMoved {
		t.Fatalf("expected recurring exception ev_rec_exc with master recurrence_id")
	}

	// 3. 410 Gone on gtok_v2 -> automatic reset + full resync to gtok_v3 with only ev_fresh!
	mu.Lock()
	stage = 3
	mu.Unlock()
	if _, err := svc.SyncCalendarEvents(ctx, conn, cal); err != nil {
		t.Fatalf("410 resync failed: %v", err)
	}
	if cal.SyncToken != "gtok_v3" {
		t.Fatalf("expected syncToken gtok_v3 after 410 resync, got %q", cal.SyncToken)
	}
	cached, _ = st.ListCalendarEventsByCalendar(ctx, cal.ID)
	if len(cached) != 1 || cached[0].ExternalEventID != "ev_fresh" {
		t.Fatalf("expected only ev_fresh after 410 reset, got %+v", cached)
	}

	// 4. Write-through create -> patch -> RSVP -> delete
	newEv := &store.CalendarEvent{
		AccountID: acc.ID, Title: "Coffee Chat", StartUTC: now.Add(2 * time.Hour).Unix(), EndUTC: now.Add(3 * time.Hour).Unix(), Timezone: "UTC",
	}
	if err := svc.CreateExternalEvent(ctx, acc.ID, cal.ID, newEv); err != nil {
		t.Fatalf("CreateExternalEvent: %v", err)
	}
	if newEv.ExternalEventID != "ev_created_1" || newEv.MeetingURL != "https://meet.google.com/new-one" {
		t.Fatalf("unexpected created external event: %+v", newEv)
	}
	newTitle := "Coffee Chat Updated"
	if err := svc.UpdateExternalEvent(ctx, acc.ID, newEv, calendar.FullEventPatch{Title: &newTitle}); err != nil {
		t.Fatalf("UpdateExternalEvent: %v", err)
	}
	if err := svc.RSVPExternalEvent(ctx, acc.ID, newEv, "tentative"); err != nil {
		t.Fatalf("RSVPExternalEvent: %v", err)
	}
	if err := svc.DeleteExternalEvent(ctx, acc.ID, newEv); err != nil {
		t.Fatalf("DeleteExternalEvent: %v", err)
	}
	mu.Lock()
	if patchedTitle != "Coffee Chat Updated" || rsvpStatusSent != "tentative" || deletedExtID != "ev_created_1" {
		t.Fatalf("write-through mismatch: title=%q rsvp=%q deleted=%q", patchedTitle, rsvpStatusSent, deletedExtID)
	}
	mu.Unlock()
}

func TestMicrosoftDeltaSync410ResyncAndWriteThrough(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	box, _ := crypto.NewRandomBox()

	acc := &store.Account{
		Issuer: "local", Subject: "owner", Slug: "robert",
		Email: "robert@contoso.com", Name: "Robert", Timezone: "UTC", IsOwner: true,
	}
	_ = st.CreateAccount(ctx, acc)

	var mu sync.Mutex
	var msRSVPPath string
	var msDeleted bool
	var serverURL string

	msMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "mstok", "refresh_token": "msref", "expires_in": 3600})
		case r.URL.Path == "/v1.0/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"mail": "robert@contoso.com"})
		case r.URL.Path == "/v1.0/me/calendars":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{{"id": "ms_cal", "name": "Calendar", "isDefaultCalendar": true, "canEdit": true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/calendars/ms_cal/calendarView/delta":
			if r.URL.Query().Get("deltatoken") == "d1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"@odata.deltaLink": serverURL + "/v1.0/me/calendars/ms_cal/calendarView/delta?deltatoken=d2",
					"value": []map[string]any{
						{"id": "ms_ev_1", "@removed": map[string]any{"reason": "deleted"}},
						{
							"id":            "ms_ev_2",
							"subject":       "Product Sync",
							"showAs":        "busy",
							"onlineMeeting": map[string]any{"joinUrl": "https://teams.microsoft.com/join/2"},
							"start":         map[string]string{"dateTime": "2026-12-17T14:00:00.0000000"},
							"end":           map[string]string{"dateTime": "2026-12-17T14:30:00.0000000"},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"@odata.deltaLink": serverURL + "/v1.0/me/calendars/ms_cal/calendarView/delta?deltatoken=d1",
				"value": []map[string]any{
					{
						"id":       "ms_ev_1",
						"subject":  "Initial Outlook Call",
						"showAs":   "busy",
						"isAllDay": false,
						"start":    map[string]string{"dateTime": "2026-12-16T15:00:00.0000000"},
						"end":      map[string]string{"dateTime": "2026-12-16T16:00:00.0000000"},
					},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/accept"):
			mu.Lock()
			msRSVPPath = r.URL.Path
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/events/"):
			mu.Lock()
			msDeleted = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer msMock.Close()
	serverURL = msMock.URL

	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	svc := calendar.NewService(st, box, calendar.ServiceConfig{PublicURL: "http://localhost:8080", Now: func() time.Time { return now }},
		calendar.NewMicrosoftProvider(calendar.MicrosoftConfig{
			ClientID: "msid", ClientSecret: "mssec",
			AuthBaseURL: msMock.URL + "/auth", TokenURL: msMock.URL + "/token", GraphBaseURL: msMock.URL + "/v1.0",
		}),
	)

	_, state, _ := svc.StartConnect(acc.ID, calendar.ProviderMicrosoft)
	conn, err := svc.FinishConnect(ctx, calendar.ProviderMicrosoft, "code", state)
	if err != nil {
		t.Fatalf("FinishConnect MS: %v", err)
	}
	cal := &conn.Calendars[0]
	if !strings.Contains(cal.SyncToken, "deltatoken=d1") {
		t.Fatalf("expected deltaLink d1, got %q", cal.SyncToken)
	}

	// Incremental delta removes ms_ev_1 and adds ms_ev_2
	if _, err := svc.SyncCalendarEvents(ctx, conn, cal); err != nil {
		t.Fatalf("delta sync MS: %v", err)
	}
	if !strings.Contains(cal.SyncToken, "deltatoken=d2") {
		t.Fatalf("expected deltaLink d2, got %q", cal.SyncToken)
	}
	cached, _ := st.ListCalendarEventsByCalendar(ctx, cal.ID)
	if len(cached) != 1 || cached[0].ExternalEventID != "ms_ev_2" || cached[0].MeetingURL != "https://teams.microsoft.com/join/2" {
		t.Fatalf("unexpected MS cached events after delta: %+v", cached)
	}

	// RSVP + Delete write-through
	if err := svc.RSVPExternalEvent(ctx, acc.ID, &cached[0], "accepted"); err != nil {
		t.Fatalf("MS RSVP: %v", err)
	}
	if err := svc.DeleteExternalEvent(ctx, acc.ID, &cached[0]); err != nil {
		t.Fatalf("MS Delete: %v", err)
	}
	mu.Lock()
	if !strings.HasSuffix(msRSVPPath, "/ms_ev_2/accept") || !msDeleted {
		t.Fatalf("MS write-through mismatch: rsvp=%q deleted=%v", msRSVPPath, msDeleted)
	}
	mu.Unlock()
}
