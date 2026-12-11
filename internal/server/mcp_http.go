package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/VisiOffice/visical/api"
	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/mcp"
)

func (s *Server) registerMCPRoutes() {
	s.mux.HandleFunc("POST /mcp", s.handleMCPPost)
	s.mux.HandleFunc("GET /mcp", s.handleMCPMethodNotAllowed)
	s.mux.HandleFunc("DELETE /mcp", s.handleMCPDelete)
}

func (s *Server) mcpProtectedResourceMetadataURL() string {
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/.well-known/oauth-protected-resource"
}

func (s *Server) writeMCPUnauthorized(w http.ResponseWriter, invalidToken bool) {
	metaURL := s.mcpProtectedResourceMetadataURL()
	if invalidToken {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="VisiCal MCP", error="invalid_token", resource_metadata="%s"`, metaURL))
		writeErrCode(w, http.StatusUnauthorized, "invalid_token", "access token is invalid, expired, or revoked")
		return
	}
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="VisiCal MCP", resource_metadata="%s"`, metaURL))
	writeErrCode(w, http.StatusUnauthorized, "unauthorized", "OAuth 2.0 Bearer token or personal API token required")
}

func (s *Server) handleMCPMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "POST, DELETE, OPTIONS")
	writeErrCode(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST /mcp for Streamable HTTP MCP JSON-RPC requests")
}

func (s *Server) handleMCPDelete(w http.ResponseWriter, r *http.Request) {
	// VisiCal MCP is stateless; acknowledging DELETE /mcp cleanly satisfies Streamable HTTP clients.
	w.WriteHeader(http.StatusNoContent)
}

func filterMCPToolsForPrincipal(tools []mcp.Tool, p *auth.Principal) []mcp.Tool {
	if p == nil {
		return []mcp.Tool{}
	}
	visible := make([]mcp.Tool, 0, len(tools))
	for _, t := range tools {
		op := t.Operation
		isPublic := strings.HasPrefix(op.Path, "/api/v1/public/") || op.Path == "/api/v1/health"
		switch p.ActorType {
		case "oauth":
			if isPublic || (op.OAuthScope != "" && p.HasOAuthScope(op.OAuthScope)) {
				visible = append(visible, t)
			}
		case "token":
			if isPublic || op.Scope == "" || p.AllowsScope(op.Scope) {
				visible = append(visible, t)
			}
		}
	}
	return visible
}

func (s *Server) handleMCPPost(w http.ResponseWriter, r *http.Request) {
	// /mcp is strictly for agents (OAuth 2.0 Bearer tokens and personal vcal_ API tokens).
	// Browser session cookies and other non-agent credentials are refused with 401 pointing at OAuth.
	p, err := s.auth.Authenticate(r)
	if err != nil {
		s.writeMCPUnauthorized(w, errors.Is(err, auth.ErrInvalidToken))
		return
	}
	if p.ActorType != "oauth" && p.ActorType != "token" {
		s.writeMCPUnauthorized(w, false)
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
			JSONRPC: "2.0",
			Error:   map[string]any{"code": -32700, "message": "failed to read request body"},
		})
		return
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
			JSONRPC: "2.0",
			Error:   map[string]any{"code": -32700, "message": "empty JSON-RPC body"},
		})
		return
	}

	allTools, err := mcp.PublicTools()
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "internal_error", "failed to load MCP tools")
		return
	}
	visibleTools := filterMCPToolsForPrincipal(allTools, p)

	// Pass ONLY the agent's Authorization header (never browser cookies) into internal API dispatch
	// so every OAuth scope check, bookings:propose rule, rate limit, and audit log applies identically.
	authHeader := r.Header.Get("Authorization")
	apiHandler := s.Handler()

	dispatcher := mcp.NewScopedDispatcher(allTools, visibleTools, func(ctx context.Context, op api.Operation, args map[string]any) (string, bool) {
		subReq, buildErr := mcp.BuildHTTPRequest(ctx, s.cfg.PublicURL, authHeader, op, args)
		if buildErr != nil {
			return buildErr.Error(), true
		}
		rec := httptest.NewRecorder()
		apiHandler.ServeHTTP(rec, subReq)
		return strings.TrimSpace(rec.Body.String()), rec.Code >= 400
	})

	// Support both single JSON-RPC object and JSON-RPC batch array.
	if raw[0] == '[' {
		var batch []mcp.RPCRequest
		if err := json.Unmarshal(raw, &batch); err != nil || len(batch) == 0 {
			writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
				JSONRPC: "2.0",
				Error:   map[string]any{"code": -32700, "message": "invalid JSON-RPC batch"},
			})
			return
		}
		responses := make([]mcp.RPCResponse, 0, len(batch))
		for _, item := range batch {
			if resp, isNotif := dispatcher.Handle(r.Context(), item); !isNotif && resp != nil {
				responses = append(responses, *resp)
			}
		}
		if len(responses) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, responses)
		return
	}

	var req mcp.RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, mcp.RPCResponse{
			JSONRPC: "2.0",
			Error:   map[string]any{"code": -32700, "message": "parse error"},
		})
		return
	}
	resp, isNotif := dispatcher.Handle(r.Context(), req)
	if isNotif || resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
