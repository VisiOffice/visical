package server_test

import (
	"context"
	"strings"
	"testing"

	"github.com/VisiOffice/visical/api"
	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/cli"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/mcp"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

// TestAPICLIMCPParity enforces the spec rule:
// - Every registered HTTP API route is described in api/openapi.yaml (no web-only private routes).
// - Every OpenAPI operation has a CLI command AND an MCP tool.
func TestAPICLIMCPParity(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()
	eng, err := core.NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)
	authMgr, err := auth.NewManager(ctx, st, auth.Config{PublicOrigin: "http://localhost:8080"})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	srv := server.New(st, eng, authMgr, server.Config{PublicURL: "http://localhost:8080"})

	ops, err := api.Operations()
	if err != nil {
		t.Fatalf("api.Operations: %v", err)
	}
	specRoutes := map[string]api.Operation{}
	for _, op := range ops {
		key := op.Method + " " + op.Path
		specRoutes[key] = op
	}

	serverRoutes := map[string]bool{}
	for _, r := range srv.RegisteredAPIRoutes() {
		key := r.Method + " " + r.Path
		serverRoutes[key] = true
		if _, ok := specRoutes[key]; !ok {
			t.Errorf("server route %q is NOT in api/openapi.yaml (no private web-only routes allowed)", key)
		}
	}
	for key := range specRoutes {
		if !serverRoutes[key] {
			t.Errorf("openapi route %q is NOT registered in server", key)
		}
	}

	cmds, err := cli.Commands()
	if err != nil {
		t.Fatalf("cli.Commands: %v", err)
	}
	tools, err := mcp.Tools()
	if err != nil {
		t.Fatalf("mcp.Tools: %v", err)
	}
	toolSet := map[string]bool{}
	for _, tool := range tools {
		toolSet[tool.Name] = true
	}

	for _, op := range ops {
		cmdName := strings.ReplaceAll(op.OperationID, "_", "-")
		if _, ok := cmds[cmdName]; !ok {
			t.Errorf("operation %q has no CLI command %q", op.OperationID, cmdName)
		}
		if !toolSet[op.OperationID] {
			t.Errorf("operation %q has no MCP tool", op.OperationID)
		}
	}

	// Verify MCP emits typed JSON schema properties from api/openapi.yaml.
	for _, tool := range tools {
		if tool.Name == "create_event" {
			props, _ := tool.InputSchema["properties"].(map[string]any)
			bodySchema, _ := props["body"].(map[string]any)
			bodyProps, _ := bodySchema["properties"].(map[string]any)
			if bodyProps == nil || bodyProps["title"] == nil || bodyProps["start_utc"] == nil {
				t.Errorf("expected typed MCP body schema for create_event, got %+v", bodySchema)
			}
		}
	}
}
