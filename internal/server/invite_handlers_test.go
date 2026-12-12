package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

func buildTestICS(method, uid, recID string, seq int, dtstamp string, start, end time.Time, title, location, desc, rrule string) string {
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nMETHOD:" + method + "\r\nBEGIN:VEVENT\r\n"
	ics += "UID:" + uid + "\r\n"
	if recID != "" {
		ics += "RECURRENCE-ID:" + recID + "\r\n"
	}
	ics += fmt.Sprintf("SEQUENCE:%d\r\n", seq)
	if dtstamp != "" {
		ics += "DTSTAMP:" + dtstamp + "\r\n"
	}
	if !start.IsZero() {
		ics += "DTSTART:" + start.UTC().Format("20060102T150405Z") + "\r\n"
	}
	if !end.IsZero() {
		ics += "DTEND:" + end.UTC().Format("20060102T150405Z") + "\r\n"
	}
	if rrule != "" {
		ics += "RRULE:" + rrule + "\r\n"
	}
	if title != "" {
		ics += "SUMMARY:" + title + "\r\n"
	}
	if location != "" {
		ics += "LOCATION:" + location + "\r\n"
	}
	if desc != "" {
		ics += "DESCRIPTION:" + desc + "\r\n"
	}
	ics += "ORGANIZER;CN=Sarah:mailto:sarah@partner.io\r\n"
	ics += "ATTENDEE;CN=Robert;PARTSTAT=NEEDS-ACTION:mailto:robert@example.com\r\n"
	ics += "END:VEVENT\r\nEND:VCALENDAR\r\n"
	return ics
}

func TestSavePendingInviteIdempotentAndConflicts(t *testing.T) {
	ts, client := setupTestServer(t)

	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert",
		"password": "supersecretpassword", "timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	start := time.Date(2026, 7, 15, 14, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	// Create a conflicting event in the same window.
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/events", map[string]any{
		"title":     "Existing Sync",
		"start_utc": start.Unix(),
		"end_utc":   end.Unix(),
		"timezone":  "UTC",
		"busy":      "busy",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create conflicting event failed: %d", resp.StatusCode)
	}

	ics := buildTestICS("REQUEST", "pending-dup-1@example.com", "", 0, "20260710T120000Z", start, end, "Design Review", "Room 1", "Join https://meet.google.com/abc-defg-hij", "")

	// First save -> created as needs_action with conflict reported.
	resp, out1 := doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": ics}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/invites failed: %d %+v", resp.StatusCode, out1)
	}
	if out1["action"] != "created" || out1["current_rsvp"] != "needs_action" {
		t.Fatalf("unexpected first save response: %+v", out1)
	}
	evID, _ := out1["event_id"].(string)
	if evID == "" {
		t.Fatalf("expected non-empty event_id: %+v", out1)
	}
	conflicts, _ := out1["conflicts"].([]any)
	if len(conflicts) != 1 {
		t.Fatalf("expected 1 conflict, got %+v", out1["conflicts"])
	}

	// Second save of identical invite -> unchanged, same event_id, only one invite event stored.
	resp, out2 := doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": ics}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("duplicate POST /api/v1/invites failed: %d %+v", resp.StatusCode, out2)
	}
	if out2["action"] != "unchanged" || out2["event_id"] != evID || out2["current_rsvp"] != "needs_action" {
		t.Fatalf("expected unchanged duplicate, got %+v", out2)
	}

	// List events in window: should see exactly 2 events (Existing Sync + 1 Design Review).
	listURL := fmt.Sprintf("%s/api/v1/events?start=%d&end=%d", ts.URL, start.Add(-time.Hour).Unix(), end.Add(time.Hour).Unix())
	resp, listOut := doJSON(t, client, "GET", listURL, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/events failed: %d", resp.StatusCode)
	}
	evs := listOut["events"].([]any)
	if len(evs) != 2 {
		t.Fatalf("expected 2 events total (no duplicate invite), got %d: %+v", len(evs), evs)
	}

	// Ingest response shape stays unchanged and reports existing_event_id + conflicts.
	resp, ingestOut := doJSON(t, client, "POST", ts.URL+"/api/v1/invites/ingest", map[string]any{"ics": ics}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest failed: %d", resp.StatusCode)
	}
	if ingestOut["existing_event_id"] != evID || ingestOut["current_rsvp"] != "needs_action" || ingestOut["has_conflict"] != true {
		t.Fatalf("unexpected ingest output: %+v", ingestOut)
	}
}

