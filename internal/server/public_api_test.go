package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

type pubAPIEnv struct {
	t      *testing.T
	ctx    context.Context
	st     store.Store
	srv    *server.Server
	ts     *httptest.Server
	token  string
	now    time.Time
	nowMu  sync.Mutex
	accID  string
	etID   string
}

func newPublicAPIEnv(t *testing.T, production bool) *pubAPIEnv {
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
	srv := server.New(st, eng, authMgr, server.Config{
		PublicURL:  "http://localhost:8080",
		Production: production,
	})
	env := &pubAPIEnv{
		t:   t,
		ctx: ctx,
		st:  st,
		srv: srv,
		now: time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC),
	}
	srv.SetNowFunc(func() time.Time {
		env.nowMu.Lock()
		defer env.nowMu.Unlock()
		return env.now
	})
	env.ts = httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		env.ts.Close()
		eng.Close(ctx)
		st.Close()
	})

	// Setup account + act agent token.
	acc, err := authMgr.FindOrProvisionAccount(ctx, "local", "owner", "dev@example.com", "Dev Host")
	if err != nil {
		t.Fatalf("provision account: %v", err)
	}
	env.accID = acc.ID
	ets, _ := st.ListEventTypes(ctx, store.OwnerAccount, acc.ID)
	if len(ets) > 0 {
		env.etID = ets[0].ID
	}
	rawTok := "vcal_public_api_test_token_0123456789"
	tok := &store.AgentToken{
		AccountID: acc.ID,
		Name:      "Test Act Token",
		TokenHash: auth.HashToken(rawTok),
		Scope:     store.ScopeAct,
	}
	if err := st.CreateAgentToken(ctx, tok, store.Actor{Type: "host", ID: acc.ID, AccountID: acc.ID}); err != nil {
		t.Fatalf("CreateAgentToken: %v", err)
	}
	env.token = rawTok
	return env
}

func (e *pubAPIEnv) advance(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func (e *pubAPIEnv) req(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, r)
	if err != nil {
		e.t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("Do %s %s: %v", method, path, err)
	}
	rawResp, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var parsed map[string]any
	_ = json.Unmarshal(rawResp, &parsed)
	return resp, parsed, string(rawResp)
}

func TestUnifiedCalendarsAndPublicOpenAPI(t *testing.T) {
	env := newPublicAPIEnv(t, false)

	// Attach a synced Google connection + calendar alongside default native calendar.
	conn := &store.Connection{
		AccountID:       env.accID,
		Provider:        "google",
		ProviderEmail:   "dev@gmail.com",
		EncryptedTokens: "enc",
		Status:          "active",
	}
	if err := env.st.CreateConnection(env.ctx, conn, store.Actor{Type: "host", ID: env.accID, AccountID: env.accID}); err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	if err := env.st.UpsertCalendar(env.ctx, &store.Calendar{
		ConnectionID:   conn.ID,
		ExternalID:     "primary",
		Name:           "Google Primary",
		CheckConflicts: true,
		WriteBookings:  true,
	}); err != nil {
		t.Fatalf("UpsertCalendar: %v", err)
	}

	resp, out, _ := env.req(http.MethodGet, "/api/v1/calendars", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/calendars failed: %d %+v", resp.StatusCode, out)
	}
	cals, _ := out["calendars"].([]any)
	if len(cals) != 2 {
		t.Fatalf("expected 2 unified calendars (1 native + 1 google), got %d: %+v", len(cals), cals)
	}
	sources := map[string]bool{}
	for _, c := range cals {
		m := c.(map[string]any)
		sources[m["source"].(string)] = true
	}
	if !sources["native"] || !sources["google"] {
		t.Fatalf("expected both native and google sources, got %+v", sources)
	}

	// GET /openapi.yaml filters internal routes; ?include_internal=1 keeps them.
	pubResp, _, pubRaw := env.req(http.MethodGet, "/openapi.yaml", nil, nil)
	if pubResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /openapi.yaml: %d", pubResp.StatusCode)
	}
	if strings.Contains(pubRaw, "/api/v1/auth/login") || !strings.Contains(pubRaw, "/api/v1/calendars") {
		t.Fatalf("public /openapi.yaml should omit /api/v1/auth/login and include /api/v1/calendars")
	}
	fullResp, _, fullRaw := env.req(http.MethodGet, "/openapi.yaml?include_internal=1", nil, nil)
	if fullResp.StatusCode != http.StatusOK || !strings.Contains(fullRaw, "/api/v1/auth/login") {
		t.Fatalf("full /openapi.yaml?include_internal=1 should include internal routes")
	}
}

