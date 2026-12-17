package omp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

func TestPersistentAndApprovalArguments(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		grant, readOnly, probe bool
		mode                   string
	}{
		{"thinking alone", false, false, false, "write"},
		{"project grant", true, false, false, "yolo"},
		{"read-only", true, true, false, "always-ask"},
		{"probe", true, false, true, "write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Request{Dir: t.TempDir(), SessionDir: t.TempDir(), SessionID: "test", Prompt: "check",
				Thinking: "persistent", AutoApprove: tc.grant, ReadOnly: tc.readOnly}
			if _, err := prompt(r); err != nil {
				t.Fatal(err)
			}
			p := runtime{scratch: t.TempDir()}
			args, err := p.args(r, tc.probe)
			i := slices.Index(args, "--approval-mode")
			if err != nil || i < 0 || i+1 >= len(args) || args[i+1] != tc.mode {
				t.Fatalf("unexpected mode: %v %v", args, err)
			}
		})
	}
}

func TestRealOMPPersistentFallback(t *testing.T) {
	ctx, r := realOMP(t)
	r.Thinking, r.Model = "persistent", omptest.ReasoningModel
	r.AutoApprove, r.ApprovalMode = true, "always-ask"
	r.Prompt = "Run the requested test, then ask what color to use."
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		switch req.Number {
		case 1:
			return omptest.Reply{Tool: "bash", Args: map[string]any{"command": "printf 'verified' > result.txt"}}
		case 2:
			return omptest.Reply{Tool: "ask", Args: map[string]any{"html": `<form><label>Color <input name="color" required></label></form>`}}
		case 3:
			if !strings.Contains(string(req.Messages[len(req.Messages)-1].Content), "blue") {
				t.Error("human answer missing")
			}
		}
		return omptest.Reply{Text: "done"}
	})
	fallback := false
	inbox := make(chan Control, 4)
	questions := 0
	result, err := Run(ctx, r, func(e Event) error {
		switch e.Kind {
		case "notice":
			if strings.Contains(e.Text, "native Persistent") {
				fallback = true
			}
		case "approval":
			t.Errorf("unexpected tool prompt %q", e.Text)
			inbox <- Control{Kind: "answer", ID: e.ID}
		case "question":
			questions++
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: true, Text: "blue"}
		}
		return nil
	}, inbox)
	if err != nil || result.State.Thinking == "persistent" || !fallback || questions != 1 || mock.Count() != 3 {
		t.Fatalf("thinking=%q configured=%q questions=%d requests=%d err=%v", result.State.Thinking, result.State.ConfiguredThinking, questions, mock.Count(), err)
	}
	if b, err := os.ReadFile(filepath.Join(r.Dir, "result.txt")); err != nil || string(b) != "verified" {
		t.Fatal("command did not run", err)
	}
}

// Check OMP's native selector against its own Codex catalog. Do not start
// an inference request or require a subscription in this test.
func TestRealOMPPersistentSelector(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(q omptest.Request) omptest.Reply { t.Error("unexpected inference"); return omptest.Reply{} })
	config := `providers:
  openai-codex:
    baseUrl: http://127.0.0.1:1
    api: openai-codex-responses
    auth: none
    models:
      - id: gpt-6.3-astra
        name: Catalog test
        reasoning: true
`
	if err := os.WriteFile(filepath.Join(mock.AgentDir, "models.yml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	r.Model = "openai-codex/gpt-6.3-astra"
	r.AllowedModels = []string{r.Model}
	p, err := launch(ctx, r, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close(false)
	state, _, err := p.startup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Model == nil || projectState(state).Model != r.Model || !slices.Contains(state.ThinkingLevels, "persistent") {
		t.Fatalf("unexpected catalog model %s levels=%v", projectState(state).Model, state.ThinkingLevels)
	}
	tr := turn{runtime: p}
	if err := tr.setModel(ctx, "", "persistent"); err != nil {
		t.Fatal(err)
	}
	state, err = p.GetState(ctx)
	if err != nil || projectState(state).Thinking != "persistent" {
		t.Fatalf("native thinking=%q err=%v", projectState(state).Thinking, err)
	}
}

// Gateways such as 9router-go may provide their catalog only via discovery.
// The temporary model policy must still permit an allowed discovered ID.
func TestRealOMPPersistentGateway(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Model != "local-model" {
			t.Errorf("unexpected model %s", req.Model)
		}
		return omptest.Reply{Text: "ok"}
	})
	mock.Discover(t)
	if _, err := Probe(ctx, r.Executable, r.Dir); err != nil {
		t.Fatal(err)
	}
	r.Thinking = "persistent"
	r.AllowedModels = []string{r.Model}
	r.AutoApprove = true
	res, err := Run(ctx, r, nil, nil)
	if err != nil || mock.Count() != 1 || res.Text != "ok" || res.State.Model != r.Model {
		t.Fatalf("gateway calls=%d model=%q err=%v", mock.Count(), res.State.Model, err)
	}
}
