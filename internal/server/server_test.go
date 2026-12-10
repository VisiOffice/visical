package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/cli"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/mcp"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

func setupTestServer(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	authMgr, err := auth.NewManager(ctx, st, auth.Config{PublicOrigin: "http://localhost:8080"})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	srv := server.New(st, eng, authMgr, server.Config{PublicURL: "https://visical.app"})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = eng.Close(ctx)
		_ = st.Close()
	})

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	return ts, client
}

func doJSON(t *testing.T, client *http.Client, method, url string, body any, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func TestEndToEndBookingScopesResourcesWebhooksAndMCP(t *testing.T) {
	ts, client := setupTestServer(t)

	// 1. Reserved slug rejected on setup.
	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "pricing", "password": "supersecretpassword", "timezone": "America/Chicago",
	}, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected reserved slug 'pricing' to be 400, got %d", resp.StatusCode)
	}

	// 2. Valid local owner setup creates default schedule + 30min event type.
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert", "password": "supersecretpassword", "timezone": "America/Chicago",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	// 3. Query public slots over next 7 days (runs Odin WASM core).
	now := time.Now().UTC().Truncate(time.Hour)
	slotsURL := ts.URL + "/api/v1/public/events/robert/30min/slots?start=" + now.Format(time.RFC3339) + "&end=" + now.Add(7*24*time.Hour).Format(time.RFC3339)
	resp, slotsBody := doJSON(t, client, "GET", slotsURL, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("public slots failed: %d", resp.StatusCode)
	}
	slots := slotsBody["slots"].([]any)
	if len(slots) == 0 {
		t.Fatalf("expected non-empty slots for Mon-Fri 9-5")
	}
	firstSlot := slots[0].(map[string]any)
	firstStart := int64(firstSlot["start_utc"].(float64))
	firstEnd := int64(firstSlot["end_utc"].(float64))

	// 4. Book the first slot publicly -> 201; booking same slot again -> 409 Conflict!
	resp, bookingBody := doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc": firstStart, "invitee_name": "Jane Doe", "invitee_email": "jane@example.com", "invitee_timezone": "America/New_York",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("public booking failed: %d %+v", resp.StatusCode, bookingBody)
	}
	cancelToken := bookingBody["cancel_token"].(string)

	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc": firstStart, "invitee_name": "Bob", "invitee_email": "bob@example.com", "invitee_timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected double-booking to return 409, got %d", resp.StatusCode)
	}

	// 5. Cancel via invitee cancel token -> slot becomes available again!
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/public/bookings/cancel/"+cancelToken, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel by token failed: %d", resp.StatusCode)
	}

	// 6. Test Slots email formatter (Vimcal idea).
	_, etList := doJSON(t, client, "GET", ts.URL+"/api/v1/event-types", nil, nil)
	etID := etList["event_types"].([]any)[0].(map[string]any)["id"].(string)

	resp, fmtBody := doJSON(t, client, "POST", ts.URL+"/api/v1/slots/format", map[string]any{
		"event_type_id": etID,
		"timezone":      "America/Chicago",
		"slots":         []map[string]int64{{"start_utc": firstStart, "end_utc": firstEnd}},
	}, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(fmtBody["text"].(string), "https://visical.app/robert/30min?slot=") {
		t.Fatalf("unexpected format_slots_text: %d %+v", resp.StatusCode, fmtBody)
	}

	// 7. Create a propose-only agent token: cannot mutate schedules (403), CAN propose bookings (pending_approval).
	resp, tokResp := doJSON(t, client, "POST", ts.URL+"/api/v1/tokens", map[string]any{
		"name": "Assistant", "scope": "propose",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create token failed: %d", resp.StatusCode)
	}
	proposeToken := tokResp["raw_token"].(string)
	agentClient := &http.Client{}

	resp, _ = doJSON(t, agentClient, "POST", ts.URL+"/api/v1/schedules", map[string]any{"name": "Illegal"}, map[string]string{
		"Authorization": "Bearer " + proposeToken,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected propose token to be forbidden from creating schedules, got %d", resp.StatusCode)
	}

	resp, propBooking := doJSON(t, agentClient, "POST", ts.URL+"/api/v1/bookings", map[string]any{
		"event_type_id": etID, "start_utc": firstStart, "invitee_name": "Agent Lead", "invitee_email": "lead@example.com", "invitee_timezone": "UTC",
	}, map[string]string{"Authorization": "Bearer " + proposeToken})
	if resp.StatusCode != http.StatusCreated || propBooking["status"] != store.BookingPendingApproval {
		t.Fatalf("expected propose token booking to be pending_approval, got %d %+v", resp.StatusCode, propBooking)
	}

	// Host approves proposed booking.
	propID := propBooking["id"].(string)
	resp, approved := doJSON(t, client, "POST", ts.URL+"/api/v1/bookings/"+propID+"/approve", nil, nil)
	if resp.StatusCode != http.StatusOK || approved["status"] != store.BookingConfirmed {
		t.Fatalf("approve failed: %d %+v", resp.StatusCode, approved)
	}

	// 8. Embedding product (Visirent) + Bookable Resource (unit-4b) + Signed Webhook.
	var webhookMu sync.Mutex
	var gotSig, gotEvent string
	whDone := make(chan struct{}, 1)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookMu.Lock()
		gotSig = r.Header.Get("X-VisiCal-Signature")
		gotEvent = r.Header.Get("X-VisiCal-Event")
		webhookMu.Unlock()
		w.WriteHeader(http.StatusOK)
		select {
		case whDone <- struct{}{}:
		default:
		}
	}))
	defer whSrv.Close()

	resp, cliResp := doJSON(t, client, "POST", ts.URL+"/api/v1/clients", map[string]any{"name": "Visirent"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create client failed: %d", resp.StatusCode)
	}
	clientID := cliResp["client"].(map[string]any)["client_id"].(string)
	clientSecret := cliResp["client_secret"].(string)

	// Authenticate as Visirent via Basic Auth, create resource unit-4b + schedule + event type + webhook + book!
	basicReq := func(method, path string, body any) (*http.Response, map[string]any) {
		var r io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			r = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, ts.URL+path, r)
		req.SetBasicAuth(clientID, clientSecret)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := agentClient.Do(req)
		if err != nil {
			t.Fatalf("basicReq: %v", err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return res, out
	}

	resp, resBody := basicReq("POST", "/api/v1/resources", map[string]any{
		"slug": "unit-4b", "name": "Unit 4B", "timezone": "UTC",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create resource failed: %d %+v", resp.StatusCode, resBody)
	}
	resID := resBody["id"].(string)

	resp, schBody := basicReq("POST", "/api/v1/schedules", map[string]any{
		"resource_id": resID, "name": "Tour Hours", "timezone": "UTC", "is_default": true,
		"weekly": []map[string]int{
			{"weekday": 0, "start_min": 540, "end_min": 1020},
			{"weekday": 1, "start_min": 540, "end_min": 1020},
			{"weekday": 2, "start_min": 540, "end_min": 1020},
			{"weekday": 3, "start_min": 540, "end_min": 1020},
			{"weekday": 4, "start_min": 540, "end_min": 1020},
			{"weekday": 5, "start_min": 540, "end_min": 1020},
			{"weekday": 6, "start_min": 540, "end_min": 1020},
		},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create resource schedule failed: %d", resp.StatusCode)
	}
	resSchID := schBody["id"].(string)

	resp, resETBody := basicReq("POST", "/api/v1/event-types", map[string]any{
		"resource_id": resID, "schedule_id": resSchID, "slug": "tour", "name": "Unit Tour", "duration_min": 30,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create resource event type failed: %d %+v", resp.StatusCode, resETBody)
	}
	resETID := resETBody["id"].(string)

	resp, _ = basicReq("POST", "/api/v1/webhooks", map[string]any{
		"resource_id": resID, "url": whSrv.URL, "events": []string{"booking.created"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create resource webhook failed: %d", resp.StatusCode)
	}

	// Find first open slot for unit-4b/tour and book via Visirent credential with external_ref.
	_, resSlotsBody := doJSON(t, agentClient, "GET", ts.URL+"/api/v1/public/events/unit-4b/tour/slots?start="+now.Format(time.RFC3339)+"&end="+now.Add(48*time.Hour).Format(time.RFC3339), nil, nil)
	tourStart := int64(resSlotsBody["slots"].([]any)[0].(map[string]any)["start_utc"].(float64))

	resp, tourBooking := basicReq("POST", "/api/v1/bookings", map[string]any{
		"event_type_id": resETID, "start_utc": tourStart, "invitee_name": "Prospective Tenant", "invitee_email": "tenant@example.com", "external_ref": "lease_99",
	})
	if resp.StatusCode != http.StatusCreated || tourBooking["external_ref"] != "lease_99" {
		t.Fatalf("resource booking failed: %d %+v", resp.StatusCode, tourBooking)
	}

	select {
	case <-whDone:
		webhookMu.Lock()
		if gotEvent != "booking.created" || !strings.HasPrefix(gotSig, "t=") || !strings.Contains(gotSig, ",v1=") {
			t.Fatalf("unexpected webhook headers: event=%q sig=%q", gotEvent, gotSig)
		}
		webhookMu.Unlock()
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for signed webhook delivery")
	}

	// 9. Smoke-test CLI and MCP against live test server.
	var cliOut, cliErr bytes.Buffer
	code := cli.Run([]string{"health-check", "--url", ts.URL}, &cliOut, &cliErr)
	if code != 0 || !strings.Contains(cliOut.String(), `"status": "ok"`) {
		t.Fatalf("CLI health-check failed: code=%d out=%s err=%s", code, cliOut.String(), cliErr.String())
	}

	os.Setenv("VISICAL_URL", ts.URL)
	defer os.Unsetenv("VISICAL_URL")
	mcpIn := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"health_check","arguments":{}}}` + "\n")
	var mcpOut bytes.Buffer
	if err := mcp.ServeStdio(mcpIn, &mcpOut); err != nil {
		t.Fatalf("MCP ServeStdio: %v", err)
	}
	if !strings.Contains(mcpOut.String(), `"health_check"`) || !strings.Contains(mcpOut.String(), `\"status\":\"ok\"`) {
		t.Fatalf("unexpected MCP output: %s", mcpOut.String())
	}

	// 10. Public host profile returns active event types + branding, hides inactive ones, 404s unknown slugs.
	resp, draftOut := doJSON(t, client, "POST", ts.URL+"/api/v1/event-types", map[string]any{
		"name":         "Hidden Draft",
		"slug":         "hidden-draft",
		"duration_min": 15,
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create hidden draft event type failed: %d", resp.StatusCode)
	}
	draftID := draftOut["id"].(string)

	resp, _ = doJSON(t, client, "PATCH", ts.URL+"/api/v1/event-types/"+draftID, map[string]any{
		"active": false,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deactivate event type failed: %d", resp.StatusCode)
	}

	resp, hostOut := doJSON(t, client, "GET", ts.URL+"/api/v1/public/hosts/robert", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("public host lookup failed: %d", resp.StatusCode)
	}
	if hostOut["owner_slug"] != "robert" || hostOut["owner_name"] != "Robert" {
		t.Fatalf("unexpected host profile: %+v", hostOut)
	}
	hostETs, ok := hostOut["event_types"].([]any)
	if !ok || len(hostETs) == 0 {
		t.Fatalf("expected active event types on public host profile, got %+v", hostOut["event_types"])
	}
	for _, raw := range hostETs {
		et := raw.(map[string]any)
		if et["slug"] == "hidden-draft" {
			t.Fatalf("inactive event type leaked into public host profile")
		}
	}

	resp, _ = doJSON(t, client, "GET", ts.URL+"/api/v1/public/hosts/does-not-exist", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown host slug, got %d", resp.StatusCode)
	}

	// 11. Redirect URL validation, additional guests, and single-use link consumption (410 on reuse).
	resp, _ = doJSON(t, client, "PATCH", ts.URL+"/api/v1/event-types/"+draftID, map[string]any{
		"redirect_url": "http://insecure.example.com",
	}, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected non-https redirect_url to be rejected with 400, got %d", resp.StatusCode)
	}

	// Find active 30min event type ID
	resp, etListOut := doJSON(t, client, "GET", ts.URL+"/api/v1/event-types", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list event types failed: %d", resp.StatusCode)
	}
	var thirtyID string
	for _, raw := range etListOut["event_types"].([]any) {
		m := raw.(map[string]any)
		if m["slug"] == "30min" {
			thirtyID = m["id"].(string)
		}
	}
	resp, updatedET := doJSON(t, client, "PATCH", ts.URL+"/api/v1/event-types/"+thirtyID, map[string]any{
		"redirect_url":         "https://visical.app/thanks",
		"reminder_offsets_min": []int{1440, 60, 15},
		"followup_offset_min":  60,
	}, nil)
	if resp.StatusCode != http.StatusOK || updatedET["redirect_url"] != "https://visical.app/thanks" {
		t.Fatalf("update redirect_url & reminders failed: code=%d body=%+v", resp.StatusCode, updatedET)
	}

	// Generate single-use link
	resp, suOut := doJSON(t, client, "POST", ts.URL+"/api/v1/event-types/"+thirtyID+"/single-use-links", map[string]any{}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create single-use link failed: %d", resp.StatusCode)
	}
	suToken := suOut["token"].(string)
	if !strings.HasPrefix(suToken, "su_") {
		t.Fatalf("unexpected single-use token: %q", suToken)
	}

	// Validate single-use token on public event endpoint
	resp, pubCheck := doJSON(t, client, "GET", ts.URL+"/api/v1/public/events/robert/30min?token="+suToken, nil, nil)
	if resp.StatusCode != http.StatusOK || pubCheck["single_use_valid"] != true {
		t.Fatalf("expected valid single-use token, got code=%d body=%+v", resp.StatusCode, pubCheck)
	}

	// Fetch fresh open slots and book with single-use token + 2 additional guests
	resp, freshSlots := doJSON(t, client, "GET", slotsURL, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fresh slots failed: %d", resp.StatusCode)
	}
	avail := freshSlots["slots"].([]any)
	if len(avail) < 2 {
		t.Fatalf("expected at least 2 open slots")
	}
	slotA := int64(avail[0].(map[string]any)["start_utc"].(float64))
	slotB := int64(avail[1].(map[string]any)["start_utc"].(float64))

	resp, guestBkg := doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc":        slotA,
		"invitee_name":     "Lead Invitee",
		"invitee_email":    "lead@example.com",
		"invitee_timezone": "America/Chicago",
		"guests":           []string{"guest1@example.com", "guest2@example.com", "lead@example.com"},
		"single_use_token": suToken,
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("booking with guests & single-use token failed: %d %+v", resp.StatusCode, guestBkg)
	}
	atts := guestBkg["attendees"].([]any)
	if len(atts) != 3 {
		t.Fatalf("expected 3 deduplicated attendees (1 primary + 2 guests), got %d", len(atts))
	}

	// Reusing the consumed single-use token must fail with 410 Gone on BOTH GET and POST!
	resp, _ = doJSON(t, client, "GET", ts.URL+"/api/v1/public/events/robert/30min?token="+suToken, nil, nil)
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone for used single-use token on GET, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc":        slotB,
		"invitee_name":     "Second Person",
		"invitee_email":    "second@example.com",
		"invitee_timezone": "UTC",
		"single_use_token": suToken,
	}, nil)
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone for used single-use token on POST, got %d", resp.StatusCode)
	}
}
