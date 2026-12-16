package omp

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
)

func collectingTurn() (*turn, *[]Event) {
	events := []Event{}
	tr := &turn{
		runtime: &runtime{prefix: "catdori:fixture:"}, requestID: "request",
		inbox: make(chan Control), dialogs: map[string]dialog{},
		emit: func(e Event) error { events = append(events, e); return nil },
	}
	return tr, &events
}

func TestPromptBoundary(t *testing.T) {
	base := Request{Dir: t.TempDir(), SessionDir: t.TempDir(), SessionID: "my-agent", Prompt: "task", Model: "gateway/vendor/id"}
	image := Image{MimeType: "image/png", Data: testPNG}
	r := base
	r.Images = []Image{image}
	cmd, err := prompt(r)
	if err != nil || cmd.Message != base.Prompt || len(cmd.Images) != 1 || cmd.Images[0].Data != image.Data {
		t.Fatalf("unexpected prompt: %v", err)
	}
	for name, mutate := range map[string]func(*Request){
		"directory":        func(r *Request) { r.Dir = "relative" },
		"sessions":         func(r *Request) { r.SessionDir = "relative" },
		"session id":       func(r *Request) { r.SessionID = "" },
		"extension":        func(r *Request) { r.SuperkitPath = "relative" },
		"approval":         func(r *Request) { r.ApprovalMode = "trust" },
		"bypass approval":  func(r *Request) { r.ApprovalMode = "yolo" },
		"cached approval":  func(r *Request) { r.ApprovalMode = "always-ask-cached" },
		"limit":            func(r *Request) { r.MaxCost = math.NaN() },
		"turn-limit":       func(r *Request) { r.TurnBudget = math.Inf(1) },
		"agents":           func(r *Request) { r.MaxAgents = -1 },
		"model flag":       func(r *Request) { r.Model = "--agent-dir" },
		"model whitespace": func(r *Request) { r.Model = "gateway/other id" },
		"thinking":         func(r *Request) { r.Thinking = "unknown" },
		"workflow":         func(r *Request) { r.Workflow = "imaginary" },
		"review":           func(r *Request) { r.ReadOnly = true; r.Workflow = "workflowz" },
		"empty":            func(r *Request) { r.Prompt = "\t\n" },
		"slash":            func(r *Request) { r.Prompt = "  /session" },
		"shell":            func(r *Request) { r.Prompt = "\t !!false" },
		"escaped too long": func(r *Request) { r.Prompt = strings.Repeat("<", 1<<19) },
		"oversized image":  func(r *Request) { r.Images = []Image{{MimeType: "image/png", Data: strings.Repeat("A", 1<<20)}} },
		"image mime":       func(r *Request) { r.Images = []Image{{MimeType: "image/jpeg", Data: testPNG}} },
		"image payload":    func(r *Request) { r.Images = []Image{{MimeType: "image/png", Data: "not.base64"}} },
	} {
		t.Run(name, func(t *testing.T) {
			v := base
			mutate(&v)
			if _, err := prompt(v); err == nil {
				t.Fatal("accepted invalid request")
			}
		})
	}
}

func TestEnvironment(t *testing.T) {
	allowed := []string{"PATH=/bin", "PI_CODING_AGENT_DIR=/profile", "GATEWAY_API_KEY=test", "OMP_PROFILE=my-profile"}
	src := append(slices.Clone(allowed), "CATDORI_SECRET=x", "telegram_token=x", "DISCORD_TOKEN=x",
		"SLACK_TOKEN=x", "GIT_SSH=x", "GH_TOKEN=x", "GITHUB_TOKEN=x",
		"GITHUB_ENTERPRISE_TOKEN=x", "GH_ENTERPRISE_TOKEN=x")
	if dst := Environment(src); !slices.Equal(dst, allowed) {
		t.Fatal("runtime inherited control-plane configuration or lost provider settings")
	}
}

func TestRPCDaemonGrace(t *testing.T) {
	if daemonGrace <= versionLimit+startupLimit {
		t.Fatal("default daemon grace must cover version detection and RPC startup with time for dispatch")
	}
	for _, explicit := range []string{
		"", "OMP_DAEMON_IDLE_GRACE_MS=", "OMP_DAEMON_IDLE_GRACE_MS=0",
		"OMP_DAEMON_IDLE_GRACE_MS=30000", "OMP_DAEMON_IDLE_GRACE_MS=45000",
	} {
		src := []string{"PATH=/bin", "CATDORI_HOME=/private"}
		if explicit != "" {
			src = append(src, explicit)
		}
		want := explicit
		if explicit == "" || strings.HasSuffix(explicit, "=") {
			want = "OMP_DAEMON_IDLE_GRACE_MS=120000"
		}
		if got := rpcEnvironment(src); !slices.Equal(got, []string{"PATH=/bin", want}) {
			t.Fatalf("RPC environment for %q: %v", explicit, got)
		}
	}
}