func TestSaveInviteSequenceAndDTStampUpdates(t *testing.T) {
	ts, client := setupTestServer(t)

	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert",
		"password": "supersecretpassword", "timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	start1 := time.Date(2026, 7, 16, 15, 0, 0, 0, time.UTC)
	end1 := start1.Add(30 * time.Minute)

	// 1. Save initial invite at SEQUENCE:1, DTSTAMP 12:00Z.
	ics1 := buildTestICS("REQUEST", "seq-test-1@example.com", "", 1, "20260710T120000Z", start1, end1, "Initial Title", "Room A", "Initial notes", "")
	resp, out := doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": ics1}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "created" {
		t.Fatalf("initial save failed: %d %+v", resp.StatusCode, out)
	}
	evID := out["event_id"].(string)

	// 2. User accepts the invite.
	resp, rsvpOut := doJSON(t, client, "POST", ts.URL+"/api/v1/events/"+evID+"/rsvp", map[string]any{"status": "accepted"}, nil)
	if resp.StatusCode != http.StatusOK || rsvpOut["rsvp_status"] != "accepted" {
		t.Fatalf("rsvp accepted failed: %d %+v", resp.StatusCode, rsvpOut)
	}

	// 3. Lower SEQUENCE (0) must be ignored.
	icsOldSeq := buildTestICS("REQUEST", "seq-test-1@example.com", "", 0, "20260710T140000Z", start1.Add(time.Hour), end1.Add(time.Hour), "Stale Title", "Room Z", "", "")
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsOldSeq}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "ignored" || out["current_rsvp"] != "accepted" {
		t.Fatalf("expected lower sequence ignored, got %d %+v", resp.StatusCode, out)
	}

	// 4. Equal SEQUENCE (1) with earlier DTSTAMP (11:00Z) must be ignored.
	icsOldStamp := buildTestICS("REQUEST", "seq-test-1@example.com", "", 1, "20260710T110000Z", start1, end1, "Older Stamp", "Room Z", "", "")
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsOldStamp}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "ignored" {
		t.Fatalf("expected earlier dtstamp ignored, got %d %+v", resp.StatusCode, out)
	}

	// 5. Equal SEQUENCE (1) with later DTSTAMP (13:00Z), title/location/description change ONLY (same time) -> applied, keeps accepted!
	icsTitleOnly := buildTestICS("REQUEST", "seq-test-1@example.com", "", 1, "20260710T130000Z", start1, end1, "Updated Title", "Room B", "Updated link https://meet.google.com/new-link-xyz", "")
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsTitleOnly}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "updated" || out["current_rsvp"] != "accepted" {
		t.Fatalf("expected title-only update keeping accepted, got %d %+v", resp.StatusCode, out)
	}
	resp, evGet := doJSON(t, client, "GET", ts.URL+"/api/v1/events/"+evID, nil, nil)
	if resp.StatusCode != http.StatusOK || evGet["title"] != "Updated Title" || evGet["location"] != "Room B" || evGet["meeting_url"] != "https://meet.google.com/new-link-xyz" || evGet["rsvp_status"] != "accepted" {
		t.Fatalf("unexpected event after title-only update: %+v", evGet)
	}

	// 6. Higher SEQUENCE (2) with changed time -> applied and resets RSVP to needs_action!
	start2 := start1.Add(2 * time.Hour)
	end2 := end1.Add(2 * time.Hour)
	icsMoved := buildTestICS("REQUEST", "seq-test-1@example.com", "", 2, "20260710T140000Z", start2, end2, "Moved Meeting", "Room C", "New time", "")
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsMoved}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "updated" || out["current_rsvp"] != "needs_action" {
		t.Fatalf("expected time-change update resetting rsvp to needs_action, got %d %+v", resp.StatusCode, out)
	}
	resp, evGet = doJSON(t, client, "GET", ts.URL+"/api/v1/events/"+evID, nil, nil)
	if int64(evGet["start_utc"].(float64)) != start2.Unix() || evGet["rsvp_status"] != "needs_action" {
		t.Fatalf("expected moved start_utc and needs_action, got %+v", evGet)
	}
}

