// Package omptest supplies a loopback chat-completions provider for tests
// against a real OMP process. It never talks to an external provider.
package omptest

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const Model = "catdori-test/local-model"
const ReasoningModel = "catdori-test/local-thinking"

type Server struct {
	AgentDir string
	url      string
	calls    atomic.Int64
	gateway  atomic.Bool
	listed   atomic.Bool
}

func (s *Server) Count() int64 { return s.calls.Load() }

// Discover replaces the explicit fixture catalog with an authenticated
// gateway. OMP must fetch /v1/models using an environment-resolved key.
func (s *Server) Discover(t testing.TB) {
	t.Helper()
	const fixture = `providers:
  catdori-test:
    baseUrl: %s/v1
    api: openai-completions
    apiKey: LOCAL_GATEWAY_API_KEY
    authHeader: true
    discovery:
      type: openai-models-list
`
	t.Setenv("LOCAL_GATEWAY_API_KEY", "local-fixture")
	if err := os.WriteFile(filepath.Join(s.AgentDir, "models.yml"), []byte(fmt.Sprintf(fixture, s.url)), 0600); err != nil {
		t.Fatal(err)
	}
	s.gateway.Store(true)
	t.Cleanup(func() {
		if !s.listed.Load() {
			t.Error("OMP did not request a model list")
		}
	})
}

type Request struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
	Number int64 `json:"-"`
}

type Reply struct {
	Text   string
	Tool   string
	Args   map[string]any
	Status int
	Delay  time.Duration
}

// WriteConfig preserves each test's extra settings while disabling OMP's
// implicit local providers. A fresh HOME does not hide a running model server
// or a model supplied by the OS. Explicit fixture providers remain enabled.
func WriteConfig(t testing.TB, agentDir string, extra map[string]any) {
	t.Helper()
	settings := make(map[string]any)
	maps.Copy(settings, extra)
	settings["disabledProviders"] = []string{"ollama", "llama.cpp", "lm-studio", "apple", "local", "web"}
	body, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), body, 0600); err != nil {
		t.Fatal(err)
	}
}

// Start sets HOME and PI_CODING_AGENT_DIR to fresh directories and writes
// models.yml for this test. Use Model explicitly and pass on these two
// environment variables to subprocesses. Do not combine with t.Parallel.
func Start(t testing.TB, respond func(Request) Reply) *Server {
	t.Helper()
	// Register the temp root before the reaper. Cleanups run in reverse
	// order, so detached workers finish writing logs before TempDir removal.
	s := &Server{AgentDir: t.TempDir()}
	ReapHelpers(t)
	// A fresh HOME alone does not isolate environment-based providers.
	// Avoid real credentials during dynamic discovery and role selection.
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "CATDORI_") {
			continue
		}
		if strings.HasPrefix(upper, "OMP_AUTH_BROKER_") || strings.HasPrefix(upper, "AWS_") ||
			strings.HasSuffix(upper, "_TOKEN") || strings.HasSuffix(upper, "_KEY") ||
			strings.HasSuffix(upper, "_CREDENTIALS") || strings.HasSuffix(upper, "_BASE_URL") {
			t.Setenv(name, "")
		}
	}
	// On EC2, OMP can infer a Bedrock credential source from the host's
	// hardware identity alone. Set this after clearing inherited AWS_*.
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("OLLAMA_HOST", "")
	WriteConfig(t, s.AgentDir, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.gateway.Load() && r.Header.Get("Authorization") != "Bearer local-fixture" {
			http.Error(w, "missing test authorization", http.StatusUnauthorized)
			t.Error("OMP did not send the configured fixture key")
			return
		}
		if r.URL.Path == "/v1/models" {
			s.listed.Store(true)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[{"id":"local-model","object":"model"},{"id":"local-thinking","object":"model"}]}`)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req Request
		if json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&req) != nil || len(req.Messages) == 0 {
			http.Error(w, "malformed request", http.StatusBadRequest)
			return
		}
		req.Number = s.calls.Add(1)
		reply := respond(req)
		if reply.Delay > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(reply.Delay):
			}
		}
		if reply.Status > 0 {
			// Make the retry window reproducible when testing concurrent
			// requests. Without a hint the client picks a random delay.
			if reply.Status == http.StatusServiceUnavailable {
				w.Header().Set("Retry-After", "1")
			}
			http.Error(w, `{"error":{"message":"test response"}}`, reply.Status)
			return
		}
		delta := map[string]any{"role": "assistant", "content": reply.Text}
		finish := "stop"
		if reply.Tool != "" {
			args, err := json.Marshal(reply.Args)
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			delete(delta, "content")
			delta["tool_calls"] = []any{map[string]any{
				"index": 0, "type": "function", "id": fmt.Sprintf("call_%d", req.Number),
				"function": map[string]any{"name": reply.Tool, "arguments": string(args)},
			}}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []map[string]any{
			{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}}},
			{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}}},
			{"choices": []any{}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}},
		} {
			event["id"] = fmt.Sprintf("chatcmpl-%d", req.Number)
			event["object"] = "chat.completion.chunk"
			event["created"] = time.Now().Unix()
			event["model"] = req.Model
			body, err := json.Marshal(event)
			if err != nil {
				t.Error(err)
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", body)
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	s.url = server.URL
	t.Cleanup(server.Close)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PI_CONFIG_DIR", t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", s.AgentDir)
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("PI_PROFILE", "")
	config := fmt.Sprintf(`providers:
  catdori-test:
    baseUrl: %s/v1
    auth: none
    api: openai-completions
    models:
      - id: local-model
        name: Local Mock
        input: [text, image]
        reasoning: false
        cost: { input: 1, output: 2, cacheRead: 0, cacheWrite: 0 }
      - id: local-thinking
        name: Local Mock Thinking
        reasoning: true
        thinking: { mode: effort, efforts: [low, medium, high] }
        compat: { thinkingFormat: openai, supportsReasoningEffort: true }
        cost: { input: 1, output: 2, cacheRead: 0, cacheWrite: 0 }
`, server.URL)
	if err := os.WriteFile(filepath.Join(s.AgentDir, "models.yml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	return s
}
