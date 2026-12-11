package api

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed openapi.yaml
var OpenAPIYAML []byte

type ParamSpec struct {
	Name        string
	In          string
	Description string
	Required    bool
	Schema      map[string]any
}

type Operation struct {
	OperationID       string
	Method            string
	Path              string
	Summary           string
	Tags              []string
	Auth              string
	Scope             string
	OAuthScope        string
	Internal          bool
	PathParams        []string
	QueryParams       []ParamSpec
	RequestBodySchema map[string]any
}

type rawParam struct {
	Name        string         `yaml:"name"`
	In          string         `yaml:"in"`
	Description string         `yaml:"description"`
	Required    bool           `yaml:"required"`
	Schema      map[string]any `yaml:"schema"`
}

type rawMediaType struct {
	Schema map[string]any `yaml:"schema"`
}

type rawRequestBody struct {
	Required bool                    `yaml:"required"`
	Content  map[string]rawMediaType `yaml:"content"`
}

type rawOperation struct {
	OperationID string            `yaml:"operationId"`
	Summary     string            `yaml:"summary"`
	Tags        []string          `yaml:"tags"`
	Auth        string            `yaml:"x-auth"`
	Scope       string            `yaml:"x-scope"`
	OAuthScope  string            `yaml:"x-oauth-scope"`
	Internal    bool              `yaml:"x-internal"`
	Parameters  []rawParam        `yaml:"parameters"`
	RequestBody *rawRequestBody   `yaml:"requestBody"`
	Responses   map[string]any    `yaml:"responses"`
}

type rawSpec struct {
	OpenAPI    string                              `yaml:"openapi"`
	Info       struct {
		Title   string `yaml:"title"`
		Version string `yaml:"version"`
	} `yaml:"info"`
	Paths      map[string]map[string]rawOperation  `yaml:"paths"`
	Components struct {
		Schemas map[string]map[string]any `yaml:"schemas"`
	} `yaml:"components"`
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

func resolveSchemaRefs(schema map[string]any, components map[string]map[string]any, depth int) map[string]any {
	if schema == nil || depth > 4 {
		return schema
	}
	if ref, ok := schema["$ref"].(string); ok {
		if name, found := strings.CutPrefix(ref, "#/components/schemas/"); found {
			if target, exists := components[name]; exists {
				return resolveSchemaRefs(target, components, depth+1)
			}
		}
		return schema
	}
	out := make(map[string]any, len(schema))
	for k, v := range schema {
		switch typed := v.(type) {
		case map[string]any:
			out[k] = resolveSchemaRefs(typed, components, depth+1)
		case []any:
			arr := make([]any, len(typed))
			for i, elem := range typed {
				if m, ok := elem.(map[string]any); ok {
					arr[i] = resolveSchemaRefs(m, components, depth+1)
				} else {
					arr[i] = elem
				}
			}
			out[k] = arr
		default:
			out[k] = v
		}
	}
	return out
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
			var qparams []ParamSpec
			for _, prm := range op.Parameters {
				if prm.In == "query" {
					qparams = append(qparams, ParamSpec{
						Name:        prm.Name,
						In:          prm.In,
						Description: prm.Description,
						Required:    prm.Required,
						Schema:      resolveSchemaRefs(prm.Schema, raw.Components.Schemas, 0),
					})
				}
			}
			var bodySchema map[string]any
			if op.RequestBody != nil {
				if mt, ok := op.RequestBody.Content["application/json"]; ok && len(mt.Schema) > 0 {
					bodySchema = resolveSchemaRefs(mt.Schema, raw.Components.Schemas, 0)
				}
			}
			ops = append(ops, Operation{
				OperationID:       op.OperationID,
				Method:            strings.ToUpper(method),
				Path:              path,
				Summary:           op.Summary,
				Tags:              op.Tags,
				Auth:              op.Auth,
				Scope:             op.Scope,
				OAuthScope:        op.OAuthScope,
				Internal:          op.Internal,
				PathParams:        extractPathParams(path),
				QueryParams:       qparams,
				RequestBodySchema: bodySchema,
			})
		}
	}
	sort.Slice(ops, func(i, j int) bool {
		return ops[i].OperationID < ops[j].OperationID
	})
	return ops, nil
}

var (
	publicSpecOnce  sync.Once
	publicSpecBytes []byte
	publicSpecErr   error
)

