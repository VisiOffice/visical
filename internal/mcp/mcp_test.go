package mcp_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/VisiOffice/visical/api"
	"github.com/VisiOffice/visical/internal/mcp"
)

func TestPublicToolsFilterInternalOperations(t *testing.T) {
	allTools, err := mcp.Tools()
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	pubTools, err := mcp.PublicTools()
	if err != nil {
		t.Fatalf("PublicTools: %v", err)
	}
	if len(pubTools) == 0 || len(pubTools) >= len(allTools) {
		t.Fatalf("expected PublicTools (%d) to be a non-empty strict subset of Tools (%d)", len(pubTools), len(allTools))
	}
	for _, tool := range pubTools {
		if tool.Name == "auth_login" || tool.Name == "auth_mfa" || tool.Name == "receive_google_webhook" {
			t.Errorf("PublicTools must exclude internal tool %q", tool.Name)
		}
	}
}

func TestDispatcherProtocolMethods(t *testing.T) {
	tools, err := mcp.PublicTools()
	if err != nil {
		t.Fatalf("PublicTools: %v", err)
	}
	d := mcp.NewDispatcher(tools, func(ctx context.Context, op api.Operation, args map[string]any) (string, bool) {
		return `{"ok":true,"op":"` + op.OperationID + `"}`, false
	})

	// initialize echoes supported protocol version
	initResp, isNotif := d.Handle(context.Background(), mcp.RPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "initialize",
		Params:  json.RawMessage(`{"protocolVersion":"2025-06-18"}`),
	})
	if isNotif || initResp == nil || initResp.Error != nil {
		t.Fatalf("initialize failed: %+v", initResp)
	}
	res := initResp.Result.(map[string]any)
	if res["protocolVersion"] != "2025-06-18" {
		t.Fatalf("expected protocolVersion 2025-06-18, got %v", res["protocolVersion"])
	}

	// notification returns (nil, true)
	notifResp, isNotif := d.Handle(context.Background(), mcp.RPCRequest{
		JSONRPC: "2.0",
		Method:  "notifications/initialized",
	})
	if !isNotif || notifResp != nil {
		t.Fatalf("expected notification ignored, got resp=%+v isNotif=%v", notifResp, isNotif)
	}

	// tools/call dispatches cleanly
	callResp, _ := d.Handle(context.Background(), mcp.RPCRequest{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"list_calendars","arguments":{}}`),
	})
	if callResp == nil || callResp.Error != nil {
		t.Fatalf("tools/call failed: %+v", callResp)
	}
}
