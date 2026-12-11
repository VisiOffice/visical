package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/VisiOffice/visical/api"
)

const DefaultProtocolVersion = "2025-03-26"

var supportedProtocolVersions = map[string]bool{
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Operation   api.Operation  `json:"-"`
}

func buildTools(includeInternal bool) ([]Tool, error) {
	ops, err := api.Operations()
	if err != nil {
		return nil, err
	}
	tools := make([]Tool, 0, len(ops))
	for _, op := range ops {
		if !includeInternal && op.Internal {
			continue
		}
		querySchema := map[string]any{
			"type":                 "object",
			"description":          "Optional query parameters",
			"additionalProperties": map[string]any{"type": "string"},
		}
		if len(op.QueryParams) > 0 {
			qProps := make(map[string]any, len(op.QueryParams))
			var qReq []string
			for _, qp := range op.QueryParams {
				ps := map[string]any{"type": "string"}
				if len(qp.Schema) > 0 {
					ps = make(map[string]any, len(qp.Schema)+1)
					for k, v := range qp.Schema {
						ps[k] = v
					}
				}
				if qp.Description != "" {
					ps["description"] = qp.Description
				}
				qProps[qp.Name] = ps
				if qp.Required {
					qReq = append(qReq, qp.Name)
				}
			}
			querySchema = map[string]any{
				"type":       "object",
				"properties": qProps,
			}
			if len(qReq) > 0 {
				querySchema["required"] = qReq
			}
		}

		bodySchema := map[string]any{
			"type":        "object",
			"description": "Optional JSON request body",
		}
		if len(op.RequestBodySchema) > 0 {
			bodySchema = op.RequestBodySchema
		}

		props := map[string]any{
			"query": querySchema,
			"body":  bodySchema,
		}
		required := []string{}
		for _, pp := range op.PathParams {
			props[pp] = map[string]any{
				"type":        "string",
				"description": "Path parameter " + pp,
			}
			required = append(required, pp)
		}
		schema := map[string]any{
			"type":       "object",
			"properties": props,
		}
		if len(required) > 0 {
			schema["required"] = required
		}
		desc := fmt.Sprintf("%s (%s %s)", op.Summary, op.Method, op.Path)
		if op.OAuthScope != "" {
			desc += fmt.Sprintf(" [scope: %s]", op.OAuthScope)
		}
		tools = append(tools, Tool{
			Name:        op.OperationID,
			Description: desc,
			InputSchema: schema,
			Operation:   op,
		})
	}
	return tools, nil
}

// Tools generates the complete MCP tool catalog directly from api/openapi.yaml
// (used by CLI/API/MCP parity tests).
func Tools() ([]Tool, error) {
	return buildTools(true)
}

// PublicTools generates the clean public MCP tool catalog excluding x-internal routes
// (browser login/MFA, provider OAuth callbacks, internal webhook receivers).
func PublicTools() ([]Tool, error) {
	return buildTools(false)
}

type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type RPCResponse struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
}

// InvokeFunc executes a single OpenAPI operation and returns (responseText, isError).
type InvokeFunc func(ctx context.Context, op api.Operation, args map[string]any) (string, bool)

// Dispatcher processes MCP JSON-RPC 2.0 messages for both stdio and Streamable HTTP transports.
type Dispatcher struct {
	tools   []Tool
	toolMap map[string]Tool
	invoke  InvokeFunc
}

func NewDispatcher(tools []Tool, invoke InvokeFunc) *Dispatcher {
	return NewScopedDispatcher(tools, tools, invoke)
}

// NewScopedDispatcher exposes only visibleTools in tools/list while keeping allTools
// dispatchable on tools/call so unauthorized tool calls still receive real API scope errors.
func NewScopedDispatcher(allTools, visibleTools []Tool, invoke InvokeFunc) *Dispatcher {
	m := make(map[string]Tool, len(allTools))
	for _, t := range allTools {
		m[t.Name] = t
	}
	if visibleTools == nil {
		visibleTools = []Tool{}
	}
	return &Dispatcher{
		tools:   visibleTools,
		toolMap: m,
		invoke:  invoke,
	}
}