func TestSessionStorage(t *testing.T) {
	for _, mode := range []string{"new", "missing", "resume", "matched", "mismatch", "outside", "directory", "symlink", "full-header", "oversized-header"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			r := Request{SessionDir: dir, SessionID: "example", ReadOnly: mode != "missing"}
			s := State{SessionID: sessionID(r.SessionID)}
			s.SessionFile = filepath.Join(dir, "example_"+s.SessionID+".jsonl")
			switch mode {
			case "new", "missing":
			case "resume":
				r.RequireHistory = true
			case "outside":
				s.SessionFile = filepath.Join(t.TempDir(), filepath.Base(s.SessionFile))
			case "directory":
				if err := os.Mkdir(s.SessionFile, 0700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(filepath.Join(dir, "absent"), s.SessionFile); err != nil {
					t.Skip(err)
				}
			default:
				id := s.SessionID
				if mode == "mismatch" {
					id = "other"
				}
				header := `{"type":"session","id":"` + id + `"}`
				if mode == "full-header" || mode == "oversized-header" {
					// OMP counts the title slot and the header in the same window.
					prefix := `{"type":"title","v":1,"title":"","updatedAt":"2026-12-01T00:00:00Z","pad":""}` + "\n"
					n := 1<<20 - len(prefix) - len(header)
					if mode == "oversized-header" {
						n++
					}
					header = prefix + header[:len(header)-1] + strings.Repeat(" ", n) + "}"
				}
				if err := os.WriteFile(s.SessionFile, []byte(header), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			want := mode == "new" || mode == "matched" || mode == "full-header"
			if ok := sessionStorageReady(r, s); ok != want {
				t.Fatalf("session ready=%t, want %t", ok, want)
			}
			after, err := os.ReadDir(dir)
			if err != nil || len(after) != len(before) {
				t.Fatalf("unexpected directory change %v, err=%v", after, err)
			}
		})
	}
}

func TestSessionIdentity(t *testing.T) {
	id := sessionID("project/task1")
	if id != sessionID(id) || id != sessionID("project/task1") || id == sessionID("project/task2") {
		t.Fatal("session IDs must be stable, UUID-compatible and distinct")
	}
}

func TestArguments(t *testing.T) {
	dir := t.TempDir()
	p := &runtime{scratch: dir}
	args, err := p.args(Request{Dir: dir, SessionDir: filepath.Join(dir, "sessions"), SessionID: "stable", MaxAgents: 3, MaxCost: 0.3}, false)
	if err != nil || !slices.Contains(args, "--extension") || !slices.Contains(args, "write") || !slices.Contains(args, "0.3") {
		t.Fatalf("args=%v err=%v", args, err)
	}
	file, err := os.ReadFile(filepath.Join(dir, "observer.ts"))
	if err != nil || p.prefix == "" || !strings.Contains(string(file), p.prefix) || strings.Contains(string(file), "__RUN_NONCE__") {
		t.Fatal("observer not scoped to this process")
	}
	data, err := os.ReadFile(filepath.Join(dir, "limits.yml"))
	if err != nil || !strings.Contains(string(data), "maxConcurrency: 3") {
		t.Fatal("missing task cap")
	}
	saved := filepath.Join(dir, "unavailable")
	args, err = p.args(Request{Dir: dir, SessionDir: saved, SessionID: "stable", RequireHistory: true}, false)
	if err != nil || !slices.Contains(args, "--resume") || slices.Contains(args, "--session-id") || !slices.Contains(args, saved) {
		t.Fatalf("unexpected resume arguments: %v %v", args, err)
	}
	if _, err = os.Stat(saved); !os.IsNotExist(err) {
		t.Fatal("resume prepared a new session directory")
	}
	reviewer := &runtime{scratch: t.TempDir()}
	args, err = reviewer.args(Request{ReadOnly: true, SuperkitPath: dir, ApprovalMode: "yolo"}, true)
	if err != nil || reviewer.prefix != "" || slices.Contains(args, "--extension") ||
		!slices.Contains(args, "read,grep,glob") || !slices.Contains(args, "always-ask") || !slices.Contains(args, "--no-session") {
		t.Fatalf("unexpected review arguments: %v %v", args, err)
	}
}

func TestBudgetedConfig(t *testing.T) {
	for _, tc := range []struct {
		name                string
		request             Request
		budget, concurrency bool
	}{
		{"no-caps", Request{}, false, false},
		{"agents-only", Request{MaxAgents: 2}, false, true},
		{"legacy", Request{MaxCost: 1}, true, false},
		{"turn", Request{TurnBudget: 1}, true, false},
		{"both", Request{TurnBudget: 1, MaxAgents: 2}, true, true},
		{"read-only", Request{ReadOnly: true, TurnBudget: 1, MaxAgents: 2}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &runtime{scratch: t.TempDir()}
			r := tc.request
			r.SessionDir, r.SessionID = t.TempDir(), "limits"
			if r.TurnBudget > 0 {
				if _, err := prepareCostLimit(t.Context(), &r); err != nil {
					t.Fatal(err)
				}
			}
			args, err := p.args(r, false)
			if err != nil || slices.Contains(args, "--config") != (tc.budget || tc.concurrency) {
				t.Fatalf("unexpected arguments %v err=%v", args, err)
			}
			settings := r.limitSettings()
			if strings.Contains(settings, "retry:\n  modelFallback: false") != (tc.budget && !r.ReadOnly) {
				t.Fatalf("unexpected title fallback policy in %q", settings)
			}
			if strings.Count(settings, "task:") > 1 || strings.Contains(settings, "  maxConcurrency: 2\n") != tc.concurrency {
				t.Fatalf("incorrect task limit %q", settings)
			}
			for _, key := range []string{`  autoParallel: "off"`, "  workerThreads: 0", "prewalk:\n  auto: \"off\"", "unexpectedStopDetection: mechanical", "ttsr:\n  judge: \"off\"", "mnemopi:\n  autoRecall: false"} {
				if strings.Contains(settings, key) != tc.budget {
					t.Fatalf("unexpected policy for %q in %q", key, settings)
				}
			}
			code, err := os.ReadFile(filepath.Join(p.scratch, "observer.ts"))
			if r.ReadOnly {
				if !os.IsNotExist(err) || slices.Contains(args, "--extension") {
					t.Fatal("read-only profile loaded an extension")
				}
			} else if err != nil || strings.Contains(string(code), "__COST_LIMIT__") ||
				strings.Contains(string(code), "const limit = 0;") == tc.budget {
				t.Fatal("child effort policy did not match the budget")
			}
		})
	}
}

