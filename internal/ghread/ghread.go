// Package ghread is the MCP server mudi gives the claude that writes a draft:
// one tool, which reads GitHub. It speaks the stdio transport of the Model
// Context Protocol (JSON-RPC 2.0, one message a line), only as much of it as
// a server with tools needs. That claude has no other tool, so what this
// package can do is all it can do.
package ghread

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Reader reads a path of GitHub's REST API. *github.Client is one.
type Reader interface {
	Read(ctx context.Context, path string) (string, error)
}

const (
	protocolVersion = "2025-06-18"
	toolName        = "github_get"
	readTimeout     = time.Minute
	// maxChars is how much text one call returns; claude refuses a result
	// that is much longer.
	maxChars = 20000
)

const description = `Read GitHub: sends a GET request to the REST API with the user's login and returns the answer. It can not write.
Paths: repos/OWNER/NAME and under it the code (contents/, readme, git/trees/, git/blobs/, git/refs/, branches, tags, commits, compare/), issues, pulls, releases, labels, milestones, and the runs of workflows (actions/workflows, actions/runs, actions/runs/ID/jobs, actions/jobs/ID, check-runs/ID; no logs); search/{repositories,code,issues,commits}?q=...; user/repos, orgs/NAME/repos, users/NAME/repos. Settings, secrets, logs, artifacts and security alerts are not served.
Examples: repos/o/r/contents/ (a directory), repos/o/r/contents/README.md?ref=main (a file, as text), repos/o/r/git/trees/main?recursive=1, repos/o/r/issues/12, repos/o/r/issues/12/comments, repos/o/r/pulls/34/files, search/code?q=NewClient+repo:o/r
Lists are paged: per_page (up to 100) and page. Encode the query.`

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers the requests on in until it ends.
func Serve(ctx context.Context, in io.Reader, out io.Writer, gh Reader, version string) error {
	r := bufio.NewReader(in)
	enc := json.NewEncoder(out) // Encode ends each message with a newline
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 1 {
			if resp := handle(ctx, line, gh, version); resp != nil {
				if err := enc.Encode(resp); err != nil {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// handle is the answer to one message; nil for a notification.
func handle(ctx context.Context, line []byte, gh Reader, version string) *response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return &response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}
	}
	if len(req.ID) == 0 {
		return nil
	}
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "mudi", "version": version},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": []any{map[string]any{
			"name":        toolName,
			"description": description,
			"annotations": map[string]bool{"readOnlyHint": true},
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":   map[string]string{"type": "string", "description": "REST path with its query, without the host"},
					"offset": map[string]string{"type": "integer", "description": "where to go on in an answer that was cut off"},
				},
				"required":             []string{"path"},
				"additionalProperties": false,
			},
		}}}
	case "tools/call":
		var p struct {
			Name      string `json:"name"`
			Arguments struct {
				Path   string `json:"path"`
				Offset int    `json:"offset"`
			} `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name != toolName {
			resp.Error = &rpcError{-32602, "unknown tool or bad arguments"}
			break
		}
		text, err := call(ctx, gh, p.Arguments.Path, p.Arguments.Offset)
		if err != nil {
			text = err.Error()
		}
		resp.Result = map[string]any{
			"content": []any{map[string]string{"type": "text", "text": text}},
			"isError": err != nil,
		}
	default:
		resp.Error = &rpcError{-32601, "method not found"}
	}
	return resp
}

func call(ctx context.Context, gh Reader, path string, offset int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	text, err := gh.Read(ctx, path)
	if err != nil {
		return "", err
	}
	rs := []rune(text)
	if offset < 0 || offset > len(rs) {
		return "", fmt.Errorf("offset %d is outside the answer, which has %d characters", offset, len(rs))
	}
	end := min(offset+maxChars, len(rs))
	text = string(rs[offset:end])
	if end < len(rs) {
		text += fmt.Sprintf("\n[cut off at %d of %d characters; call again with offset %d for the rest]", end, len(rs), end)
	}
	return text, nil
}
