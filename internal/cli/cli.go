package cli

import (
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

// Commands returns the complete map of CLI command names (kebab-case operationId)
// generated directly from api/openapi.yaml.
func Commands() (map[string]api.Operation, error) {
	ops, err := api.Operations()
	if err != nil {
		return nil, err
	}
	cmds := make(map[string]api.Operation, len(ops))
	for _, op := range ops {
		cmdName := strings.ReplaceAll(op.OperationID, "_", "-")
		cmds[cmdName] = op
	}
	return cmds, nil
}

// Run executes `visical cli <command> [--param=val ...] [--query k=v] [--body '{...}']`.
func Run(args []string, stdout, stderr io.Writer) int {
	cmds, err := Commands()
	if err != nil {
		fmt.Fprintf(stderr, "error loading openapi spec: %v\n", err)
		return 1
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprintln(stdout, "Usage: visical cli <command> [--<path-param>=value] [--query k=v] [--body '<json>']")
		fmt.Fprintln(stdout, "Environment: VISICAL_URL (default http://localhost:8080), VISICAL_TOKEN")
		fmt.Fprintln(stdout, "\nCommands (generated from api/openapi.yaml):")
		ops, _ := api.Operations()
		for _, op := range ops {
			name := strings.ReplaceAll(op.OperationID, "_", "-")
			fmt.Fprintf(stdout, "  %-30s %-6s %-42s %s\n", name, op.Method, op.Path, op.Summary)
		}
		return 0
	}

	cmdName := args[0]
	op, ok := cmds[cmdName]
	if !ok {
		// Also accept snake_case operationId directly.
		op, ok = cmds[strings.ReplaceAll(cmdName, "_", "-")]
	}
	if !ok {
		fmt.Fprintf(stderr, "unknown command %q (run `visical cli --help`)\n", cmdName)
		return 2
	}

	baseURL := strings.TrimRight(os.Getenv("VISICAL_URL"), "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	token := os.Getenv("VISICAL_TOKEN")

	pathParams := map[string]string{}
	queryVals := url.Values{}
	var bodyStr string

	for i := 1; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--url" && i+1 < len(args):
			i++
			baseURL = strings.TrimRight(args[i], "/")
		case arg == "--token" && i+1 < len(args):
			i++
			token = args[i]
		case arg == "--body" && i+1 < len(args):
			i++
			bodyStr = args[i]
		case arg == "--query" && i+1 < len(args):
			i++
			if k, v, ok := strings.Cut(args[i], "="); ok {
				queryVals.Add(k, v)
			}
		case strings.HasPrefix(arg, "--"):
			kv := strings.TrimPrefix(arg, "--")
			if k, v, ok := strings.Cut(kv, "="); ok {
				pathParams[strings.ReplaceAll(k, "-", "_")] = v
			} else if i+1 < len(args) {
				i++
				pathParams[strings.ReplaceAll(kv, "-", "_")] = args[i]
			}
		}
	}

	reqPath := op.Path
	for _, pp := range op.PathParams {
		val, ok := pathParams[pp]
		if !ok || val == "" {
			fmt.Fprintf(stderr, "missing required flag --%s for %s\n", strings.ReplaceAll(pp, "_", "-"), cmdName)
			return 2
		}
		reqPath = strings.ReplaceAll(reqPath, "{"+pp+"}", url.PathEscape(val))
	}

	fullURL := baseURL + reqPath
	if len(queryVals) > 0 {
		fullURL += "?" + queryVals.Encode()
	}

	var bodyReader io.Reader
	if bodyStr != "" {
		bodyReader = bytes.NewBufferString(bodyStr)
	}
	req, err := http.NewRequest(op.Method, fullURL, bodyReader)
	if err != nil {
		fmt.Fprintf(stderr, "request error: %v\n", err)
		return 1
	}
	if bodyStr != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintf(stderr, "http error: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)

	var pretty bytes.Buffer
	if json.Indent(&pretty, raw, "", "  ") == nil {
		_, _ = stdout.Write(pretty.Bytes())
		fmt.Fprintln(stdout)
	} else {
		_, _ = stdout.Write(raw)
		fmt.Fprintln(stdout)
	}
	if resp.StatusCode >= 400 {
		return 1
	}
	return 0
}