func TestDiagnosticBoundaries(t *testing.T) {
	for _, msg := range []string{"No default model selected.", "No models available."} {
		for i := 0; i <= len(msg); i++ {
			var d startupDiagnostics
			_, _ = d.Write([]byte("ignored private value " + msg[:i]))
			_, _ = d.Write([]byte(msg[i:] + " private value"))
			if !errors.Is(d.err, ErrNoModel) || strings.Contains(string(d.match), "private") {
				t.Fatalf("unexpected diagnostic split at %d", i)
			}
		}
	}
	var d startupDiagnostics
	_, _ = d.Write([]byte("private value"))
	if d.err != nil || len(d.match) != 0 {
		t.Fatal("unrecognized stderr should be discarded")
	}
}

func TestCapabilitiesExcludeSensitiveFields(t *testing.T) {
	m := rpc.ModelInfo{
		Provider: "proxy", ID: "test", BaseURL: "https://private.invalid",
		Headers:       map[string]string{"Authorization": "private"},
		ContextWindow: rpc.Ptr(int64(1000)),
	}
	rows := []rpc.ModelPickerRow{{
		ID: "test", Provider: "proxy",
		Thinking: []rpc.ConfiguredThinkingLevel{"auto", "low"},
		Roles:    []rpc.ModelPickerRole{{Role: "smol"}},
	}}
	out := projectModels([]rpc.ModelInfo{m}, rows)
	if len(out) != 1 || out[0].ContextWindow != 1000 ||
		!slices.Equal(out[0].Thinking, []string{"auto", "low"}) || !slices.Equal(out[0].Roles, []string{"smol"}) {
		t.Fatalf("bad model projection: %#v", out)
	}
	s := projectState(rpc.SessionState{
		Model:                   &m,
		ConfiguredThinkingLevel: rpc.Ptr(rpc.ConfiguredThinkingLevelAuto),
		ThinkingLevel:           rpc.Ptr(rpc.ThinkingLevel("low")),
		ContextUsage:            &rpc.ContextUsage{Tokens: 25, ContextWindow: 500, Percent: 5},
		UsageLimit:              &rpc.UsageLimitState{Value: rpc.UsageLimitLowPriority{ResetsAtSec: 1600000000}},
	})
	if s.Model != "proxy/test" || s.Thinking != "low" || s.ConfiguredThinking != "auto" ||
		s.ContextTokens != 25 || s.ContextWindow != 500 || s.ContextPercent != 5 ||
		s.UsageLimit != "low_priority" || s.ResetsAt != 1600000000 {
		t.Fatalf("bad state projection: %#v", s)
	}
	payload, err := json.Marshal([]any{out, s})
	if err != nil || strings.Contains(string(payload), "private") {
		t.Fatal("raw model secrets surfaced")
	}
}
func TestControlValidation(t *testing.T) {
	for _, c := range []Control{
		{Kind: "cancel"}, {Kind: "state"}, {Kind: "compact"}, {Kind: "answer", ID: "pending"},
		{Kind: "steer", Text: "check status"}, {Kind: "model", Model: "provider/vendor/id"},
		{Kind: "model", Thinking: "medium"}, {Kind: "model", Model: "p/m", Thinking: "auto"},
	} {
		if err := c.Validate(); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	for _, c := range []Control{
		{}, {Kind: "answer"}, {Kind: "answer", ID: "d", Text: strings.Repeat("a", 1<<17)},
		{Kind: "model"}, {Kind: "model", Model: "p/"}, {Kind: "model", Model: "/id"},
		{Kind: "model", Model: "@role"}, {Kind: "model", Model: "p/model", Thinking: "impossible"},
		{Kind: "steer", Text: "\n /session"}, {Kind: "steer", Text: "!!abc"},
	} {
		if c.Validate() == nil {
			t.Fatalf("invalid %s accepted", c.Kind)
		}
	}
}