func TestCancelSeriesAndSingleOccurrence(t *testing.T) {
	ts, client := setupTestServer(t)

	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert",
		"password": "supersecretpassword", "timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	// --- Part A: Cancel a standalone event ---
	s1 := time.Date(2026, 7, 20, 16, 0, 0, 0, time.UTC)
	e1 := s1.Add(time.Hour)
	icsReq := buildTestICS("REQUEST", "cancel-solo@example.com", "", 0, "20260710T100000Z", s1, e1, "Solo Sync", "", "", "")
	resp, out := doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsReq}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "created" {
		t.Fatalf("create solo failed: %d %+v", resp.StatusCode, out)
	}
	soloID := out["event_id"].(string)

	icsCancel := buildTestICS("CANCEL", "cancel-solo@example.com", "", 1, "20260710T110000Z", s1, e1, "Solo Sync", "", "", "")
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsCancel}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "cancelled" || out["event_id"] != soloID {
		t.Fatalf("cancel solo failed: %d %+v", resp.StatusCode, out)
	}

	// Duplicate cancel returns unchanged.
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsCancel}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "unchanged" {
		t.Fatalf("expected duplicate cancel unchanged, got %d %+v", resp.StatusCode, out)
	}

	// Cancelled event stays visible on GET /api/v1/events with status="cancelled" until deleted.
	listURL := fmt.Sprintf("%s/api/v1/events?start=%d&end=%d", ts.URL, s1.Add(-time.Hour).Unix(), e1.Add(time.Hour).Unix())
	resp, listOut := doJSON(t, client, "GET", listURL, nil, nil)
	evs := listOut["events"].([]any)
	if len(evs) != 1 || evs[0].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("expected cancelled solo event to stay visible, got %+v", evs)
	}

	// --- Part B: Cancel a single occurrence of a recurring series ---
	day1 := time.Date(2026, 7, 21, 16, 0, 0, 0, time.UTC)
	day2 := day1.Add(24 * time.Hour)
	day3 := day1.Add(48 * time.Hour)

	icsSeries := buildTestICS("REQUEST", "cancel-series@example.com", "", 0, "20260710T100000Z", day1, day1.Add(30*time.Minute), "Daily Standup", "", "", "FREQ=DAILY;COUNT=3")
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsSeries}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "created" {
		t.Fatalf("create series failed: %d %+v", resp.StatusCode, out)
	}
	seriesID := out["event_id"].(string)

	// Cancel ONLY day2 using RECURRENCE-ID.
	recID := day2.UTC().Format("20060102T150405Z")
	icsCancelOcc := buildTestICS("CANCEL", "cancel-series@example.com", recID, 1, "20260710T120000Z", day2, day2.Add(30*time.Minute), "Daily Standup", "", "", "")
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsCancelOcc}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "cancelled" {
		t.Fatalf("cancel occurrence failed: %d %+v", resp.StatusCode, out)
	}
	occID := out["event_id"].(string)
	if occID == "" || occID == seriesID {
		t.Fatalf("expected distinct cancelled occurrence override id, got %q (series=%q)", occID, seriesID)
	}

	// Listing all 3 days shows day1 confirmed, day2 cancelled, day3 confirmed.
	rangeURL := fmt.Sprintf("%s/api/v1/events?start=%d&end=%d", ts.URL, day1.Add(-time.Hour).Unix(), day3.Add(2*time.Hour).Unix())
	resp, listOut = doJSON(t, client, "GET", rangeURL, nil, nil)
	evs = listOut["events"].([]any)
	if len(evs) != 3 {
		t.Fatalf("expected 3 expanded entries (2 confirmed + 1 cancelled), got %d: %+v", len(evs), evs)
	}
	statuses := map[int64]string{}
	for _, raw := range evs {
		m := raw.(map[string]any)
		statuses[int64(m["start_utc"].(float64))] = m["status"].(string)
	}
	if statuses[day1.Unix()] != "confirmed" || statuses[day2.Unix()] != "cancelled" || statuses[day3.Unix()] != "confirmed" {
		t.Fatalf("unexpected statuses across series: %+v", statuses)
	}

	// Duplicate single-occurrence cancel returns unchanged.
	resp, out = doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{"ics": icsCancelOcc}, nil)
	if resp.StatusCode != http.StatusOK || out["action"] != "unchanged" || out["event_id"] != occID {
		t.Fatalf("expected duplicate occurrence cancel unchanged, got %d %+v", resp.StatusCode, out)
	}

	// Deleting the cancelled occurrence removes it permanently (day2 stays excluded from parent series).
	resp, _ = doJSON(t, client, "DELETE", ts.URL+"/api/v1/events/"+occID, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete cancelled occurrence failed: %d", resp.StatusCode)
	}
	resp, listOut = doJSON(t, client, "GET", rangeURL, nil, nil)
	evs = listOut["events"].([]any)
	if len(evs) != 2 {
		t.Fatalf("expected 2 remaining occurrences after deleting cancelled day2, got %d", len(evs))
	}
}

