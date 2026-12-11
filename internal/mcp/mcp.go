package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/VisiOffice/visical/api"
)

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Operation   api.Operation  `json:"-"`
}

// Tools generates the complete MCP tool catalog directly from api/openapi.yaml.
func Tools() ([]Tool, error) {
	ops, err := api.Operations()
	if err != nil {
		return nil, err
	}
	tools := make([]Tool, 0, len(ops))
	for _, op := range ops {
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
		tools = append(tools, Tool{
			Name:        op.OperationID,
			Description: fmt.Sprintf("%s (%s %s)", op.Summary, op.Method, op.Path),
			InputSchema: schema,
			Operation:   op,
		})
	}
	return tools, nil
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
}

// ServeStdio runs a JSON-RPC 2.0 MCP server over stdin/stdout backed by the VisiCal HTTP API.
func ServeStdio(stdin io.Reader, stdout io.Writer) error {
	tools, err := Tools()
	if err != nil {
		return err
	}
	toolMap := make(map[string]Tool, len(tools))
	for _, t := range tools {
		toolMap[t.Name] = t
	}

	baseURL := strings.TrimRight(os.Getenv("VISICAL_URL"), "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	token := os.Getenv("VISICAL_TOKEN")

	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(stdout)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(rpcResponse{JSONRPC: "2.0", Error: map[string]any{"code": -32700, "message": "parse error"}})
			continue
		}

		switch req.Method {
		case "initialize":
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"protocolVersion": "2024-11-05",
					"serverInfo":      map[string]string{"name": "visical-mcp", "version": "0.1.0"},
					"capabilities":    map[string]any{"tools": map[string]any{}},
				},
			})
		case "notifications/initialized":
			// Notification — no response.
		case "tools/list":
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]any{"tools": tools},
			})
		case "tools/call":
			var call struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &call); err != nil {
				_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: map[string]any{"code": -32602, "message": "invalid params"}})
				continue
			}
			tool, ok := toolMap[call.Name]
			if !ok {
				_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: map[string]any{"code": -32602, "message": "unknown tool"}})
				continue
			}
			text, isErr := invokeTool(baseURL, token, tool.Operation, call.Arguments)
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"content": []map[string]any{{"type": "text", "text": text}},
					"isError": isErr,
				},
			})
		default:
			if req.ID != nil {
				_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: map[string]any{"code": -32601, "message": "method not found"}})
			}
		}
	}
	return scanner.Err()
}

func invokeTool(baseURL, token string, op api.Operation, args map[string]any) (string, bool) {
	reqPath := op.Path
	for _, pp := range op.PathParams {
		val, _ := args[pp].(string)
		if val == "" {
			return fmt.Sprintf("missing required parameter %q", pp), true
		}
		reqPath = strings.ReplaceAll(reqPath, "{"+pp+"}", url.PathEscape(val))
	}

	fullURL := baseURL + reqPath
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
			return err.Error(), true
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(op.Method, fullURL, bodyReader)
	if err != nil {
		return err.Error(), true
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error(), true
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return string(raw), resp.StatusCode >= 400
}
