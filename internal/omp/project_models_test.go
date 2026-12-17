package omp

import (
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

func TestProjectModelScope(t *testing.T) {
	r := Request{SessionID: "test", Dir: t.TempDir(), SessionDir: t.TempDir(), Prompt: "read",
		AllowedModels: []string{"gateway/vendor/model", "p/b"}}
	for _, bad := range []string{"", "@default", "outside/model"} {
		r.Model = bad
		if _, err := prompt(r); err == nil {
			t.Fatalf("accepted an unscoped selector %q", bad)
		}
	}
	r.Model = r.AllowedModels[0]
	if _, err := prompt(r); err != nil {
		t.Fatal(err)
	}
	for _, readOnly := range []bool{true, false} {
		r.ReadOnly = readOnly
		config := r.limitSettings()
		if !strings.Contains(config, `enabledModels: ["gateway/vendor/model","p/b"]`) || !strings.Contains(config, "modelFallback: false") {
			t.Fatal("missing OMP scope", config)
		}
	}
	turn := turn{allowedModels: r.AllowedModels}
	if err := turn.setModel(t.Context(), "outside/model", ""); err == nil {
		t.Fatal("live switch escaped the project scope")
	}
}

func TestRealOMPProjectModels(t *testing.T) {
	ctx, r := realOMP(t)
	r.AllowedModels = []string{omptest.Model}
	r.Prompt = "Delegate one task and report the result."
	r.ApprovalMode = "always-ask"
	mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
		if q.Model != "local-model" {
			t.Errorf("unexpected project model %q on request %d", q.Model, q.Number)
		}
		if q.Number == 1 {
			return omptest.Reply{Tool: "task", Args: map[string]any{
				"name": "child", "agent": "task", "task": "report child", "solutionSpace": "none",
			}}
		}
		return omptest.Reply{Text: "done"}
	})
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{
		"modelRoles": map[string]string{"tiny": omptest.ReasoningModel, "task": omptest.ReasoningModel},
		"task":       map[string]any{"agentModelOverrides": map[string]string{"task": omptest.ReasoningModel}},
	})
	var child bool
	inbox := make(chan Control, 4)
	res, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "approval" {
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: true}
		}
		if e.Kind == "usage" && e.Agent != "" {
			child = true
		}
		return nil
	}, inbox)
	if err != nil || !child || mock.Count() < 3 || res.State.Model != omptest.Model {
		t.Fatalf("scoped task: child=%t requests=%d model=%q err=%v", child, mock.Count(), res.State.Model, err)
	}
}