func TestEventRSVPReplyHookToVisiMail(t *testing.T) {
	ctx := context.Background()

	type mailCall struct {
		AuthHeader string
		Email      string
		Body       map[string]string
	}
	var (
		mu         sync.Mutex
		calls      []mailCall
		mailStatus = http.StatusOK
	)
	fakeMail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/calendar/invite-reply" {
			http.NotFound(w, r)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, mailCall{
			AuthHeader: r.Header.Get("Authorization"),
			Email:      r.Header.Get("X-Visi-Email"),
			Body:       body,
		})
		st := mailStatus
		mu.Unlock()
		w.WriteHeader(st)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer fakeMail.Close()

	newServer := func(mailURL, mailSecret string) (*httptest.Server, *http.Client, func()) {
		st, err := store.OpenSQLite(":memory:")
		if err != nil {
			t.Fatalf("OpenSQLite: %v", err)
		}
		eng, err := core.NewEngine(ctx)
		if err != nil {
			t.Fatalf("NewEngine: %v", err)
		}
		authMgr, err := auth.NewManager(ctx, st, auth.Config{})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		srv := server.New(st, eng, authMgr, server.Config{
			PublicURL:      "http://localhost:8080",
			MailURL:        mailURL,
			MailSecret:     mailSecret,
			MailHTTPClient: fakeMail.Client(),
		})
		ts := httptest.NewServer(srv.Handler())
		jar, _ := cookiejar.New(nil)
		client := &http.Client{Jar: jar}
		cleanup := func() {
			ts.Close()
			authMgr.Close()
			_ = eng.Close(ctx)
			_ = st.Close()
		}
		resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
			"email": "robert@example.com", "name": "Robert", "slug": "robert",
			"password": "supersecretpassword", "timezone": "UTC",
		}, nil)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("setup failed: %d", resp.StatusCode)
		}
		return ts, client, cleanup
	}

	start := time.Date(2026, 7, 25, 17, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	ics := buildTestICS("REQUEST", "mail-hook-1@example.com", "", 0, "20260710T100000Z", start, end, "Board Prep", "", "", "")

	// 1. Mail configured and succeeds -> hook called with {uid, recurrence_id, status} and organizer_notified=true.
	ts1, client1, stop1 := newServer(fakeMail.URL, "shared-mail-secret")
	defer stop1()

	resp, saveOut := doJSON(t, client1, "POST", ts1.URL+"/api/v1/invites", map[string]any{"ics": ics}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save invite failed: %d", resp.StatusCode)
	}
	evID := saveOut["event_id"].(string)

	resp, rsvpOut := doJSON(t, client1, "POST", ts1.URL+"/api/v1/events/"+evID+"/rsvp", map[string]any{"status": "accepted"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rsvp failed: %d %+v", resp.StatusCode, rsvpOut)
	}
	if rsvpOut["organizer_notified"] != true {
		t.Fatalf("expected organizer_notified=true, got %+v", rsvpOut)
	}
	if _, hasNotice := rsvpOut["notice"]; hasNotice {
		t.Fatalf("expected no notice when Mail succeeded, got %+v", rsvpOut)
	}
	mu.Lock()
	if len(calls) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 Mail reply call, got %d", len(calls))
	}
	gotCall := calls[0]
	mu.Unlock()
	if gotCall.AuthHeader != "Bearer shared-mail-secret" || gotCall.Email != "robert@example.com" ||
		gotCall.Body["uid"] != "mail-hook-1@example.com" || gotCall.Body["recurrence_id"] != "" || gotCall.Body["status"] != "accepted" {
		t.Fatalf("unexpected Mail reply call: %+v", gotCall)
	}

	// 2. Mail returns 500 -> RSVP still saved, organizer_notified=false, notice shown.
	mu.Lock()
	mailStatus = http.StatusInternalServerError
	mu.Unlock()

	resp, rsvpFail := doJSON(t, client1, "POST", ts1.URL+"/api/v1/events/"+evID+"/rsvp", map[string]any{"status": "tentative"}, nil)
	if resp.StatusCode != http.StatusOK || rsvpFail["rsvp_status"] != "tentative" {
		t.Fatalf("expected 200 and saved tentative on Mail 500, got %d %+v", resp.StatusCode, rsvpFail)
	}
	const wantNotice = "Saved. The organizer wasn't told; answer from the email in VisiMail."
	if rsvpFail["organizer_notified"] != false || rsvpFail["notice"] != wantNotice {
		t.Fatalf("expected organizer_notified=false and notice %q, got %+v", wantNotice, rsvpFail)
	}

	// 3. VISICAL_MAIL_URL not configured -> RSVP saved, organizer_notified=false, notice shown.
	ts2, client2, stop2 := newServer("", "")
	defer stop2()

	resp, saveOut2 := doJSON(t, client2, "POST", ts2.URL+"/api/v1/invites", map[string]any{"ics": ics}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save invite 2 failed: %d", resp.StatusCode)
	}
	evID2 := saveOut2["event_id"].(string)

	resp, rsvpUnconf := doJSON(t, client2, "POST", ts2.URL+"/api/v1/events/"+evID2+"/rsvp", map[string]any{"status": "declined"}, nil)
	if resp.StatusCode != http.StatusOK || rsvpUnconf["rsvp_status"] != "declined" {
		t.Fatalf("expected 200 and saved declined when Mail unset, got %d %+v", resp.StatusCode, rsvpUnconf)
	}
	if rsvpUnconf["organizer_notified"] != false || rsvpUnconf["notice"] != wantNotice {
		t.Fatalf("expected organizer_notified=false and notice %q, got %+v", wantNotice, rsvpUnconf)
	}

	// 4. Mail URL set but no shared secret -> Mail is never called.
	mu.Lock()
	before := len(calls)
	mu.Unlock()
	ts3, client3, stop3 := newServer(fakeMail.URL, "")
	defer stop3()
	resp, saveOut3 := doJSON(t, client3, "POST", ts3.URL+"/api/v1/invites", map[string]any{"ics": ics}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save invite 3 failed: %d", resp.StatusCode)
	}
	resp, rsvpNoSecret := doJSON(t, client3, "POST", ts3.URL+"/api/v1/events/"+saveOut3["event_id"].(string)+"/rsvp", map[string]any{"status": "accepted"}, nil)
	if resp.StatusCode != http.StatusOK || rsvpNoSecret["organizer_notified"] != false {
		t.Fatalf("no secret: expected 200 and organizer_notified=false, got %d %+v", resp.StatusCode, rsvpNoSecret)
	}
	mu.Lock()
	after := len(calls)
	mu.Unlock()
	if after != before {
		t.Fatalf("Mail was called without the shared secret (%d -> %d calls)", before, after)
	}
}