func TestPublicAPIHardeningErrorEnvelopePaginationIdempotencyRateLimit(t *testing.T) {
	env := newPublicAPIEnv(t, false)

	// 1. Structured error envelope + X-Request-Id echo.
	errResp, errBody, _ := env.req(http.MethodGet, "/api/v1/events/ev_nonexistent", nil, map[string]string{
		"X-Request-Id": "req_custom_trace_42",
	})
	if errResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", errResp.StatusCode)
	}
	if errResp.Header.Get("X-Request-Id") != "req_custom_trace_42" || errBody["request_id"] != "req_custom_trace_42" || errBody["error_code"] != "not_found" {
		t.Fatalf("unexpected structured error response: header=%q body=%+v", errResp.Header.Get("X-Request-Id"), errBody)
	}

	// 2. Idempotency-Key on POST /api/v1/events.
	baseStart := time.Date(2026, 7, 11, 14, 0, 0, 0, time.UTC).Unix()
	evPayload := map[string]any{
		"title":     "Idempotent Event",
		"start_utc": baseStart,
		"end_utc":   baseStart + 1800,
	}
	r1, b1, _ := env.req(http.MethodPost, "/api/v1/events", evPayload, map[string]string{
		"Idempotency-Key": "idem-ev-1",
	})
	if r1.StatusCode != http.StatusCreated {
		t.Fatalf("first create_event failed: %d %+v", r1.StatusCode, b1)
	}
	r2, b2, _ := env.req(http.MethodPost, "/api/v1/events", evPayload, map[string]string{
		"Idempotency-Key": "idem-ev-1",
	})
	if r2.StatusCode != http.StatusCreated || r2.Header.Get("Idempotent-Replayed") != "true" || b2["id"] != b1["id"] {
		t.Fatalf("expected replayed 201 with same id, got status=%d header=%q b1=%v b2=%v", r2.StatusCode, r2.Header.Get("Idempotent-Replayed"), b1["id"], b2["id"])
	}
	// Same key with different payload -> 409 idempotency_conflict.
	rConflict, bConflict, _ := env.req(http.MethodPost, "/api/v1/events", map[string]any{
		"title":     "Different Title",
		"start_utc": baseStart,
		"end_utc":   baseStart + 1800,
	}, map[string]string{
		"Idempotency-Key": "idem-ev-1",
	})
	if rConflict.StatusCode != http.StatusConflict || bConflict["error_code"] != "idempotency_conflict" {
		t.Fatalf("expected 409 idempotency_conflict, got %d %+v", rConflict.StatusCode, bConflict)
	}

	// 3. Create 2 more events and verify cursor pagination on GET /api/v1/events.
	for i := 1; i <= 2; i++ {
		st := baseStart + int64(i*3600)
		cr, cb, _ := env.req(http.MethodPost, "/api/v1/events", map[string]any{
			"title":     "Paged Event",
			"start_utc": st,
			"end_utc":   st + 1800,
		}, nil)
		if cr.StatusCode != http.StatusCreated {
			t.Fatalf("create paged event %d: %d %+v", i, cr.StatusCode, cb)
		}
	}
	q := "start=2026-07-11T00:00:00Z&end=2026-07-12T00:00:00Z&limit=2"
	p1Resp, p1, _ := env.req(http.MethodGet, "/api/v1/events?"+q, nil, nil)
	if p1Resp.StatusCode != http.StatusOK || len(p1["events"].([]any)) != 2 || p1["has_more"] != true || p1["next_cursor"] == "" {
		t.Fatalf("page 1 mismatch: %d %+v", p1Resp.StatusCode, p1)
	}
	p2Resp, p2, _ := env.req(http.MethodGet, "/api/v1/events?"+q+"&cursor="+p1["next_cursor"].(string), nil, nil)
	if p2Resp.StatusCode != http.StatusOK || len(p2["events"].([]any)) != 1 || p2["has_more"] != false {
		t.Fatalf("page 2 mismatch: %d %+v", p2Resp.StatusCode, p2)
	}

	// 4. Rate limiting headers & 429 rate_limited.
	env.srv.SetAPIRateLimit(2, time.Minute)
	rl1, _, _ := env.req(http.MethodGet, "/api/v1/me", nil, nil)
	rl2, _, _ := env.req(http.MethodGet, "/api/v1/me", nil, nil)
	rl3, rl3Body, _ := env.req(http.MethodGet, "/api/v1/me", nil, nil)
	if rl1.StatusCode != http.StatusOK || rl1.Header.Get("X-RateLimit-Limit") != "2" || rl1.Header.Get("X-RateLimit-Remaining") != "1" {
		t.Fatalf("unexpected rate limit headers on req 1: %v", rl1.Header)
	}
	if rl2.StatusCode != http.StatusOK || rl2.Header.Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("unexpected rate limit headers on req 2: %v", rl2.Header)
	}
	if rl3.StatusCode != http.StatusTooManyRequests || rl3Body["error_code"] != "rate_limited" || rl3.Header.Get("Retry-After") == "" {
		t.Fatalf("expected 429 rate_limited with Retry-After, got %d %+v header=%v", rl3.StatusCode, rl3Body, rl3.Header)
	}
}

