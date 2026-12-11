package server_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSlotOffersLifecycleAndAutoHolds(t *testing.T) {
	ts, client := setupTestServer(t)

	// Setup account
	resp, _ := doJSON(t, client, "POST", ts.URL+"/api/v1/auth/setup", map[string]any{
		"email":    "robert@example.com",
		"password": "correct-horse-battery-staple",
		"name":     "Robert O'Neill",
		"slug":     "robert",
		"timezone": "America/Chicago",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}

	loc, _ := time.LoadLocation("America/Chicago")
	baseDay := time.Now().In(loc).AddDate(0, 0, 3)
	// Window 1: 2:00 PM - 4:15 PM CST
	w1Start := time.Date(baseDay.Year(), baseDay.Month(), baseDay.Day(), 14, 0, 0, 0, loc).Unix()
	w1End := time.Date(baseDay.Year(), baseDay.Month(), baseDay.Day(), 16, 15, 0, 0, loc).Unix()
	// Window 2 (next day): 1:15 PM - 3:45 PM CST
	day2 := baseDay.AddDate(0, 0, 1)
	w2Start := time.Date(day2.Year(), day2.Month(), day2.Day(), 13, 15, 0, 0, loc).Unix()
	w2End := time.Date(day2.Year(), day2.Month(), day2.Day(), 15, 45, 0, 0, loc).Unix()

	// Create a real conflicting busy event during 2:00 PM - 2:30 PM on day 1
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/events", map[string]any{
		"title":     "Existing Sync",
		"start_utc": w1Start,
		"end_utc":   w1Start + 30*60,
		"timezone":  "America/Chicago",
		"busy":      "busy",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create conflicting event failed: %d", resp.StatusCode)
	}

	// 1. Create a Slot Offer with auto-holds enabled (even with hold_busy="busy", own holds must NOT block own offer!)
	resp, offerResp := doJSON(t, client, "POST", ts.URL+"/api/v1/slot-offers", map[string]any{
		"title":        "Robert O'Neill <> {{invitee_name}}",
		"duration_min": 30,
		"timezone":     "America/Chicago",
		"windows": []map[string]int64{
			{"start_utc": w1Start, "end_utc": w1End},
			{"start_utc": w2Start, "end_utc": w2End},
		},
		"invitee_name":  "Alex Rivera",
		"invitee_email": "alex@acme.test",
		"link_style":    "plaintext_url",
		"date_format":   "default",
		"create_holds":  true,
		"hold_title":    "Hold for Alex",
		"hold_color":    "#0ea5e9",
		"hold_busy":     "busy",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create slot offer failed: %d %+v", resp.StatusCode, offerResp)
	}

	offerObj := offerResp["slot_offer"].(map[string]any)
	token := offerObj["token"].(string)
	bookingURL := offerResp["url"].(string)
	formatted := offerResp["text"].(string)
	if int(offerResp["holds_created"].(float64)) != 2 {
		t.Fatalf("expected 2 holds created, got %+v", offerResp)
	}
	if !strings.HasPrefix(bookingURL, "https://visical.app/t/robert/30-min-") {
		t.Fatalf("unexpected booking URL: %q", bookingURL)
	}
	if !strings.Contains(formatted, "Do any of these times (") ||
		!strings.Contains(formatted, "• 2pm - 4:15pm") ||
		!strings.Contains(formatted, "• 1:15pm - 3:45pm") ||
		!strings.Contains(formatted, bookingURL) {
		t.Fatalf("unexpected Vimcal formatted output:\n%s", formatted)
	}

	// Verify the 2 Hold events exist on the calendar with custom hold color
	resp, evList := doJSON(t, client, "GET", ts.URL+"/api/v1/events?start="+itoa64(w1Start-3600)+"&end="+itoa64(w2End+3600), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list events failed: %d", resp.StatusCode)
	}
	holdCount := 0
	for _, raw := range evList["events"].([]any) {
		ev := raw.(map[string]any)
		if ev["title"] == "Hold for Alex" {
			holdCount++
			if ev["calendar_color"] != "#0ea5e9" {
				t.Fatalf("expected custom hold color #0ea5e9, got %v", ev["calendar_color"])
			}
		}
	}
	if holdCount != 2 {
		t.Fatalf("expected 2 hold events on calendar, found %d", holdCount)
	}

	// 2. Public GET should return open slots: w1Start (2:00pm) is blocked by Existing Sync,
	//    but w1Start+30m (2:30pm) and day 2 (1:15pm) MUST be open (own holds ignored!).
	pubClient := &http.Client{}
	resp, pubOffer := doJSON(t, pubClient, "GET", ts.URL+"/api/v1/public/slot-offers/robert/"+token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("public get slot offer failed: %d %+v", resp.StatusCode, pubOffer)
	}
	pubSlots := pubOffer["slots"].([]any)
	hasBlockedStart := false
	hasOpenAfterConflict := false
	for _, raw := range pubSlots {
		sl := raw.(map[string]any)
		st := int64(sl["start_utc"].(float64))
		if st == w1Start {
			hasBlockedStart = true
		}
		if st == w1Start+30*60 {
			hasOpenAfterConflict = true
		}
	}
	if hasBlockedStart {
		t.Fatalf("expected 2:00pm slot to be blocked by Existing Sync")
	}
	if !hasOpenAfterConflict {
		t.Fatalf("expected 2:30pm slot to be open (own holds must not self-block)")
	}

	// 3. Invitee books 2:30pm! Should resolve title, create confirmed event, and auto-release BOTH holds.
	chosenStart := w1Start + 30*60
	resp, booked := doJSON(t, pubClient, "POST", ts.URL+"/api/v1/public/slot-offers/robert/"+token+"/book", map[string]any{
		"start_utc":        chosenStart,
		"invitee_name":     "Alex Rivera",
		"invitee_email":    "alex@acme.test",
		"invitee_timezone": "America/Chicago",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("book slot offer failed: %d %+v", resp.StatusCode, booked)
	}
	if booked["title"] != "Robert O'Neill <> Alex Rivera" {
		t.Fatalf("expected resolved title, got %v", booked["title"])
	}
	if int(booked["holds_released"].(float64)) != 2 {
		t.Fatalf("expected 2 holds auto-released on booking, got %+v", booked)
	}

	// Verify holds are GONE and the confirmed meeting IS on the calendar
	resp, evListAfter := doJSON(t, client, "GET", ts.URL+"/api/v1/events?start="+itoa64(w1Start-3600)+"&end="+itoa64(w2End+3600), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list events after booking failed: %d", resp.StatusCode)
	}
	holdsLeft := 0
	foundBooked := false
	for _, raw := range evListAfter["events"].([]any) {
		ev := raw.(map[string]any)
		if ev["title"] == "Hold for Alex" {
			holdsLeft++
		}
		if ev["title"] == "Robert O'Neill <> Alex Rivera" {
			foundBooked = true
		}
	}
	if holdsLeft != 0 {
		t.Fatalf("expected 0 holds remaining after booking, found %d", holdsLeft)
	}
	if !foundBooked {
		t.Fatalf("expected booked event on calendar after slot offer booking")
	}

	// 4. Second booking attempt on the same token must return 410 Gone
	resp, _ = doJSON(t, pubClient, "POST", ts.URL+"/api/v1/public/slot-offers/robert/"+token+"/book", map[string]any{
		"start_utc":     w2Start,
		"invitee_name":  "Someone Else",
		"invitee_email": "else@acme.test",
	}, nil)
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone on second booking, got %d", resp.StatusCode)
	}

	// 5. Create another offer with ignore_all_conflicts=true + holds, then manually release it
	resp, offer2 := doJSON(t, client, "POST", ts.URL+"/api/v1/slot-offers", map[string]any{
		"duration_min":         30,
		"timezone":             "America/Chicago",
		"windows":              []map[string]int64{{"start_utc": w1Start, "end_utc": w1End}},
		"link_style":           "plaintext_only",
		"date_format":          "24h",
		"ignore_all_conflicts": true,
		"create_holds":         true,
		"hold_title":           "Temp Hold 2",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second slot offer failed: %d %+v", resp.StatusCode, offer2)
	}
	if strings.Contains(offer2["text"].(string), "https://") {
		t.Fatalf("plaintext_only should omit URL, got:\n%s", offer2["text"].(string))
	}
	if !strings.Contains(offer2["text"].(string), "14:00 - 16:15") {
		t.Fatalf("24h format should contain 14:00 - 16:15, got:\n%s", offer2["text"].(string))
	}
	offer2ID := offer2["slot_offer"].(map[string]any)["id"].(string)
	offer2Tok := offer2["slot_offer"].(map[string]any)["token"].(string)

	// With ignore_all_conflicts=true, w1Start MUST be open despite Existing Sync
	resp, pubOffer2 := doJSON(t, pubClient, "GET", ts.URL+"/api/v1/public/slot-offers/robert/"+offer2Tok, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("public get offer2 failed: %d", resp.StatusCode)
	}
	foundStart := false
	for _, raw := range pubOffer2["slots"].([]any) {
		if int64(raw.(map[string]any)["start_utc"].(float64)) == w1Start {
			foundStart = true
		}
	}
	if !foundStart {
		t.Fatalf("expected w1Start open when ignore_all_conflicts=true")
	}

	// Release via DELETE and confirm hold is deleted
	resp, delOut := doJSON(t, client, "DELETE", ts.URL+"/api/v1/slot-offers/"+offer2ID, nil, nil)
	if resp.StatusCode != http.StatusOK || int(delOut["holds_released"].(float64)) != 1 {
		t.Fatalf("expected 1 hold released on DELETE, got %d %+v", resp.StatusCode, delOut)
	}

	// 6. Reject offering windows in the past
	pastStart := time.Now().Add(-2 * time.Hour).Unix()
	pastEnd := time.Now().Add(-1 * time.Hour).Unix()
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/slot-offers", map[string]any{
		"duration_min": 30,
		"timezone":     "America/Chicago",
		"windows":      []map[string]int64{{"start_utc": pastStart, "end_utc": pastEnd}},
	}, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for past window, got %d", resp.StatusCode)
	}

	// 7. Calendar preferences persistence + internal_domains powering ignore_internal_conflicts
	resp, updatedMe := doJSON(t, client, "PATCH", ts.URL+"/api/v1/me", map[string]any{
		"calendar_prefs": map[string]any{
			"event_layout":         "overlap",
			"zoom":                 75,
			"show_week_numbers":    true,
			"dim_past_events":      false,
			"merge_duplicates":     true,
			"hide_weekends":        true,
			"show_declined_events": true,
			"default_meeting_min":  45,
			"speedy_meetings":      true,
			"internal_domains":     []string{"@RegAtlas.app", "partner@ally.io"},
		},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /api/v1/me calendar_prefs failed: %d %+v", resp.StatusCode, updatedMe)
	}
	cp := updatedMe["calendar_prefs"].(map[string]any)
	if cp["event_layout"] != "overlap" || int(cp["zoom"].(float64)) != 75 || cp["speedy_meetings"] != true || cp["dim_past_events"] != false {
		t.Fatalf("unexpected persisted calendar_prefs: %+v", cp)
	}

	// Create an internal event (attendee @regatlas.app) on day 2 at w2Start, and an external event at w2Start+1h
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/events", map[string]any{
		"title":     "Internal Standup",
		"start_utc": w2Start,
		"end_utc":   w2Start + 30*60,
		"timezone":  "America/Chicago",
		"busy":      "busy",
		"attendees": []map[string]string{{"name": "Johnny", "email": "johnny@regatlas.app"}},
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create internal event failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, client, "POST", ts.URL+"/api/v1/events", map[string]any{
		"title":     "External Customer Call",
		"start_utc": w2Start + 60*60,
		"end_utc":   w2Start + 90*60,
		"timezone":  "America/Chicago",
		"busy":      "busy",
		"attendees": []map[string]string{{"name": "Client", "email": "client@outside.org"}},
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create external event failed: %d", resp.StatusCode)
	}

	resp, offer3 := doJSON(t, client, "POST", ts.URL+"/api/v1/slot-offers", map[string]any{
		"duration_min":              30,
		"timezone":                  "America/Chicago",
		"windows":                   []map[string]int64{{"start_utc": w2Start, "end_utc": w2End}},
		"ignore_internal_conflicts": true,
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create offer3 failed: %d %+v", resp.StatusCode, offer3)
	}
	offer3Tok := offer3["slot_offer"].(map[string]any)["token"].(string)
	resp, pubOffer3 := doJSON(t, pubClient, "GET", ts.URL+"/api/v1/public/slot-offers/robert/"+offer3Tok, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get pubOffer3 failed: %d", resp.StatusCode)
	}
	hasInternalSlot := false
	hasExternalSlot := false
	for _, raw := range pubOffer3["slots"].([]any) {
		st := int64(raw.(map[string]any)["start_utc"].(float64))
		if st == w2Start {
			hasInternalSlot = true
		}
		if st == w2Start+60*60 {
			hasExternalSlot = true
		}
	}
	if !hasInternalSlot {
		t.Fatalf("expected internal @regatlas.app conflict to be ignored")
	}
	if hasExternalSlot {
		t.Fatalf("expected external @outside.org conflict to still block slot")
	}
}

func itoa64(v int64) string {
	return time.Unix(v, 0).UTC().Format(time.RFC3339)
}
