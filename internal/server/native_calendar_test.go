package server_test

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNativeCalendarsEventsRRuleConflictBlockingAndICSFeed(t *testing.T) {
	ts, client := setupTestServer(t)

	// 1. Setup local owner in America/Chicago.
	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert",
		"password": "supersecretpassword", "timezone": "America/Chicago",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	// 2. Listing native calendars auto-creates the default "Personal" calendar with secret .ics feed URL.
	resp, calsOut := doJSON(t, client, "GET", ts.URL+"/api/v1/native-calendars", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list native calendars failed: %d", resp.StatusCode)
	}
	cals := calsOut["native_calendars"].([]any)
	if len(cals) != 1 {
		t.Fatalf("expected 1 default native calendar, got %d", len(cals))
	}
	defCal := cals[0].(map[string]any)
	calID := defCal["id"].(string)
	feedToken := defCal["feed_token"].(string)
	if !strings.HasPrefix(feedToken, "ics_") {
		t.Fatalf("unexpected feed token: %q", feedToken)
	}

	// 3. Find the first open booking slot on /robert/30min so we can test live conflict blocking.
	now := time.Now().UTC().Truncate(time.Hour)
	slotsURL := ts.URL + "/api/v1/public/events/robert/30min/slots?start=" + now.Format(time.RFC3339) + "&end=" + now.Add(7*24*time.Hour).Format(time.RFC3339)
	resp, slotsOut := doJSON(t, client, "GET", slotsURL, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("slots failed: %d", resp.StatusCode)
	}
	slots := slotsOut["slots"].([]any)
	if len(slots) < 2 {
		t.Fatalf("expected open slots")
	}
	slot0 := slots[0].(map[string]any)
	slotStart := int64(slot0["start_utc"].(float64))
	slotEnd := int64(slot0["end_utc"].(float64))

	// 4. Create a daily recurring busy event overlapping that exact slot (3 days).
	resp, evOut := doJSON(t, client, "POST", ts.URL+"/api/v1/events", map[string]any{
		"calendar_id": calID,
		"title":       "Daily Standup",
		"location":    "Studio A",
		"meeting_url": "https://meet.example.com/standup",
		"start_utc":   slotStart,
		"end_utc":     slotEnd,
		"timezone":    "America/Chicago",
		"rrule":       "FREQ=DAILY;COUNT=3",
		"busy":        "busy",
		"attendees": []map[string]any{
			{"name": "Robert", "email": "robert@example.com", "rsvp": "accepted"},
			{"name": "Alex", "email": "alex@example.com", "rsvp": "needs_action"},
		},
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create recurring event failed: %d %+v", resp.StatusCode, evOut)
	}
	evID := evOut["id"].(string)

	// 5. Expanded events query returns all 3 daily occurrences.
	listURL := ts.URL + "/api/v1/events?start=" + strconv.FormatInt(slotStart-3600, 10) + "&end=" + strconv.FormatInt(slotStart+5*86400, 10)
	resp, expandedOut := doJSON(t, client, "GET", listURL, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list events failed: %d", resp.StatusCode)
	}
	expanded := expandedOut["events"].([]any)
	if len(expanded) != 3 {
		t.Fatalf("expected 3 expanded occurrences, got %d", len(expanded))
	}

	// 6. Native busy event must block slot0 on BOTH public slots AND booking creation (409)!
	resp, slotsAfter := doJSON(t, client, "GET", slotsURL, nil, nil)
	for _, raw := range slotsAfter["slots"].([]any) {
		if int64(raw.(map[string]any)["start_utc"].(float64)) == slotStart {
			t.Fatalf("expected native busy event to block slot %d", slotStart)
		}
	}
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/public/events/robert/30min/bookings", map[string]any{
		"start_utc":        slotStart,
		"invitee_name":     "Blocked Invitee",
		"invitee_email":    "blocked@example.com",
		"invitee_timezone": "UTC",
	}, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when booking overlaps native busy event, got %d", resp.StatusCode)
	}

	// 7. Deleting ONLY the first occurrence via ?occurrence_start= unblocks slot0 while keeping the other 2!
	resp, _ = doJSON(t, client, "DELETE", ts.URL+"/api/v1/events/"+evID+"?occurrence_start="+strconv.FormatInt(slotStart, 10), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete single occurrence failed: %d", resp.StatusCode)
	}
	resp, expandedAfterDel := doJSON(t, client, "GET", listURL, nil, nil)
	if len(expandedAfterDel["events"].([]any)) != 2 {
		t.Fatalf("expected 2 remaining occurrences after excluding 1st, got %d", len(expandedAfterDel["events"].([]any)))
	}
	resp, slotsUnblocked := doJSON(t, client, "GET", slotsURL, nil, nil)
	foundUnblocked := false
	for _, raw := range slotsUnblocked["slots"].([]any) {
		if int64(raw.(map[string]any)["start_utc"].(float64)) == slotStart {
			foundUnblocked = true
			break
		}
	}
	if !foundUnblocked {
		t.Fatalf("expected slot %d to become available after excluding first occurrence", slotStart)
	}

	// 8. Secret .ics subscription feed serves RFC 5545 calendar with RRULE & EXDATE.
	feedResp, err := http.Get(ts.URL + "/api/v1/public/feeds/" + feedToken + ".ics")
	if err != nil {
		t.Fatalf("GET .ics feed: %v", err)
	}
	feedBodyBytes, _ := io.ReadAll(feedResp.Body)
	feedResp.Body.Close()
	feedBody := string(feedBodyBytes)
	if feedResp.StatusCode != http.StatusOK || !strings.Contains(feedResp.Header.Get("Content-Type"), "text/calendar") {
		t.Fatalf("unexpected feed response: status=%d ct=%q", feedResp.StatusCode, feedResp.Header.Get("Content-Type"))
	}
	if !strings.Contains(feedBody, "BEGIN:VCALENDAR") || !strings.Contains(feedBody, "SUMMARY:Daily Standup") || !strings.Contains(feedBody, "RRULE:FREQ=DAILY;COUNT=3") || !strings.Contains(feedBody, "EXDATE:") {
		t.Fatalf("feed missing expected ICS fields:\n%s", feedBody)
	}

	// 9. Rotating feed token invalidates old feed URL (404) and activates the new one (200).
	resp, rotatedOut := doJSON(t, client, "PATCH", ts.URL+"/api/v1/native-calendars/"+calID, map[string]any{
		"rotate_feed_token": true,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rotate feed token failed: %d", resp.StatusCode)
	}
	newToken := rotatedOut["feed_token"].(string)
	if newToken == feedToken {
		t.Fatalf("expected rotated feed token to differ")
	}
	oldFeedResp, _ := http.Get(ts.URL + "/api/v1/public/feeds/" + feedToken + ".ics")
	oldFeedResp.Body.Close()
	if oldFeedResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for rotated-out feed token, got %d", oldFeedResp.StatusCode)
	}
	newFeedResp, _ := http.Get(ts.URL + "/api/v1/public/feeds/" + newToken + ".ics")
	newFeedResp.Body.Close()
	if newFeedResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for new feed token, got %d", newFeedResp.StatusCode)
	}

	// 10. RSVP declined updates event RSVP status.
	resp, rsvpOut := doJSON(t, client, "POST", ts.URL+"/api/v1/events/"+evID+"/rsvp", map[string]any{
		"status": "declined",
	}, nil)
	if resp.StatusCode != http.StatusOK || rsvpOut["rsvp_status"] != "declined" {
		t.Fatalf("rsvp failed: code=%d body=%+v", resp.StatusCode, rsvpOut)
	}
}

