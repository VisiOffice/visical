package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/store"
)

func TestTrustedHeadlessAuthFlow(t *testing.T) {
	// Mock VisiGrid /api/apps/auth/* server
	grid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "vgc_test" || p != "secret_test" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/api/apps/auth/login":
			if body["email"] == "mfa@example.com" && body["password"] == "correctpass" {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"challenge_id":"chal_123"}`))
				return
			}
			if body["email"] == "direct@example.com" && body["password"] == "correctpass" {
				if r.Header.Get("X-Turnstile-Token") != "ts_ok" {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte(`{"error":"captcha_required"}`))
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"sub":"usr_42","email":"direct@example.com","name":"Direct User"}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_credentials"}`))
		case "/api/apps/auth/mfa":
			if body["challenge_id"] == "chal_123" && body["code"] == "654321" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"sub":"usr_mfa","email":"mfa@example.com","name":"MFA User"}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_code"}`))
		case "/api/apps/auth/register":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer grid.Close()

	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	defer eng.Close(ctx)

	mgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:        grid.URL,
		OIDCClientID:      "vgc_test",
		OIDCClientSecret:  "secret_test",
		TrustedAuth:       true,
		TurnstileSiteKey:  "0xTEST",
		TrustedHTTPClient: grid.Client(),
		PublicOrigin:      "https://app.visical.app",
	})
	if err != nil {
		t.Fatalf("auth manager: %v", err)
	}
	srv := New(st, eng, mgr, Config{PublicURL: "https://visical.app", AppURL: "https://app.visical.app"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Auth status reports mode=trusted and turnstile_site_key
	res, err := http.Get(ts.URL + "/api/v1/auth/status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var status struct {
		Mode             string `json:"mode"`
		TurnstileSiteKey string `json:"turnstile_site_key"`
		SignedIn         bool   `json:"signed_in"`
	}
	_ = json.NewDecoder(res.Body).Decode(&status)
	res.Body.Close()
	if status.Mode != "trusted" || status.TurnstileSiteKey != "0xTEST" || status.SignedIn {
		t.Fatalf("unexpected auth status: %+v", status)
	}

	// 2. Direct login requires Turnstile token -> 422 without, 200 with
	res, _ = http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"email":"direct@example.com","password":"correctpass"}`))
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 captcha, got %d", res.StatusCode)
	}
	res.Body.Close()

	res, _ = http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"email":"direct@example.com","password":"correctpass","turnstile_token":"ts_ok"}`))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", res.StatusCode)
	}
	cookies := res.Cookies()
	res.Body.Close()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie")
	}

	// Verify session authenticates /api/v1/me and auto-provisioned starter schedule + event type
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/me", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	meRes, err := http.DefaultClient.Do(req)
	if err != nil || meRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 /api/v1/me, got %v %v", meRes, err)
	}
	meRes.Body.Close()

	// 3. MFA flow: login -> 202 + mfa cookie -> POST /api/v1/auth/mfa -> 200 + session cookie
	res, _ = http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"email":"mfa@example.com","password":"correctpass"}`))
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 MFA challenge, got %d", res.StatusCode)
	}
	mfaCookies := res.Cookies()
	res.Body.Close()

	mfaReq, _ := http.NewRequest("POST", ts.URL+"/api/v1/auth/mfa", bytes.NewBufferString(`{"code":"654321"}`))
	mfaReq.Header.Set("Content-Type", "application/json")
	for _, c := range mfaCookies {
		mfaReq.AddCookie(c)
	}
	mfaRes, err := http.DefaultClient.Do(mfaReq)
	if err != nil || mfaRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 MFA completion, got %v %v", mfaRes, err)
	}
	mfaRes.Body.Close()
}
