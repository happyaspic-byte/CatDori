package omp

import (
	"encoding/json"
	"os"
	"testing"
)

// Run a tiny offline MCP server from this test binary. A standalone OMP
// installation can exercise stdio discovery without another runtime.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "mcp-test-server" {
		serveFixtureMCP()
		return
	}
	os.Exit(m.Run())
}

func serveFixtureMCP() {
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var req struct {
			ID     json.RawMessage
			Method string
		}
		if err := dec.Decode(&req); err != nil {
			return
		}
		if len(req.ID) == 0 {
			continue
		}
		response := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "server/discover":
			response["result"] = map[string]any{
				"resultType": "complete", "supportedVersions": []string{"2026-07-28"},
				"capabilities": map[string]any{"tools": map[string]any{}},
			}
		case "tools/list":
			response["result"] = map[string]any{"resultType": "complete", "tools": []any{map[string]any{
				"name": "ping", "description": "Test the local fixture", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			}}}
		case "tools/call":
			response["result"] = map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": "local-mcp-proof"}}}
		case "ping":
			response["result"] = map[string]any{}
		default:
			response["error"] = map[string]any{"code": -32601, "message": "unsupported"}
		}
		if err := enc.Encode(response); err != nil {
			return
		}
	}
}
