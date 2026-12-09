package api

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed openapi.yaml
var OpenAPIYAML []byte

type Operation struct {
	OperationID string
	Method      string
	Path        string
	Summary     string
	Auth        string
	Scope       string
	PathParams  []string
}

type rawSpec struct {
	Paths map[string]map[string]struct {
		OperationID string `yaml:"operationId"`
		Summary     string `yaml:"summary"`
		Auth        string `yaml:"x-auth"`
		Scope       string `yaml:"x-scope"`
	} `yaml:"paths"`
}

func extractPathParams(path string) []string {
	var params []string
	for _, seg := range strings.Split(path, "/") {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			params = append(params, seg[1:len(seg)-1])
		}
	}
	return params
}

// Operations parses the embedded OpenAPI specification into a deterministic list of operations.
// Both the CLI and MCP server generate their commands/tools directly from this list.
func Operations() ([]Operation, error) {
	var raw rawSpec
	if err := yaml.Unmarshal(OpenAPIYAML, &raw); err != nil {
		return nil, fmt.Errorf("parse openapi.yaml: %w", err)
	}
	var ops []Operation
	for path, methods := range raw.Paths {
		for method, op := range methods {
			if op.OperationID == "" {
				return nil, fmt.Errorf("missing operationId for %s %s", strings.ToUpper(method), path)
			}
			ops = append(ops, Operation{
				OperationID: op.OperationID,
				Method:      strings.ToUpper(method),
				Path:        path,
				Summary:     op.Summary,
				Auth:        op.Auth,
				Scope:       op.Scope,
				PathParams:  extractPathParams(path),
			})
		}
	}
	sort.Slice(ops, func(i, j int) bool {
		return ops[i].OperationID < ops[j].OperationID
	})
	return ops, nil
}