// Handle processes one JSON-RPC 2.0 message. For notifications (no response required),
// it returns (nil, true).
func (d *Dispatcher) Handle(ctx context.Context, req RPCRequest) (*RPCResponse, bool) {
	switch req.Method {
	case "initialize":
		protoVersion := DefaultProtocolVersion
		if len(req.Params) > 0 {
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if json.Unmarshal(req.Params, &p) == nil && supportedProtocolVersions[p.ProtocolVersion] {
				protoVersion = p.ProtocolVersion
			}
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protoVersion,
				"serverInfo":      map[string]string{"name": "visical-mcp", "version": "0.2.0"},
				"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			},
		}, false

	case "notifications/initialized", "notifications/cancelled":
		return nil, true

	case "ping":
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}, false

	case "tools/list":
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": d.tools},
		}, false

	case "tools/call":
		var call struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &call); err != nil {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   map[string]any{"code": -32602, "message": "invalid params"},
			}, false
		}
		tool, ok := d.toolMap[call.Name]
		if !ok {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   map[string]any{"code": -32602, "message": "unknown tool: " + call.Name},
			}, false
		}
		text, isErr := d.invoke(ctx, tool.Operation, call.Arguments)
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": text}},
				"isError": isErr,
			},
		}, false

	default:
		if req.ID == nil {
			return nil, true
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   map[string]any{"code": -32601, "message": "method not found: " + req.Method},
		}, false
	}
}

// BuildHTTPRequest constructs an HTTP request for an OpenAPI operation from MCP tool arguments.
func BuildHTTPRequest(ctx context.Context, baseURL, authHeader string, op api.Operation, args map[string]any) (*http.Request, error) {
	reqPath := op.Path
	for _, pp := range op.PathParams {
		val, _ := args[pp].(string)
		if val == "" {
			return nil, fmt.Errorf("missing required parameter %q", pp)
		}
		reqPath = strings.ReplaceAll(reqPath, "{"+pp+"}", url.PathEscape(val))
	}

	fullURL := strings.TrimRight(baseURL, "/") + reqPath
	if q, ok := args["query"].(map[string]any); ok && len(q) > 0 {
		qv := url.Values{}
		for k, v := range q {
			qv.Add(k, fmt.Sprint(v))
		}
		fullURL += "?" + qv.Encode()
	}

	var bodyReader io.Reader
	if b, ok := args["body"]; ok && b != nil {
		raw, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, op.Method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	return req, nil
}

// ServeStdio runs a JSON-RPC 2.0 MCP server over stdin/stdout backed by the VisiCal HTTP API.
func ServeStdio(stdin io.Reader, stdout io.Writer) error {
	tools, err := PublicTools()
	if err != nil {
		return err
	}

	baseURL := strings.TrimRight(os.Getenv("VISICAL_URL"), "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	authHeader := ""
	if token := strings.TrimSpace(os.Getenv("VISICAL_TOKEN")); token != "" {
		authHeader = "Bearer " + token
	}

	dispatcher := NewDispatcher(tools, func(ctx context.Context, op api.Operation, args map[string]any) (string, bool) {
		req, err := BuildHTTPRequest(ctx, baseURL, authHeader, op, args)
		if err != nil {
			return err.Error(), true
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err.Error(), true
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return string(raw), resp.StatusCode >= 400
	})

	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(stdout)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var req RPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(RPCResponse{JSONRPC: "2.0", Error: map[string]any{"code": -32700, "message": "parse error"}})
			continue
		}
		if resp, isNotif := dispatcher.Handle(context.Background(), req); !isNotif && resp != nil {
			_ = enc.Encode(resp)
		}
	}
	return scanner.Err()
}