func TestSaveInviteOAuthScopeEnforcement(t *testing.T) {
	env := newOAuthTestEnv(t, false)
	defer env.stop()

	vRead := "verifier-read-0123456789abcdefghijklmnopqrstuvwxyz"
	codeRead, _, _ := env.authorizeAndApprove("calendar:read", "st-inv-read", vRead)
	_, tokRead := env.exchangeCode(codeRead, vRead)
	atRead := tokRead["access_token"].(string)

	vRW := "verifier-rw-0123456789abcdefghijklmnopqrstuvwxyz12"
	codeRW, _, _ := env.authorizeAndApprove("calendar:read calendar:write", "st-inv-rw", vRW)
	_, tokRW := env.exchangeCode(codeRW, vRW)
	atRW := tokRW["access_token"].(string)

	start := time.Date(2026, 7, 28, 15, 0, 0, 0, time.UTC)
	ics := buildTestICS("REQUEST", "oauth-pending-1@example.com", "", 0, "20260710T100000Z", start, start.Add(time.Hour), "OAuth Pending Invite", "", "", "")

	// calendar:read token must be denied (403 insufficient_scope).
	resp, denied := env.apiCall(http.MethodPost, "/api/v1/invites", atRead, map[string]any{"ics": ics})
	if resp.StatusCode != http.StatusForbidden || denied["error"] != "insufficient_scope" {
		t.Fatalf("expected 403 insufficient_scope for calendar:read on POST /api/v1/invites, got %d %+v", resp.StatusCode, denied)
	}

	// calendar:write token succeeds and saves pending invite.
	resp, okOut := env.apiCall(http.MethodPost, "/api/v1/invites", atRW, map[string]any{"ics": ics})
	if resp.StatusCode != http.StatusOK || okOut["action"] != "created" || okOut["current_rsvp"] != "needs_action" {
		t.Fatalf("expected 200 created for calendar:write on POST /api/v1/invites, got %d %+v", resp.StatusCode, okOut)
	}
}