func TestICSInviteIngestConflictAndRSVPReply(t *testing.T) {
	ts, client := setupTestServer(t)

	// 1. Setup local owner.
	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email": "robert@example.com", "name": "Robert", "slug": "robert",
		"password": "supersecretpassword", "timezone": "America/Chicago",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	// 2. Create an existing busy native event from 2026-06-15 15:00Z to 16:00Z.
	start := time.Date(2026, 6, 15, 15, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	resp, evOut := doJSON(t, client, "POST", ts.URL+"/api/v1/events", map[string]any{
		"title":     "Daily Standup",
		"start_utc": start.Unix(),
		"end_utc":   end.Unix(),
		"timezone":  "UTC",
		"busy":      "busy",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create event failed: %d %+v", resp.StatusCode, evOut)
	}

	// 3. Ingest an overlapping RFC 5545 .ics invite -> detects live conflict with Daily Standup.
	icsPayload := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Test//Mail//EN",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"UID:vmail-invite-42@example.com",
		"SEQUENCE:1",
		"DTSTART:20260615T153000Z",
		"DTEND:20260615T163000Z",
		"SUMMARY:Partner Roadmap Sync",
		"LOCATION:https://meet.google.com/abc-defg-hij",
		"ORGANIZER;CN=Sarah Chen:mailto:sarah@partner.io",
		"ATTENDEE;CN=Robert;PARTSTAT=NEEDS-ACTION:mailto:robert@example.com",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	resp, ingestOut := doJSON(t, client, "POST", ts.URL+"/api/v1/invites/ingest", map[string]any{
		"ics": icsPayload,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest failed: %d %+v", resp.StatusCode, ingestOut)
	}
	if ingestOut["has_conflict"] != true {
		t.Fatalf("expected has_conflict=true, got %+v", ingestOut)
	}
	conflicts := ingestOut["conflicts"].([]any)
	if len(conflicts) != 1 || conflicts[0].(map[string]any)["title"] != "Daily Standup" {
		t.Fatalf("expected conflict with Daily Standup, got %+v", conflicts)
	}
	invite := ingestOut["invite"].(map[string]any)
	if invite["meeting_url"] != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("expected extracted meeting_url, got %+v", invite["meeting_url"])
	}

	// 4. RSVP accepted -> persists into native calendar & returns RFC 5545 METHOD:REPLY .ics.
	resp, rsvpOut := doJSON(t, client, "POST", ts.URL+"/api/v1/invites/rsvp", map[string]any{
		"ics":    icsPayload,
		"status": "accepted",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("invite rsvp failed: %d %+v", resp.StatusCode, rsvpOut)
	}
	if rsvpOut["rsvp_status"] != "accepted" || rsvpOut["organizer_email"] != "sarah@partner.io" {
		t.Fatalf("unexpected rsvp response: %+v", rsvpOut)
	}
	if rsvpOut["reply_subject"] != "Accepted: Partner Roadmap Sync" {
		t.Fatalf("unexpected reply_subject: %+v", rsvpOut["reply_subject"])
	}
	replyICS := rsvpOut["reply_ics"].(string)
	if !strings.Contains(replyICS, "METHOD:REPLY") || !strings.Contains(replyICS, "PARTSTAT=ACCEPTED") || !strings.Contains(replyICS, "UID:vmail-invite-42@example.com") {
		t.Fatalf("reply_ics missing expected RFC 5545 fields:\n%s", replyICS)
	}
	savedEv := rsvpOut["event"].(map[string]any)
	if savedEv["external_event_id"] != "vmail-invite-42@example.com" {
		t.Fatalf("expected saved external_event_id=uid, got %+v", savedEv)
	}

	// 5. Re-ingesting the same invite now reflects existing_event_id and current_rsvp="accepted".
	resp, reIngest := doJSON(t, client, "POST", ts.URL+"/api/v1/invites/ingest", map[string]any{
		"ics": icsPayload,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-ingest failed: %d %+v", resp.StatusCode, reIngest)
	}
	if reIngest["existing_event_id"] == "" || reIngest["current_rsvp"] != "accepted" {
		t.Fatalf("expected existing_event_id and current_rsvp=accepted, got %+v", reIngest)
	}

	// 6. Recurring series + RECURRENCE-ID single-occurrence override must NOT overwrite the series!
	seriesICS := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"UID:weekly-sync-99@example.com",
		"DTSTART:20260706T160000Z",
		"DTEND:20260706T170000Z",
		"RRULE:FREQ=WEEKLY;COUNT=3",
		"SUMMARY:Weekly Sync",
		"ORGANIZER;CN=Sarah:mailto:sarah@partner.io",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")
	resp, seriesOut := doJSON(t, client, "POST", ts.URL+"/api/v1/invites/rsvp", map[string]any{
		"ics":    seriesICS,
		"status": "accepted",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("series rsvp failed: %d %+v", resp.StatusCode, seriesOut)
	}

	// Now accept a RECURRENCE-ID reschedule for occurrence #2 (Jul 13 16:00Z moved to 18:00Z).
	overrideICS := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"UID:weekly-sync-99@example.com",
		"RECURRENCE-ID:20260713T160000Z",
		"DTSTART:20260713T180000Z",
		"DTEND:20260713T190000Z",
		"SUMMARY:Weekly Sync (moved)",
		"ORGANIZER;CN=Sarah:mailto:sarah@partner.io",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")
	resp, overrideOut := doJSON(t, client, "POST", ts.URL+"/api/v1/invites/rsvp", map[string]any{
		"ics":    overrideICS,
		"status": "accepted",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("override rsvp failed: %d %+v", resp.StatusCode, overrideOut)
	}
	if !strings.Contains(overrideOut["reply_ics"].(string), "RECURRENCE-ID:20260713T160000Z") {
		t.Fatalf("reply_ics missing RECURRENCE-ID:\n%s", overrideOut["reply_ics"])
	}
	overrideEv := overrideOut["event"].(map[string]any)
	if overrideEv["external_event_id"] != "weekly-sync-99@example.com#rec:20260713T160000Z" {
		t.Fatalf("unexpected override external_event_id: %+v", overrideEv["external_event_id"])
	}

	// Re-accepting the same RECURRENCE-ID updates in place without duplicating.
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/invites/rsvp", map[string]any{
		"ics":    overrideICS,
		"status": "tentative",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-rsvp override failed: %d", resp.StatusCode)
	}

	// Expanded events across July 2026 should have exactly 3 occurrences:
	// Jul 6 16:00Z (series), Jul 13 18:00Z (moved override, NOT 16:00Z), Jul 20 16:00Z (series).
	qStart := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC).Unix()
	qEnd := time.Date(2026, 7, 31, 23, 59, 0, 0, time.UTC).Unix()
	resp, julOut := doJSON(t, client, "GET", ts.URL+"/api/v1/events?start="+strconv.FormatInt(qStart, 10)+"&end="+strconv.FormatInt(qEnd, 10), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list july events failed: %d", resp.StatusCode)
	}
	julEvs := julOut["events"].([]any)
	if len(julEvs) != 3 {
		t.Fatalf("expected exactly 3 occurrences (2 series + 1 override, no dupes), got %d: %+v", len(julEvs), julEvs)
	}
	foundMoved := false
	for _, raw := range julEvs {
		m := raw.(map[string]any)
		if m["title"] == "Weekly Sync (moved)" && m["rsvp_status"] == "tentative" {
			foundMoved = true
		}
	}
	if !foundMoved {
		t.Fatalf("expected updated tentative override event in expanded list: %+v", julEvs)
	}
}
