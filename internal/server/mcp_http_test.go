package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/store"
)

func TestRemoteOAuthMCPEndToEnd(t *testing.T) {
	// Run in production=true mode to verify RFC 8252 loopback redirect URIs still work for public MCP clients!
	env := newOAuthTestEnv(t, true)
	defer env.stop()

	// 1. Unauthenticated POST /mcp returns 401 with RFC 9728 resource_metadata challenge.
	unauthResp, err := http.Post(env.ts.URL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if err != nil {
		t.Fatalf("unauth POST /mcp: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /mcp, got %d", unauthResp.StatusCode)
	}
	wwwAuth := unauthResp.Header.Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, `resource_metadata="`) || !strings.Contains(wwwAuth, `/.well-known/oauth-protected-resource"`) {
		t.Fatalf("expected RFC 9728 resource_metadata in WWW-Authenticate, got %q", wwwAuth)
	}

	// 2. Discover Protected Resource Metadata (RFC 9728) & Authorization Server Metadata (RFC 8414).
	prmResp, err := http.Get(env.ts.URL + "/.well-known/oauth-protected-resource")
	if err != nil || prmResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /.well-known/oauth-protected-resource: err=%v resp=%v", err, prmResp)
	}
	var prm map[string]any
	_ = json.NewDecoder(prmResp.Body).Decode(&prm)
	prmResp.Body.Close()
	authServers, _ := prm["authorization_servers"].([]any)
	if len(authServers) != 1 || authServers[0] != "https://app.visical.app" {
		t.Fatalf("unexpected authorization_servers: %+v", prm)
	}

	asmResp, err := http.Get(env.ts.URL + "/.well-known/oauth-authorization-server")
	if err != nil || asmResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /.well-known/oauth-authorization-server: err=%v resp=%v", err, asmResp)
	}
	var asm map[string]any
	_ = json.NewDecoder(asmResp.Body).Decode(&asm)
	asmResp.Body.Close()
	if asm["registration_endpoint"] != "https://app.visical.app/oauth/register" {
		t.Fatalf("expected registration_endpoint in AS metadata, got %+v", asm)
	}

	// 3. Dynamic Client Registration (RFC 7591) as a public PKCE MCP client with loopback redirect URI.
	loopbackCB := "http://127.0.0.1:43210/oauth/callback"
	regPayload, _ := json.Marshal(map[string]any{
		"client_name":                "Claude Desktop",
		"redirect_uris":              []string{loopbackCB},
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"scope":                      "calendar:read bookings:propose scheduling:read",
	})
	regResp, err := http.Post(env.ts.URL+"/oauth/register", "application/json", bytes.NewReader(regPayload))
	if err != nil || regResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /oauth/register failed: err=%v resp=%v", err, regResp)
	}
	var regOut map[string]any
	_ = json.NewDecoder(regResp.Body).Decode(&regOut)
	regResp.Body.Close()
	pubClientID := regOut["client_id"].(string)
	if !strings.HasPrefix(pubClientID, "vco_") || regOut["token_endpoint_auth_method"] != "none" {
		t.Fatalf("unexpected registration output: %+v", regOut)
	}

	// 4. Authorize public PKCE client via browser consent screen.
	env.clientID = pubClientID
	env.clientSec = ""
	env.redirectURI = loopbackCB
	verifier := "mcp-public-pkce-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	code, shown, _ := env.authorizeAndApprove("calendar:read bookings:propose scheduling:read", "st-mcp-1", verifier)
	if !shown || code == "" {
		t.Fatalf("expected consent shown and authorization code issued for public MCP client")
	}

	// 5. Exchange authorization code WITHOUT Basic auth (public PKCE client sends client_id in form body).
	tokenCall := func(form url.Values) (*http.Response, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /oauth/token: %v", err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp, out
	}

	tokResp, tokOut := tokenCall(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {pubClientID},
		"code":          {code},
		"redirect_uri":  {loopbackCB},
		"code_verifier": {verifier},
	})
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("public PKCE token exchange failed: %d %+v", tokResp.StatusCode, tokOut)
	}
	at := tokOut["access_token"].(string)
	rt := tokOut["refresh_token"].(string)

	// 6. Refresh token rotation works for public PKCE client without Basic auth.
	refResp, refOut := tokenCall(url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {pubClientID},
		"refresh_token": {rt},
	})
	if refResp.StatusCode != http.StatusOK || refOut["access_token"] == "" || refOut["access_token"] == at {
		t.Fatalf("public PKCE refresh failed: %d %+v", refResp.StatusCode, refOut)
	}
	at = refOut["access_token"].(string)
	rt = refOut["refresh_token"].(string)

	mcpCall := func(token string, body any) (*http.Response, map[string]any) {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/mcp", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /mcp: %v", err)
		}
		respBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var out map[string]any
		_ = json.Unmarshal(respBytes, &out)
		return resp, out
	}

	// 7. MCP initialize + notifications/initialized + tools/list.
	initResp, initOut := mcpCall(at, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": "2025-03-26"},
	})
	if initResp.StatusCode != http.StatusOK || initOut["result"] == nil {
		t.Fatalf("MCP initialize failed: %d %+v", initResp.StatusCode, initOut)
	}

	notifResp, _ := mcpCall(at, map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})
	if notifResp.StatusCode != http.StatusAccepted {
		t.Fatalf("MCP notification should return 202 Accepted, got %d", notifResp.StatusCode)
	}

	listResp, listOut := mcpCall(at, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("MCP tools/list failed: %d %+v", listResp.StatusCode, listOut)
	}
	toolsList := listOut["result"].(map[string]any)["tools"].([]any)
	for _, item := range toolsList {
		name := item.(map[string]any)["name"].(string)
		if name == "auth_login" || name == "auth_mfa" {
			t.Fatalf("remote MCP tools/list must omit internal tool %q", name)
		}
	}

	// 8. MCP tools/call: list_calendars succeeds with calendar:read.
	calResp, calOut := mcpCall(at, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "list_calendars",
			"arguments": map[string]any{},
		},
	})
	calResult := calOut["result"].(map[string]any)
	if calResp.StatusCode != http.StatusOK || calResult["isError"] != false {
		t.Fatalf("MCP list_calendars failed: %d %+v", calResp.StatusCode, calOut)
	}

	// 9. MCP tools/call: create_event denied (isError: true, insufficient_scope) because token lacks calendar:write.
	denyResp, denyOut := mcpCall(at, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_event",
			"arguments": map[string]any{
				"body": map[string]any{
					"title":     "Unauthorized Write",
					"start_utc": time.Date(2026, 7, 8, 14, 0, 0, 0, time.UTC).Unix(),
					"end_utc":   time.Date(2026, 7, 8, 14, 30, 0, 0, time.UTC).Unix(),
				},
			},
		},
	})
	denyResult := denyOut["result"].(map[string]any)
	denyText := denyResult["content"].([]any)[0].(map[string]any)["text"].(string)
	if denyResp.StatusCode != http.StatusOK || denyResult["isError"] != true || !strings.Contains(denyText, "insufficient_scope") {
		t.Fatalf("MCP create_event without calendar:write must fail with insufficient_scope, got %d %+v", denyResp.StatusCode, denyOut)
	}

	// 10. MCP tools/call: create_booking with bookings:propose lands in pending_approval.
	etsResp, etsOut := mcpCall(at, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params":  map[string]any{"name": "list_event_types", "arguments": map[string]any{}},
	})
	if etsResp.StatusCode != http.StatusOK {
		t.Fatalf("MCP list_event_types failed: %d %+v", etsResp.StatusCode, etsOut)
	}
	etsText := etsOut["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var etsJSON map[string]any
	_ = json.Unmarshal([]byte(etsText), &etsJSON)
	etID := etsJSON["event_types"].([]any)[0].(map[string]any)["id"].(string)

	propResp, propOut := mcpCall(at, map[string]any{
		"jsonrpc": "2.0",
		"id":      6,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_booking",
			"arguments": map[string]any{
				"body": map[string]any{
					"event_type_id":    etID,
					"start_utc":        time.Date(2026, 7, 7, 15, 0, 0, 0, time.UTC).Unix(),
					"invitee_name":     "MCP Invitee",
					"invitee_email":    "mcp@example.com",
					"invitee_timezone": "UTC",
				},
			},
		},
	})
	propRes := propOut["result"].(map[string]any)
	propText := propRes["content"].([]any)[0].(map[string]any)["text"].(string)
	if propResp.StatusCode != http.StatusOK || propRes["isError"] != false || !strings.Contains(propText, store.BookingPendingApproval) {
		t.Fatalf("MCP create_booking with bookings:propose must create pending_approval booking, got %d %+v", propResp.StatusCode, propOut)
	}

	// 11. Public client revocation immediately blocks subsequent /mcp calls with 401 invalid_token.
	revForm := url.Values{"client_id": {pubClientID}, "token": {rt}}
	revReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/oauth/revoke", strings.NewReader(revForm.Encode()))
	revReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	revResp, err := http.DefaultClient.Do(revReq)
	if err != nil || revResp.StatusCode != http.StatusOK {
		t.Fatalf("public client revoke failed: err=%v resp=%v", err, revResp)
	}
	revResp.Body.Close()

	afterRev, _ := mcpCall(at, map[string]any{"jsonrpc": "2.0", "id": 7, "method": "ping"})
	if afterRev.StatusCode != http.StatusUnauthorized || !strings.Contains(afterRev.Header.Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Fatalf("revoked OAuth token must get 401 invalid_token on /mcp, got %d header=%q", afterRev.StatusCode, afterRev.Header.Get("WWW-Authenticate"))
	}
}