func TestRSVPICSInviteReusesSecondaryNativeCalendar(t *testing.T) {
	ts, client := setupTestServer(t)

	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert",
		"password": "supersecretpassword", "timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	// Create a secondary native calendar.
	resp, calOut := doJSON(t, client, "POST", ts.URL+"/api/v1/native-calendars", map[string]any{
		"name": "Work", "color": "#6366f1", "timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create secondary calendar failed: %d %+v", resp.StatusCode, calOut)
	}
	workCalID := calOut["id"].(string)

	start := time.Date(2026, 7, 29, 15, 0, 0, 0, time.UTC)
	ics := buildTestICS("REQUEST", "secondary-cal-1@example.com", "", 0, "20260710T100000Z", start, start.Add(time.Hour), "Work Sync", "", "", "")

	// Save pending invite onto the secondary calendar.
	resp, saveOut := doJSON(t, client, "POST", ts.URL+"/api/v1/invites", map[string]any{
		"ics":         ics,
		"calendar_id": workCalID,
	}, nil)
	if resp.StatusCode != http.StatusOK || saveOut["action"] != "created" {
		t.Fatalf("save on work calendar failed: %d %+v", resp.StatusCode, saveOut)
	}
	origID := saveOut["event_id"].(string)

	// RSVP via /api/v1/invites/rsvp with raw ics and omitted calendar_id -> must update origID on workCalID, not duplicate.
	resp, rsvpOut := doJSON(t, client, "POST", ts.URL+"/api/v1/invites/rsvp", map[string]any{
		"ics":    ics,
		"status": "accepted",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rsvp failed: %d %+v", resp.StatusCode, rsvpOut)
	}
	ev := rsvpOut["event"].(map[string]any)
	if ev["id"] != origID || ev["calendar_id"] != workCalID || ev["rsvp_status"] != "accepted" {
		t.Fatalf("expected RSVP to update existing event %q on %q, got %+v", origID, workCalID, ev)
	}

	listURL := fmt.Sprintf("%s/api/v1/events?start=%d&end=%d", ts.URL, start.Add(-time.Hour).Unix(), start.Add(2*time.Hour).Unix())
	resp, listOut := doJSON(t, client, "GET", listURL, nil, nil)
	if len(listOut["events"].([]any)) != 1 {
		t.Fatalf("expected 1 event (no duplicate on default calendar), got %+v", listOut["events"])
	}
}
