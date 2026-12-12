package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/notify"
	"github.com/VisiOffice/visical/internal/store"
)

type capturedSMS struct {
	SID  string
	To   string
	From string
	Body string
}

type capturedEmail struct {
	To      string
	Subject string
	Text    string
}

type memoryMailer struct {
	mu     sync.Mutex
	emails []capturedEmail
}

func (m *memoryMailer) Name() string { return "memory" }

func (m *memoryMailer) Send(_ context.Context, msg notify.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.emails = append(m.emails, capturedEmail{To: msg.To, Subject: msg.Subject, Text: msg.Text})
	return nil
}

func (m *memoryMailer) list() []capturedEmail {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]capturedEmail, len(m.emails))
	copy(out, m.emails)
	return out
}

func TestRoutingFormsWorkflowsAndTwilioSMS(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()

	// Mock Twilio server.
	var smsMu sync.Mutex
	var sentSMS []capturedSMS
	twilioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, _ := r.BasicAuth()
		_ = r.ParseForm()
		smsMu.Lock()
		sentSMS = append(sentSMS, capturedSMS{
			SID:  user,
			To:   r.FormValue("To"),
			From: r.FormValue("From"),
			Body: r.FormValue("Body"),
		})
		smsMu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"sid":"SM_MOCK"}`))
	}))
	defer twilioSrv.Close()

	// Mock Workflow webhook receiver.
	var whMu sync.Mutex
	var whBodies [][]byte
	var whSigs []string
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		whMu.Lock()
		whBodies = append(whBodies, b)
		whSigs = append(whSigs, r.Header.Get("X-VisiCal-Signature"))
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	nowMu := sync.Mutex{}
	// Wednesday 2026-06-10 10:00 UTC so weekday 9-5 business hours slots are open!
	currentNow := time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return currentNow
	}
	setNow := func(tm time.Time) {
		nowMu.Lock()
		defer nowMu.Unlock()
		currentNow = tm
	}

	mailer := &memoryMailer{}
	notifSvc := notify.NewService(st, mailer, notify.ServiceConfig{
		PublicURL: "https://visical.app",
		From:      "VisiCal <noreply@visical.app>",
		Now:       getNow,
	})

	box, err := crypto.NewBox("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewBox: %v", err)
	}

	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)
	authMgr, err := auth.NewManager(ctx, st, auth.Config{PublicOrigin: "http://localhost:8080"})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	srv := New(st, eng, authMgr, Config{
		PublicURL:     "https://visical.app",
		Notify:        notifSvc,
		EncryptionBox: box,
		DefaultTwilio: notify.TwilioConfig{
			AccountSID: "AC_HOSTED_POOL",
			AuthToken:  "hosted_secret",
			FromNumber: "+14155550001",
			BaseURL:    twilioSrv.URL,
			HTTPClient: twilioSrv.Client(),
		},
	})
	srv.nowFunc = getNow
	srv.webhookHTTPClient = whSrv.Client()
	apiSrv := httptest.NewServer(srv.Handler())
	defer apiSrv.Close()

	jar, _ := cookiejar.New(nil)
	authedClient := &http.Client{Jar: jar}
	anonClient := &http.Client{}

	doJSON := func(method, path string, body any, authed bool) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, apiSrv.URL+path, rdr)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		client := anonClient
		if authed {
			client = authedClient
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	// Setup local host account ("alice", UTC) via API.
	code, setupOut := doJSON(http.MethodPost, "/api/v1/auth/setup", map[string]any{
		"email":    "alice@example.com",
		"name":     "Alice Host",
		"slug":     "alice",
		"password": "supersecretpassword",
		"timezone": "UTC",
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("auth/setup HTTP %d: %v", code, setupOut)
	}
	accID := setupOut["account"].(map[string]any)["id"].(string)

	// Find default schedule and create Enterprise Demo event type with a phone question.
	code, schedOut := doJSON(http.MethodGet, "/api/v1/schedules", nil, true)
	if code != http.StatusOK {
		t.Fatalf("list schedules HTTP %d", code)
	}
	schedID := schedOut["schedules"].([]any)[0].(map[string]any)["id"].(string)

	code, etOut := doJSON(http.MethodPost, "/api/v1/event-types", map[string]any{
		"slug":             "enterprise-demo",
		"name":             "Enterprise Demo",
		"duration_min":     30,
		"schedule_id":      schedID,
		"max_advance_days": 60,
		"location_type":    "custom_url",
		"location_value":   "https://meet.visical.app/enterprise",
		"questions": []map[string]any{
			{"id": "q_phone", "label": "Phone number", "type": "text", "required": false},
		},
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create event type HTTP %d: %v", code, etOut)
	}
	etEnterpriseID := etOut["id"].(string)

	// 1. Create a Routing Form and test conditional rules + fallback + prefilled redirect URL.
	code, createdForm := doJSON(http.MethodPost, "/api/v1/routing-forms", map[string]any{
		"name":        "Sales Intake",
		"slug":        "sales-intake",
		"description": "Tell us about your team so we can route you.",
		"fields": []map[string]any{
			{"id": "name", "label": "Full Name", "type": "text", "required": true},
			{"id": "email", "label": "Work Email", "type": "email", "required": true},
			{"id": "size", "label": "Company Size", "type": "select", "required": true, "options": []string{"1-10", "11-50", "50+"}},
			{"id": "notes", "label": "Notes", "type": "textarea", "required": false},
		},
		"rules": []map[string]any{
			{
				"id":            "r_ent",
				"field_id":      "size",
				"operator":      "equals",
				"value":         "50+",
				"action_type":   "event_type",
				"action_target": etEnterpriseID,
			},
			{
				"id":            "r_vip",
				"field_id":      "notes",
				"operator":      "contains",
				"value":         "urgent",
				"action_type":   "url",
				"action_target": "https://example.com/vip-line",
			},
		},
		"fallback_action_type":   "message",
		"fallback_action_target": "Thanks! Check out our self-serve docs.",
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("create routing form HTTP %d: %v", code, createdForm)
	}
	formID := createdForm["id"].(string)

	// Fetch public routing form.
	code, pubForm := doJSON(http.MethodGet, "/api/v1/public/routing/alice/sales-intake", nil, false)
	if code != http.StatusOK || pubForm["form"] == nil {
		t.Fatalf("public routing form HTTP %d: %v", code, pubForm)
	}

	// Submit matching rule #1 -> event_type redirect with prefilled name & email.
	code, sub1 := doJSON(http.MethodPost, "/api/v1/public/routing/alice/sales-intake/submit", map[string]any{
		"answers": map[string]string{
			"name":  "Bob Buyer",
			"email": "bob@acme.io",
			"size":  "50+",
		},
	}, false)
	if code != http.StatusOK {
		t.Fatalf("submit routing #1 HTTP %d: %v", code, sub1)
	}
	if sub1["matched_rule_id"] != "r_ent" || sub1["action_type"] != "event_type" {
		t.Fatalf("unexpected route #1: %v", sub1)
	}
	redir := sub1["redirect_url"].(string)
	if !strings.HasPrefix(redir, "https://visical.app/alice/enterprise-demo?") ||
		!strings.Contains(redir, "email=bob%40acme.io") ||
		!strings.Contains(redir, "name=Bob+Buyer") {
		t.Fatalf("unexpected prefilled redirect_url: %q", redir)
	}

	// Submit matching rule #2 (contains "urgent") -> external URL.
	code, sub2 := doJSON(http.MethodPost, "/api/v1/public/routing/alice/sales-intake/submit", map[string]any{
		"answers": map[string]string{
			"name":  "Carol",
			"email": "carol@acme.io",
			"size":  "1-10",
			"notes": "This is URGENT please",
		},
	}, false)
	if code != http.StatusOK || sub2["matched_rule_id"] != "r_vip" || sub2["redirect_url"] != "https://example.com/vip-line" {
		t.Fatalf("unexpected route #2: %v", sub2)
	}

	// Submit matching neither rule -> fallback message.
	code, sub3 := doJSON(http.MethodPost, "/api/v1/public/routing/alice/sales-intake/submit", map[string]any{
		"answers": map[string]string{
			"name":  "Dave",
			"email": "dave@acme.io",
			"size":  "1-10",
		},
	}, false)
	if code != http.StatusOK || sub3["action_type"] != "message" || sub3["message"] != "Thanks! Check out our self-serve docs." {
		t.Fatalf("unexpected fallback route: %v", sub3)
	}

	// Verify submissions recorded.
	code, subsResp := doJSON(http.MethodGet, "/api/v1/routing-forms/"+formID+"/submissions", nil, true)
	if code != http.StatusOK || len(subsResp["submissions"].([]any)) != 3 {
		t.Fatalf("expected 3 submissions, got HTTP %d: %v", code, subsResp)
	}

	// 2. Test SMS Settings: hosted allowance cap -> then BYO encrypted Twilio credentials.
	_ = st.UpsertSMSSettings(ctx, &store.SMSSettings{
		AccountID:       accID,
		HostPhone:       "+14155559999",
		SMSMonthlyLimit: 1,
	}, store.Actor{Type: "test", ID: "test"})
	code, _ = doJSON(http.MethodPost, "/api/v1/sms-settings/test", map[string]any{"body": "First hosted SMS"}, true)
	if code != http.StatusOK {
		t.Fatalf("first hosted test SMS failed: HTTP %d", code)
	}
	// Second hosted SMS should hit monthly allowance cap.
	code, capErr := doJSON(http.MethodPost, "/api/v1/sms-settings/test", map[string]any{"body": "Over cap"}, true)
	if code != http.StatusBadGateway || !strings.Contains(capErr["error"].(string), "monthly included SMS allowance") {
		t.Fatalf("expected monthly SMS allowance error, got HTTP %d: %v", code, capErr)
	}

	// Now configure BYO Twilio credentials -> encrypted at rest, masked on GET, unlimited sends.
	code, smsCfg := doJSON(http.MethodPut, "/api/v1/sms-settings", map[string]any{
		"twilio_account_sid": "AC_BYO_ACCOUNT",
		"twilio_auth_token":  "byo_secret_token",
		"twilio_from_number": "(415) 555-0200",
		"host_phone":         "(415) 555-9999",
	}, true)
	if code != http.StatusOK {
		t.Fatalf("PUT sms-settings HTTP %d: %v", code, smsCfg)
	}
	smsObj := smsCfg["sms_settings"].(map[string]any)
	if smsObj["has_twilio_auth_token"] != true || smsObj["using_byo_twilio"] != true {
		t.Fatalf("expected BYO Twilio active, got %v", smsObj)
	}
	if _, leaked := smsObj["twilio_auth_token"]; leaked {
		t.Fatalf("twilio_auth_token must never be returned in GET/PUT response")
	}
	code, _ = doJSON(http.MethodPost, "/api/v1/sms-settings/test", map[string]any{"body": "BYO works"}, true)
	if code != http.StatusOK {
		t.Fatalf("BYO test SMS failed: HTTP %d", code)
	}
	smsMu.Lock()
	if len(sentSMS) != 2 || sentSMS[0].SID != "AC_HOSTED_POOL" || sentSMS[1].SID != "AC_BYO_ACCOUNT" {
		smsMu.Unlock()
		t.Fatalf("unexpected Twilio calls: %+v", sentSMS)
	}
	smsMu.Unlock()

	// 3. Create Workflows across triggers (booking_created, before_start, after_end, booking_cancelled, booking_no_show).
	whSecret := "wf_super_secret"
	createWF := func(payload map[string]any) string {
		c, res := doJSON(http.MethodPost, "/api/v1/workflows", payload, true)
		if c != http.StatusCreated {
			t.Fatalf("create workflow HTTP %d: %v", c, res)
		}
		return res["id"].(string)
	}
	createWF(map[string]any{
		"name":         "Welcome Email",
		"trigger_type": "booking_created",
		"action_type":  "email_invitee",
		"subject":      "Welcome {{invitee_name}} to {{event_name}}",
		"body":         "Hi {{invitee_name}}, join at {{meeting_url}}",
	})
	createWF(map[string]any{
		"name":           "CRM Webhook",
		"trigger_type":   "booking_created",
		"action_type":    "webhook",
		"webhook_url":    whSrv.URL + "/hook",
		"webhook_secret": whSecret,
	})
	createWF(map[string]any{
		"name":         "1h SMS Reminder",
		"trigger_type": "before_start",
		"offset_min":   60,
		"action_type":  "sms_invitee",
		"body":         "Reminder: {{event_name}} with {{host_name}} soon!",
	})
	createWF(map[string]any{
		"name":         "Post-call Thank You",
		"trigger_type": "after_end",
		"offset_min":   15,
		"action_type":  "email_invitee",
		"subject":      "Thanks for meeting, {{invitee_name}}!",
		"body":         "Great chatting about {{event_name}}.",
	})
	createWF(map[string]any{
		"name":         "Cancel Host SMS",
		"trigger_type": "booking_cancelled",
		"action_type":  "sms_host",
		"body":         "{{invitee_name}} cancelled {{event_name}}",
	})
	createWF(map[string]any{
		"name":         "No-Show Follow-up",
		"trigger_type": "booking_no_show",
		"action_type":  "email_invitee",
		"subject":      "Missed you at {{event_name}}",
		"body":         "Rebook anytime!",
	})

	// 4. Book a meeting 3 hours in the future (13:00 UTC on Wed 2026-06-10) -> triggers booking_created email + signed webhook immediately, schedules before_start & after_end.
	start1 := getNow().Add(3 * time.Hour).Unix()
	code, booking1 := doJSON(http.MethodPost, "/api/v1/public/events/alice/enterprise-demo/bookings", map[string]any{
		"owner_slug":       "alice",
		"event_slug":       "enterprise-demo",
		"start_utc":        start1,
		"invitee_name":     "Elena Prospect",
		"invitee_email":    "elena@prospect.io",
		"invitee_timezone": "UTC",
		"answers":          map[string]string{"q_phone": "(415) 555-7777"},
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("public book #1 HTTP %d: %v", code, booking1)
	}
	b1ID := booking1["id"].(string)

	// Verify booking_created email & HMAC-signed webhook fired.
	foundWelcome := false
	for _, em := range mailer.list() {
		if em.To == "elena@prospect.io" && em.Subject == "Welcome Elena Prospect to Enterprise Demo" && strings.Contains(em.Text, "https://meet.visical.app/enterprise") {
			foundWelcome = true
		}
	}
	if !foundWelcome {
		t.Fatalf("expected welcome workflow email, got %+v", mailer.list())
	}
	whMu.Lock()
	if len(whBodies) != 1 {
		whMu.Unlock()
		t.Fatalf("expected 1 workflow webhook delivery, got %d", len(whBodies))
	}
	mac := hmac.New(sha256.New, []byte(whSecret))
	mac.Write(whBodies[0])
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if whSigs[0] != wantSig {
		whMu.Unlock()
		t.Fatalf("webhook signature = %q, want %q", whSigs[0], wantSig)
	}
	whMu.Unlock()

	// Advance clock to 30m before start -> ProcessDueWorkflowRuns should fire 1h SMS reminder!
	setNow(time.Unix(start1-30*60, 0).UTC())
	processed, err := srv.ProcessDueWorkflowRuns(ctx)
	if err != nil || processed != 1 {
		t.Fatalf("ProcessDueWorkflowRuns (before_start) = %d, err=%v", processed, err)
	}
	smsMu.Lock()
	lastSMS := sentSMS[len(sentSMS)-1]
	smsMu.Unlock()
	if lastSMS.To != "+14155557777" || !strings.Contains(lastSMS.Body, "Enterprise Demo with Alice Host") {
		t.Fatalf("unexpected before_start SMS: %+v", lastSMS)
	}

	// Advance clock to 20m after end -> ProcessDueWorkflowRuns should fire after_end follow-up email!
	setNow(time.Unix(start1+30*60+20*60, 0).UTC())
	processed, err = srv.ProcessDueWorkflowRuns(ctx)
	if err != nil || processed != 1 {
		t.Fatalf("ProcessDueWorkflowRuns (after_end) = %d, err=%v", processed, err)
	}
	foundFollowUp := false
	for _, em := range mailer.list() {
		if em.Subject == "Thanks for meeting, Elena Prospect!" {
			foundFollowUp = true
		}
	}
	if !foundFollowUp {
		t.Fatalf("expected after_end follow-up email, got %+v", mailer.list())
	}

	// Mark booking #1 no-show -> fires booking_no_show workflow email.
	code, _ = doJSON(http.MethodPost, "/api/v1/bookings/"+b1ID+"/no-show", map[string]any{"no_show": true}, true)
	if code != http.StatusOK {
		t.Fatalf("mark no-show HTTP %d", code)
	}
	foundNoShow := false
	for _, em := range mailer.list() {
		if em.Subject == "Missed you at Enterprise Demo" {
			foundNoShow = true
		}
	}
	if !foundNoShow {
		t.Fatalf("expected no-show workflow email, got %+v", mailer.list())
	}

	// 5. Book meeting #2 (next day 14:00 UTC) and immediately cancel -> cancels pending before_start/after_end runs & fires booking_cancelled SMS to host!
	start2 := time.Date(2026, 6, 11, 14, 0, 0, 0, time.UTC).Unix()
	code, booking2 := doJSON(http.MethodPost, "/api/v1/public/events/alice/enterprise-demo/bookings", map[string]any{
		"owner_slug":       "alice",
		"event_slug":       "enterprise-demo",
		"start_utc":        start2,
		"invitee_name":     "Frank Canceller",
		"invitee_email":    "frank@prospect.io",
		"invitee_timezone": "UTC",
	}, false)
	if code != http.StatusCreated {
		t.Fatalf("public book #2 HTTP %d: %v", code, booking2)
	}
	b2ID := booking2["id"].(string)
	code, _ = doJSON(http.MethodPost, "/api/v1/bookings/"+b2ID+"/cancel", map[string]any{"reason": "conflict"}, true)
	if code != http.StatusOK {
		t.Fatalf("cancel booking #2 HTTP %d", code)
	}
	smsMu.Lock()
	cancelSMS := sentSMS[len(sentSMS)-1]
	smsMu.Unlock()
	if cancelSMS.To != "+14155559999" || !strings.Contains(cancelSMS.Body, "Frank Canceller cancelled Enterprise Demo") {
		t.Fatalf("unexpected booking_cancelled host SMS: %+v", cancelSMS)
	}

	// Advancing clock far into the future should execute 0 due runs (all pending runs for booking #2 were cancelled).
	setNow(time.Unix(start2+24*3600, 0).UTC())
	processed, err = srv.ProcessDueWorkflowRuns(ctx)
	if err != nil || processed != 0 {
		t.Fatalf("expected 0 due runs after cancellation, got %d (err=%v)", processed, err)
	}

	// Verify workflow runs list API returns recorded runs.
	code, runsResp := doJSON(http.MethodGet, "/api/v1/workflow-runs", nil, true)
	if code != http.StatusOK || len(runsResp["workflow_runs"].([]any)) < 6 {
		t.Fatalf("expected >= 6 workflow runs, got HTTP %d: %v", code, runsResp)
	}
}
