package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/calendar"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

func TestServerCalendarBusyFailClosedAndPushWebhooks(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	eng, _ := core.NewEngine(ctx)
	defer eng.Close(ctx)
	authMgr, _ := auth.NewManager(ctx, st, auth.Config{PublicOrigin: "http://localhost:8080"})
	box, _ := crypto.NewRandomBox()

	// Pick a future Wednesday so Mon-Fri 9-17 UTC has open slots.
	now := time.Now().UTC().Truncate(time.Hour)
	targetDay := now.Add(48 * time.Hour).Truncate(24 * time.Hour)
	for targetDay.Weekday() == time.Saturday || targetDay.Weekday() == time.Sunday {
		targetDay = targetDay.Add(24 * time.Hour)
	}
	busyStart := targetDay.Add(10 * time.Hour) // 10:00-10:30 UTC blocked on Google
	busyEnd := busyStart.Add(30 * time.Minute)
	openStart := targetDay.Add(11 * time.Hour) // 11:00-11:30 UTC open -> we will book this!
	movedStart := targetDay.Add(13 * time.Hour)

	var mu sync.Mutex
	providerDown := false
	remoteStart := openStart
	remoteEnd := openStart.Add(30 * time.Minute)

	googleMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if providerDown && r.URL.Path == "/calendar/v3/freeBusy" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gtok", "refresh_token": "gref", "expires_in": 3600})
		case r.URL.Path == "/oauth2/v2/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"email": "robert@gmail.com"})
		case r.URL.Path == "/calendar/v3/users/me/calendarList":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "primary", "summary": "Primary", "primary": true, "accessRole": "owner"}},
			})
		case r.URL.Path == "/calendar/v3/freeBusy":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"primary": map[string]any{
						"busy": []map[string]string{{"start": busyStart.Format(time.RFC3339), "end": busyEnd.Format(time.RFC3339)}},
					},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events"):
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "gev_live_1"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events/watch"):
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "gch_test_1", "resourceId": "res1", "expiration": "4102444800000"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events/gev_live_1"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "gev_live_1", "status": "confirmed",
				"start": map[string]string{"dateTime": remoteStart.Format(time.RFC3339)},
				"end":   map[string]string{"dateTime": remoteEnd.Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer googleMock.Close()

	calSvc := calendar.NewService(
		st,
		box,
		calendar.ServiceConfig{PublicURL: "https://visical.app", WebhookSecretKey: "test-secret"},
		calendar.NewGoogleProvider(calendar.GoogleConfig{
			ClientID: "gid", ClientSecret: "gsec",
			AuthBaseURL: googleMock.URL + "/auth", TokenURL: googleMock.URL + "/token", APIBaseURL: googleMock.URL,
		}),
	)

	srv := server.New(st, eng, authMgr, server.Config{PublicURL: "https://visical.app", Calendar: calSvc})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// Setup local owner in UTC.
	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert", "password": "supersecretpassword", "timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	// Connect Google Calendar via API start + callback.
	resp, startBody := doJSON(t, client, "POST", ts.URL+"/api/v1/connections/google/start", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start connect failed: %d", resp.StatusCode)
	}
	state := startBody["state"].(string)
	resp, cbBody := doJSON(t, client, "GET", ts.URL+"/api/v1/connections/google/callback?code=abc&state="+url.QueryEscape(state), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback failed: %d %+v", resp.StatusCode, cbBody)
	}

	// Verify busy slot (10:00 UTC) is NOT offered and rejected with 409 if attempted!
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc": busyStart.Unix(), "invitee_name": "Busy Test", "invitee_email": "busy@example.com", "invitee_timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected Google-busy slot to return 409 Conflict, got %d", resp.StatusCode)
	}

	// Book open slot (11:00 UTC) -> writes gev_live_1 to Google Calendar!
	resp, bBody := doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc": openStart.Unix(), "invitee_name": "Alice", "invitee_email": "alice@example.com", "invitee_timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusCreated || bBody["external_event_id"] != "gev_live_1" {
		t.Fatalf("booking write-back failed: %d %+v", resp.StatusCode, bBody)
	}
	bookingID := bBody["id"].(string)

	// Host moves event in Google to 13:00 UTC -> Google push webhook reconciles it immediately!
	mu.Lock()
	remoteStart = movedStart
	remoteEnd = movedStart.Add(30 * time.Minute)
	mu.Unlock()

	// Find calendar ID to compute valid channel token.
	_, connsBody := doJSON(t, client, "GET", ts.URL+"/api/v1/connections", nil, nil)
	calID := connsBody["connections"].([]any)[0].(map[string]any)["calendars"].([]any)[0].(map[string]any)["id"].(string)

	// Bad channel token -> 401.
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/calendar-webhooks/google", nil, map[string]string{
		"X-Goog-Channel-ID":    "gch_test_1",
		"X-Goog-Channel-Token": "wrong-token",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected bad google webhook token to be 401, got %d", resp.StatusCode)
	}

	// Valid channel token -> reconciles moved booking!
	resp, whRes := doJSON(t, client, "POST", ts.URL+"/api/v1/calendar-webhooks/google", nil, map[string]string{
		"X-Goog-Channel-ID":    "gch_test_1",
		"X-Goog-Channel-Token": calSvc.ChannelToken(calID),
	})
	if resp.StatusCode != http.StatusOK || whRes["moved"].(float64) != 1 {
		t.Fatalf("expected google push webhook moved=1, got %d %+v", resp.StatusCode, whRes)
	}
	_, updatedBooking := doJSON(t, client, "GET", ts.URL+"/api/v1/bookings/"+bookingID, nil, nil)
	if int64(updatedBooking["start_utc"].(float64)) != movedStart.Unix() {
		t.Fatalf("booking did not move via push webhook: got %v want %d", updatedBooking["start_utc"], movedStart.Unix())
	}

	// Microsoft Graph webhook validation handshake returns plain text validationToken.
	msResp, err := http.Post(ts.URL+"/api/v1/calendar-webhooks/microsoft?validationToken=ms_hello_token", "text/plain", nil)
	if err != nil {
		t.Fatalf("ms validation handshake: %v", err)
	}
	msRaw, _ := io.ReadAll(msResp.Body)
	msResp.Body.Close()
	if msResp.StatusCode != http.StatusOK || string(msRaw) != "ms_hello_token" {
		t.Fatalf("unexpected ms validation response: %d %q", msResp.StatusCode, string(msRaw))
	}

	// Fail closed: when Google is unreachable, booking returns 503 instead of double-booking!
	mu.Lock()
	providerDown = true
	mu.Unlock()
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc": targetDay.Add(14 * time.Hour).Unix(), "invitee_name": "Fail Closed", "invitee_email": "fc@example.com", "invitee_timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when connected calendar is unreachable, got %d", resp.StatusCode)
	}
}