func TestDynamicClientRegistrationConfidentialBasicForClaude(t *testing.T) {
	env := newOAuthTestEnv(t, true)
	defer env.stop()

	claudeCB := "https://claude.ai/api/mcp/auth_callback"
	regPayload, _ := json.Marshal(map[string]any{
		"client_name":                "Claude",
		"redirect_uris":              []string{claudeCB},
		"token_endpoint_auth_method": "client_secret_basic",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
	regResp, err := http.Post(env.ts.URL+"/oauth/register", "application/json", bytes.NewReader(regPayload))
	if err != nil || regResp.StatusCode != http.StatusCreated {
		t.Fatalf("confidential dynamic registration failed: err=%v resp=%v", err, regResp)
	}
	var regOut map[string]any
	_ = json.NewDecoder(regResp.Body).Decode(&regOut)
	regResp.Body.Close()

	cid, _ := regOut["client_id"].(string)
	csec, _ := regOut["client_secret"].(string)
	if !strings.HasPrefix(cid, "vco_") || !strings.HasPrefix(csec, "vcs_") || regOut["token_endpoint_auth_method"] != "client_secret_basic" {
		t.Fatalf("unexpected confidential registration response: %+v", regOut)
	}

	// Authorize without passing explicit scope (defaults to allowed scopes) and exchange via Basic auth!
	env.clientID = cid
	env.clientSec = csec
	env.redirectURI = claudeCB
	verifier := "claude-confidential-pkce-verifier-0123456789abcdefghijklmnopq"
	code, shown, _ := env.authorizeAndApprove("", "st-claude-1", verifier)
	if !shown || code == "" {
		t.Fatalf("expected consent and code when scope omitted")
	}
	tokResp, tokOut := env.exchangeCode(code, verifier)
	if tokResp.StatusCode != http.StatusOK || tokOut["access_token"] == "" {
		t.Fatalf("Claude Basic-auth token exchange failed: %d %+v", tokResp.StatusCode, tokOut)
	}
}

func TestMCPRejectsBrowserSessionCookieAndFiltersToolsList(t *testing.T) {
	env := newOAuthTestEnv(t, true)
	defer env.stop()

	// Sanity check: the browser session cookie IS valid and authenticates GET /api/v1/me.
	meResp, err := env.browser.Get(env.ts.URL + "/api/v1/me")
	if err != nil || meResp.StatusCode != http.StatusOK {
		t.Fatalf("expected valid browser session on /api/v1/me, got err=%v resp=%v", err, meResp)
	}
	meResp.Body.Close()

	// 1. A valid browser session cookie MUST be refused on POST /mcp with 401 pointing at OAuth.
	cookieReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	cookieReq.Header.Set("Content-Type", "application/json")
	cookieReq.Header.Set("Origin", "https://app.visical.app")
	cookieResp, err := env.browser.Do(cookieReq)
	if err != nil {
		t.Fatalf("cookie POST /mcp: %v", err)
	}
	cookieResp.Body.Close()
	if cookieResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for browser session cookie on POST /mcp, got %d", cookieResp.StatusCode)
	}
	wwwAuth := cookieResp.Header.Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, `resource_metadata="`) || !strings.Contains(wwwAuth, `/.well-known/oauth-protected-resource"`) {
		t.Fatalf("expected WWW-Authenticate pointing at OAuth resource_metadata, got %q", wwwAuth)
	}

	// 2. A personal vcal_ API token IS accepted on POST /mcp and has tools/list filtered to its scope ("read").
	tokReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/tokens", strings.NewReader(`{"name":"MCP Read Key","scope":"read"}`))
	tokReq.Header.Set("Content-Type", "application/json")
	tokReq.Header.Set("Origin", "https://app.visical.app")
	tokResp, err := env.browser.Do(tokReq)
	if err != nil || tokResp.StatusCode != http.StatusCreated {
		t.Fatalf("create personal API token failed: err=%v resp=%v", err, tokResp)
	}
	var tokOut map[string]any
	_ = json.NewDecoder(tokResp.Body).Decode(&tokOut)
	tokResp.Body.Close()
	rawAPIKey := tokOut["raw_token"].(string)

	apiMCPReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	apiMCPReq.Header.Set("Content-Type", "application/json")
	apiMCPReq.Header.Set("Authorization", "Bearer "+rawAPIKey)
	apiMCPResp, err := http.DefaultClient.Do(apiMCPReq)
	if err != nil || apiMCPResp.StatusCode != http.StatusOK {
		t.Fatalf("vcal_ API token POST /mcp failed: err=%v resp=%v", err, apiMCPResp)
	}
	var apiMCPOut map[string]any
	_ = json.NewDecoder(apiMCPResp.Body).Decode(&apiMCPOut)
	apiMCPResp.Body.Close()
	readKeyTools := map[string]bool{}
	for _, item := range apiMCPOut["result"].(map[string]any)["tools"].([]any) {
		readKeyTools[item.(map[string]any)["name"].(string)] = true
	}
	if !readKeyTools["list_events"] {
		t.Fatalf("expected list_events in read API token tools/list")
	}
	if readKeyTools["create_event"] || readKeyTools["create_webhook"] {
		t.Fatalf("read-only vcal_ token tools/list must omit write tools (create_event=%v create_webhook=%v)", readKeyTools["create_event"], readKeyTools["create_webhook"])
	}

	// 3. An OAuth token with ONLY calendar:read sees calendar:read tools and hides write/other-domain/host-only tools.
	verifier := "mcp-filter-pkce-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	code, shown, _ := env.authorizeAndApprove("calendar:read", "st-filter", verifier)
	if !shown || code == "" {
		t.Fatalf("expected consent and code for calendar:read")
	}
	exResp, exOut := env.exchangeCode(code, verifier)
	if exResp.StatusCode != http.StatusOK {
		t.Fatalf("token exchange failed: %d %+v", exResp.StatusCode, exOut)
	}
	oauthAT := exOut["access_token"].(string)

	oauthMCPReq, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
	oauthMCPReq.Header.Set("Content-Type", "application/json")
	oauthMCPReq.Header.Set("Authorization", "Bearer "+oauthAT)
	oauthMCPResp, err := http.DefaultClient.Do(oauthMCPReq)
	if err != nil || oauthMCPResp.StatusCode != http.StatusOK {
		t.Fatalf("OAuth POST /mcp tools/list failed: err=%v resp=%v", err, oauthMCPResp)
	}
	var oauthMCPOut map[string]any
	_ = json.NewDecoder(oauthMCPResp.Body).Decode(&oauthMCPOut)
	oauthMCPResp.Body.Close()
	oauthTools := map[string]bool{}
	for _, item := range oauthMCPOut["result"].(map[string]any)["tools"].([]any) {
		oauthTools[item.(map[string]any)["name"].(string)] = true
	}
	if !oauthTools["list_events"] || !oauthTools["list_calendars"] {
		t.Fatalf("expected calendar:read tools in tools/list, got list_events=%v list_calendars=%v", oauthTools["list_events"], oauthTools["list_calendars"])
	}
	for _, forbidden := range []string{"create_event", "delete_event", "create_webhook", "list_bookings", "list_tokens", "update_me"} {
		if oauthTools[forbidden] {
			t.Fatalf("calendar:read token tools/list must hide %q", forbidden)
		}
	}
}