func TestWebhooksExpandedEventsTestPingBackoffAndSSRF(t *testing.T) {
	// 1. SSRF URL validation in production vs dev.
	for _, bad := range []string{
		"http://hooks.example.com/cb",
		"https://localhost/cb",
		"https://127.0.0.1/cb",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.5/hook",
		"https://internal.local/hook",
	} {
		if err := server.ValidateWebhookURL(bad, true); err == nil {
			t.Errorf("expected production SSRF rejection for %q", bad)
		}
	}
	if err := server.ValidateWebhookURL("https://hooks.example.com/visical", true); err != nil {
		t.Errorf("expected valid production HTTPS webhook URL to pass, got %v", err)
	}

	// 2. Signature verification & replay tolerance.
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	payload := []byte(`{"event":"webhook.test"}`)
	sig := server.SignWebhookPayload("whsec_abc", now.Unix(), payload)
	if !server.VerifyWebhookSignature("whsec_abc", sig, payload, now.Add(2*time.Minute), 5*time.Minute) {
		t.Fatalf("valid signature should verify within tolerance")
	}
	if server.VerifyWebhookSignature("whsec_abc", sig, payload, now.Add(10*time.Minute), 5*time.Minute) {
		t.Fatalf("expired signature outside 5m replay window must fail")
	}
	if server.VerifyWebhookSignature("whsec_abc", sig, []byte(`{"tampered":true}`), now, 5*time.Minute) {
		t.Fatalf("tampered payload must fail signature verification")
	}

	// 3. Live webhook receiver testing test-ping, event.created/updated/deleted, and exponential backoff retries.
	env := newPublicAPIEnv(t, false)
	var mu sync.Mutex
	var receivedEvents []string
	var receivedSigs []string
	var receivedBodies [][]byte
	failNext := false

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		shouldFail := failNext
		if !shouldFail {
			receivedEvents = append(receivedEvents, r.Header.Get("X-VisiCal-Event"))
			receivedSigs = append(receivedSigs, r.Header.Get("X-VisiCal-Signature"))
			receivedBodies = append(receivedBodies, body)
		}
		mu.Unlock()
		if shouldFail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer receiver.Close()

	// Create webhook subscribed to all events.
	whResp, whBody, _ := env.req(http.MethodPost, "/api/v1/webhooks", map[string]any{
		"url":    receiver.URL,
		"events": []string{"*"},
	}, nil)
	if whResp.StatusCode != http.StatusCreated {
		t.Fatalf("create webhook: %d %+v", whResp.StatusCode, whBody)
	}
	whID := whBody["id"].(string)
	whSecret := whBody["secret"].(string)

	// Synchronous test ping endpoint.
	pingResp, pingBody, _ := env.req(http.MethodPost, "/api/v1/webhooks/"+whID+"/test", nil, nil)
	if pingResp.StatusCode != http.StatusOK || pingBody["status"] != "delivered" || pingBody["event_type"] != "webhook.test" {
		t.Fatalf("test webhook ping failed: %d %+v", pingResp.StatusCode, pingBody)
	}
	mu.Lock()
	if len(receivedEvents) != 1 || receivedEvents[0] != "webhook.test" {
		t.Fatalf("expected webhook.test received, got %v", receivedEvents)
	}
	if !server.VerifyWebhookSignature(whSecret, receivedSigs[0], receivedBodies[0], env.now, 5*time.Minute) {
		t.Fatalf("received webhook.test signature failed verification")
	}
	mu.Unlock()

	// Trigger event.created -> verify async delivery arrives.
	evStart := env.now.Add(2 * time.Hour).Unix()
	evResp, evBody, _ := env.req(http.MethodPost, "/api/v1/events", map[string]any{
		"title":     "Webhook Event",
		"start_utc": evStart,
		"end_utc":   evStart + 1800,
	}, nil)
	if evResp.StatusCode != http.StatusCreated {
		t.Fatalf("create event: %d %+v", evResp.StatusCode, evBody)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		found := false
		for _, e := range receivedEvents {
			if e == "event.created" {
				found = true
			}
		}
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	hasEvCreated := false
	for _, e := range receivedEvents {
		if e == "event.created" {
			hasEvCreated = true
		}
	}
	mu.Unlock()
	if !hasEvCreated {
		t.Fatalf("expected event.created webhook delivery, got %v", receivedEvents)
	}

	// Simulate receiver failure on test ping, then recover and run ProcessDueWebhookDeliveries after backoff.
	mu.Lock()
	failNext = true
	mu.Unlock()
	failResp, failBody, _ := env.req(http.MethodPost, "/api/v1/webhooks/"+whID+"/test", nil, nil)
	if failResp.StatusCode != http.StatusOK || failBody["status"] != "failed" {
		t.Fatalf("expected failed delivery on 500 receiver, got %d %+v", failResp.StatusCode, failBody)
	}
	failedID := failBody["id"].(string)

	// Before backoff elapses, worker should retry 0 deliveries.
	n0, err := env.srv.ProcessDueWebhookDeliveries(env.ctx)
	if err != nil || n0 != 0 {
		t.Fatalf("expected 0 due retries before backoff elapses, got n=%d err=%v", n0, err)
	}

	// Recover receiver, advance clock past 60s backoff, and run worker.
	mu.Lock()
	failNext = false
	mu.Unlock()
	env.advance(65 * time.Second)
	n1, err := env.srv.ProcessDueWebhookDeliveries(env.ctx)
	if err != nil || n1 != 1 {
		t.Fatalf("expected 1 retried delivery after backoff, got n=%d err=%v", n1, err)
	}
	updated, err := env.st.GetWebhookDeliveryByID(env.ctx, failedID)
	if err != nil || updated.Status != "delivered" || updated.Attempts != 2 {
		t.Fatalf("expected retried delivery to succeed on attempt 2, got %+v err=%v", updated, err)
	}
}
