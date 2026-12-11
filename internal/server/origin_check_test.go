package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

// On *.visioffice.app every sibling app is same-site, so the Lax session
// cookie rides along on their requests. A cookie-authenticated write must
// carry VisiCal's own Origin; reads and bearer credentials are unaffected.
func TestProductionBrowserWritesRequireAppOrigin(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close(ctx)
	box, err := crypto.NewRandomBox()
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.NewManager(ctx, st, auth.Config{PublicOrigin: "https://cal.visioffice.app", Production: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	const app = "https://cal.visioffice.app"
	handler := server.New(st, eng, mgr, server.Config{
		PublicURL: "https://visical.app", AppURL: app, Production: true, EncryptionBox: box,
	}).Handler()

	body, _ := json.Marshal(map[string]any{
		"email": "rob@visioffice.app", "password": "correct-horse-battery-staple",
		"name": "Robert", "slug": "rob", "timezone": "America/Chicago",
	})
	req := httptest.NewRequest(http.MethodPost, app+"/api/v1/auth/setup", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-visical_session" {
			session = c
		}
	}
	if session == nil {
		t.Fatal("no session cookie")
	}

	do := func(method, path string, headers map[string]string) int {
		var b *bytes.Reader
		if method == http.MethodPatch {
			b = bytes.NewReader([]byte(`{"name":"Changed"}`))
		} else {
			b = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, app+path, b)
		r.Header.Set("Content-Type", "text/plain") // what a cross-site form can send
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		r.AddCookie(session)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}

	for name, h := range map[string]map[string]string{
		"no Origin":         nil,
		"sibling app":       {"Origin": "https://drive.visioffice.app"},
		"old host":          {"Origin": "https://app.visical.app"},
		"own Origin, cross": {"Origin": app, "Sec-Fetch-Site": "same-site"},
		"lookalike":         {"Origin": "https://cal.visioffice.app.evil.example"},
	} {
		if code := do(http.MethodPatch, "/api/v1/me", h); code != http.StatusForbidden {
			t.Errorf("%s: PATCH /api/v1/me = %d, want 403", name, code)
		}
	}
	if code := do(http.MethodPatch, "/api/v1/me", map[string]string{"Origin": app, "Sec-Fetch-Site": "same-origin"}); code == http.StatusForbidden || code >= 500 {
		t.Errorf("own Origin: PATCH /api/v1/me = %d, want success", code)
	}
	if code := do(http.MethodPatch, "/api/v1/me", map[string]string{"Origin": app}); code == http.StatusForbidden {
		t.Errorf("own Origin without Sec-Fetch-Site: PATCH = %d, want allowed", code)
	}
	if code := do(http.MethodGet, "/api/v1/tokens", nil); code != http.StatusOK {
		t.Errorf("GET without Origin = %d, want 200", code)
	}

	// Verify event lifecycle writes (POST / PATCH / DELETE /api/v1/events) enforce the same Origin guard
	// and persist across reloads when Origin matches cal.visioffice.app.
	doBody := func(method, path, payload string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, app+path, bytes.NewReader([]byte(payload)))
		r.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		r.AddCookie(session)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	createPayload := `{"title":"Origin Check Event","start_utc":1800000000,"end_utc":1800003600,"timezone":"America/Chicago"}`
	if rec := doBody(http.MethodPost, "/api/v1/events", createPayload, map[string]string{"Origin": "https://drive.visioffice.app"}); rec.Code != http.StatusForbidden {
		t.Fatalf("sibling Origin POST /api/v1/events = %d, want 403", rec.Code)
	}
	createRec := doBody(http.MethodPost, "/api/v1/events", createPayload, map[string]string{"Origin": app, "Sec-Fetch-Site": "same-origin"})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("own Origin POST /api/v1/events = %d %s, want 201", createRec.Code, createRec.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	evID, _ := created["id"].(string)
	if evID == "" {
		t.Fatalf("missing event id in create response: %s", createRec.Body.String())
	}

	if rec := doBody(http.MethodPatch, "/api/v1/events/"+evID, `{"title":"Hijacked"}`, map[string]string{"Origin": "https://drive.visioffice.app"}); rec.Code != http.StatusForbidden {
		t.Fatalf("sibling Origin PATCH /api/v1/events/{id} = %d, want 403", rec.Code)
	}
	if rec := doBody(http.MethodPatch, "/api/v1/events/"+evID, `{"title":"Updated Event"}`, map[string]string{"Origin": app, "Sec-Fetch-Site": "same-origin"}); rec.Code != http.StatusOK {
		t.Fatalf("own Origin PATCH /api/v1/events/{id} = %d %s, want 200", rec.Code, rec.Body.String())
	}

	if rec := doBody(http.MethodDelete, "/api/v1/events/"+evID, "", map[string]string{"Origin": "https://drive.visioffice.app"}); rec.Code != http.StatusForbidden {
		t.Fatalf("sibling Origin DELETE /api/v1/events/{id} = %d, want 403", rec.Code)
	}
	if rec := doBody(http.MethodDelete, "/api/v1/events/"+evID, "", map[string]string{"Origin": app, "Sec-Fetch-Site": "same-origin"}); rec.Code != http.StatusOK {
		t.Fatalf("own Origin DELETE /api/v1/events/{id} = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// POST /api/v1/auth/logout must also require VisiCal's own Origin (prevent cross-site logout CSRF).
	if rec := doBody(http.MethodPost, "/api/v1/auth/logout", "", map[string]string{"Origin": "https://drive.visioffice.app"}); rec.Code != http.StatusForbidden {
		t.Fatalf("sibling Origin POST /api/v1/auth/logout = %d, want 403", rec.Code)
	}
	if code := do(http.MethodGet, "/api/v1/me", nil); code != http.StatusOK {
		t.Fatalf("session should still be valid after refused cross-origin logout, got %d", code)
	}
	if rec := doBody(http.MethodPost, "/api/v1/auth/logout", "", map[string]string{"Origin": app, "Sec-Fetch-Site": "same-origin"}); rec.Code != http.StatusOK {
		t.Fatalf("own Origin POST /api/v1/auth/logout = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if code := do(http.MethodGet, "/api/v1/me", nil); code != http.StatusUnauthorized {
		t.Fatalf("session should be revoked after valid logout, got %d", code)
	}
}