func TestOAuthDefaultScopesExcludeHighPrivilegeWrites(t *testing.T) {
	env := newOAuthTestEnv(t, true)
	defer env.stop()

	cb := "https://claude.ai/api/mcp/auth_callback"
	regPayload, _ := json.Marshal(map[string]any{
		"client_name":                "Claude MCP",
		"redirect_uris":              []string{cb},
		"token_endpoint_auth_method": "client_secret_basic",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
	regResp, err := http.Post(env.ts.URL+"/oauth/register", "application/json", bytes.NewReader(regPayload))
	if err != nil || regResp.StatusCode != http.StatusCreated {
		t.Fatalf("dynamic registration failed: err=%v resp=%v", err, regResp)
	}
	var regOut map[string]any
	_ = json.NewDecoder(regResp.Body).Decode(&regOut)
	regResp.Body.Close()

	// Case 1: Omitting scope on /oauth/register returns ONLY the 7 safe default scopes.
	regScopeSet := map[string]bool{}
	for _, s := range strings.Fields(regOut["scope"].(string)) {
		regScopeSet[s] = true
	}
	for _, want := range []string{
		store.OAuthScopeProfileRead,
		store.OAuthScopeCalendarRead,
		store.OAuthScopeBookingsRead,
		store.OAuthScopeSchedulingRead,
		store.OAuthScopeAutomationsRead,
		store.OAuthScopeCalendarWrite,
		store.OAuthScopeBookingsPropose,
	} {
		if !regScopeSet[want] {
			t.Fatalf("expected default registration scope to include %q, got %q", want, regOut["scope"])
		}
	}
	for _, highPriv := range []string{
		store.OAuthScopeAutomationsWrite,
		store.OAuthScopeSchedulingWrite,
		store.OAuthScopeBookingsWrite,
	} {
		if regScopeSet[highPriv] {
			t.Fatalf("default registration scope must NOT include %q, got %q", highPriv, regOut["scope"])
		}
	}

	env.clientID = regOut["client_id"].(string)
	env.clientSec = regOut["client_secret"].(string)
	env.redirectURI = cb

	// Authorizing with empty scope grants ONLY those 7 safe scopes (never automations:write, scheduling:write, bookings:write).
	verifier1 := "default-scope-pkce-verifier-0123456789abcdefghijklmnopqrstuv"
	code1, shown1, _ := env.authorizeAndApprove("", "st-default-1", verifier1)
	if !shown1 || code1 == "" {
		t.Fatalf("expected consent and code for omitted scope")
	}
	tokResp1, tokOut1 := env.exchangeCode(code1, verifier1)
	if tokResp1.StatusCode != http.StatusOK {
		t.Fatalf("token exchange failed: %d %+v", tokResp1.StatusCode, tokOut1)
	}
	granted1 := map[string]bool{}
	for _, s := range strings.Fields(tokOut1["scope"].(string)) {
		granted1[s] = true
	}
	if len(granted1) != 7 {
		t.Fatalf("expected exactly 7 default scopes, got %d (%q)", len(granted1), tokOut1["scope"])
	}
	for _, highPriv := range []string{
		store.OAuthScopeAutomationsWrite,
		store.OAuthScopeSchedulingWrite,
		store.OAuthScopeBookingsWrite,
	} {
		if granted1[highPriv] {
			t.Fatalf("default grant must NOT include %q, got %q", highPriv, tokOut1["scope"])
		}
	}

	// Default token must be denied creating a webhook (requires automations:write).
	whResp, whOut := env.apiCall(http.MethodPost, "/api/v1/webhooks", tokOut1["access_token"].(string), map[string]any{
		"url": "https://example.com/hook",
	})
	if whResp.StatusCode != http.StatusForbidden || whOut["error"] != "insufficient_scope" {
		t.Fatalf("default-scope token must get 403 insufficient_scope on webhook creation, got %d %+v", whResp.StatusCode, whOut)
	}

	// Case 2: Explicitly asking for automations:write, scheduling:write, and bookings:write by name
	// shows them on the consent screen and grants them once approved.
	explicitScopes := "calendar:read automations:write scheduling:write bookings:write"
	verifier2 := "explicit-scope-pkce-verifier-0123456789abcdefghijklmnopqrstu"
	_, ch2 := pkcePair(verifier2)
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {env.clientID},
		"redirect_uri":          {env.redirectURI},
		"scope":                 {explicitScopes},
		"state":                 {"st-explicit-1"},
		"code_challenge":        {ch2},
		"code_challenge_method": {"S256"},
	}
	consentResp, err := env.browser.Get(env.ts.URL + "/oauth/authorize?" + q.Encode())
	if err != nil || consentResp.StatusCode != http.StatusOK {
		t.Fatalf("consent GET for explicit scopes failed: err=%v resp=%v", err, consentResp)
	}
	consentRaw, _ := io.ReadAll(consentResp.Body)
	consentResp.Body.Close()
	consentHTML := string(consentRaw)
	for _, mustShow := range []string{
		"automations:write",
		"scheduling:write",
		"bookings:write",
		"webhooks",
	} {
		if !strings.Contains(consentHTML, mustShow) {
			t.Fatalf("consent screen must display %q when explicitly requested", mustShow)
		}
	}

	code2, shown2, _ := env.authorizeAndApprove(explicitScopes, "st-explicit-2", verifier2)
	if !shown2 || code2 == "" {
		t.Fatalf("expected consent and code for explicit high-privilege scopes")
	}
	tokResp2, tokOut2 := env.exchangeCode(code2, verifier2)
	if tokResp2.StatusCode != http.StatusOK {
		t.Fatalf("explicit token exchange failed: %d %+v", tokResp2.StatusCode, tokOut2)
	}
	granted2 := map[string]bool{}
	for _, s := range strings.Fields(tokOut2["scope"].(string)) {
		granted2[s] = true
	}
	for _, want := range []string{
		store.OAuthScopeAutomationsWrite,
		store.OAuthScopeSchedulingWrite,
		store.OAuthScopeBookingsWrite,
	} {
		if !granted2[want] {
			t.Fatalf("expected explicitly requested scope %q to be granted, got %q", want, tokOut2["scope"])
		}
	}
}