// PublicOpenAPIYAML returns api/openapi.yaml with x-internal: true operations removed
// so public developer docs and SDK generators only see supported external routes.
func PublicOpenAPIYAML() ([]byte, error) {
	publicSpecOnce.Do(func() {
		var doc yaml.Node
		if err := yaml.Unmarshal(OpenAPIYAML, &doc); err != nil {
			publicSpecErr = fmt.Errorf("parse openapi.yaml: %w", err)
			return
		}
		if len(doc.Content) == 0 {
			publicSpecBytes = OpenAPIYAML
			return
		}
		root := doc.Content[0]
		if root.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(root.Content); i += 2 {
				if root.Content[i].Value != "paths" {
					continue
				}
				pathsNode := root.Content[i+1]
				if pathsNode.Kind != yaml.MappingNode {
					continue
				}
				filteredPaths := make([]*yaml.Node, 0, len(pathsNode.Content))
				for j := 0; j+1 < len(pathsNode.Content); j += 2 {
					pathKey := pathsNode.Content[j]
					pathVal := pathsNode.Content[j+1]
					if pathVal.Kind != yaml.MappingNode {
						filteredPaths = append(filteredPaths, pathKey, pathVal)
						continue
					}
					filteredMethods := make([]*yaml.Node, 0, len(pathVal.Content))
					for k := 0; k+1 < len(pathVal.Content); k += 2 {
						mKey := pathVal.Content[k]
						mVal := pathVal.Content[k+1]
						if isInternalOperationNode(mVal) {
							continue
						}
						filteredMethods = append(filteredMethods, mKey, mVal)
					}
					if len(filteredMethods) > 0 {
						pathVal.Content = filteredMethods
						filteredPaths = append(filteredPaths, pathKey, pathVal)
					}
				}
				pathsNode.Content = filteredPaths
			}
		}
		out, err := yaml.Marshal(&doc)
		if err != nil {
			publicSpecErr = fmt.Errorf("marshal public openapi.yaml: %w", err)
			return
		}
		publicSpecBytes = out
	})
	return publicSpecBytes, publicSpecErr
}

func isInternalOperationNode(n *yaml.Node) bool {
	if n == nil || n.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "x-internal" && strings.EqualFold(n.Content[i+1].Value, "true") {
			return true
		}
	}
	return false
}

// ValidateSpec verifies OpenAPI 3.1 structural integrity, unique operationIds,
// response declarations, and valid internal $ref schema pointers.
func ValidateSpec() error {
	var raw rawSpec
	if err := yaml.Unmarshal(OpenAPIYAML, &raw); err != nil {
		return fmt.Errorf("parse openapi.yaml: %w", err)
	}
	if !strings.HasPrefix(raw.OpenAPI, "3.1.") {
		return fmt.Errorf("expected openapi 3.1.x, got %q", raw.OpenAPI)
	}
	if strings.TrimSpace(raw.Info.Title) == "" || strings.TrimSpace(raw.Info.Version) == "" {
		return fmt.Errorf("info.title and info.version are required")
	}
	seenIDs := map[string]string{}
	for path, methods := range raw.Paths {
		for method, op := range methods {
			loc := strings.ToUpper(method) + " " + path
			if op.OperationID == "" {
				return fmt.Errorf("%s: missing operationId", loc)
			}
			if prev, dup := seenIDs[op.OperationID]; dup {
				return fmt.Errorf("duplicate operationId %q on %s and %s", op.OperationID, prev, loc)
			}
			seenIDs[op.OperationID] = loc
			if strings.TrimSpace(op.Summary) == "" {
				return fmt.Errorf("%s: missing summary", loc)
			}
			if len(op.Responses) == 0 {
				return fmt.Errorf("%s: missing responses", loc)
			}
		}
	}
	// Verify every $ref pointing to #/components/schemas/<Name> resolves.
	var anyDoc any
	if err := yaml.Unmarshal(OpenAPIYAML, &anyDoc); err != nil {
		return err
	}
	if err := checkSchemaRefs(anyDoc, raw.Components.Schemas); err != nil {
		return err
	}
	return nil
}

func checkSchemaRefs(node any, schemas map[string]map[string]any) error {
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			if name, found := strings.CutPrefix(ref, "#/components/schemas/"); found {
				if _, exists := schemas[name]; !exists {
					return fmt.Errorf("unresolved schema $ref %q", ref)
				}
			}
		}
		for _, child := range v {
			if err := checkSchemaRefs(child, schemas); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range v {
			if err := checkSchemaRefs(child, schemas); err != nil {
				return err
			}
		}
	}
	return nil
}
