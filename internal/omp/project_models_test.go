package omp

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
		for _, want := range []string{
			`enabledModels: ["gateway/vendor/model","p/b"]`, "retry:\n  modelFallback: false\n  fallbackChains:",
			"advisor:\n  enabled: false", "contextPromotion:\n  enabled: false", "compaction:\n  enabled: false", "  idleEnabled: false",
			"  describeForTextModels: false", "  questionRouting: active",
		} {
			if !strings.Contains(config, want) {
				t.Fatalf("missing %q in scoped overlay %q", want, config)
			}
		}
		for _, role := range []string{"judge", "tiny", "widget", "task", "memory", "smol"} {
			if !strings.Contains(config, "\n    "+role+": []\n") || !strings.Contains(config, "\n  "+role+`: "gateway/vendor/model"`) {
				t.Fatalf("missing primary or empty fallback chain for %s in %q", role, config)
			}
		}
		unrestricted := Request{ReadOnly: readOnly, MaxCost: 1, MaxAgents: 2}
		for _, key := range []string{"fallbackChains", "contextPromotion", "compaction", "models:", "images:", "modelRoles", "enabledModels"} {
			if strings.Contains(unrestricted.limitSettings(), key) {
				t.Errorf("unrestricted budget overlay changed %s", key)
			}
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
		"advisor":    map[string]bool{"enabled": true},
		"task": map[string]any{
			"agentModelOverrides": map[string]string{"task": omptest.ReasoningModel},
			"agentAdvisor":        map[string]string{"task": omptest.ReasoningModel},
			"agentPrewalk":        map[string]string{"task": omptest.ReasoningModel},
		},
	})
	roster := "advisors: [{name: audit, model: " + omptest.ReasoningModel + "}]\n"
	if err := os.WriteFile(filepath.Join(mock.AgentDir, "WATCHDOG.yml"), []byte(roster), 0600); err != nil {
		t.Fatal(err)
	}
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

// find asks the judge to inspect one file. A failure must not advance to a
// second model, even when it belongs to the same provider.
func TestRealOMPProjectJudgeFallback(t *testing.T) {
	ctx, r := realOMP(t)
	r.AllowedModels = []string{omptest.Model}
	r.Prompt = "Find the region lookup in region.go."
	if err := os.WriteFile(filepath.Join(r.Dir, "region.go"), []byte("package region\nfunc lookup() string { return \"region\" }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var judged atomic.Bool
	mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
		if q.Model != "local-model" {
			t.Errorf("unexpected project judge %q on request %d", q.Model, q.Number)
		}
		if q.Number == 1 {
			return omptest.Reply{Tool: "find", Args: map[string]any{
				"path": "region.go", "query": "region lookup", "grep_keywords": []string{"lookup"},
			}}
		}
		if len(q.Tools) == 0 {
			judged.Store(true)
			return omptest.Reply{Status: http.StatusBadRequest}
		}
		return omptest.Reply{Text: "done"}
	})
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{
		"find":  map[string]any{"enabled": "on", "verifyModel": omptest.ReasoningModel},
		"retry": map[string]any{"fallbackChains": map[string][]string{"judge": {omptest.ReasoningModel}}},
	})
	res, err := Run(ctx, r, nil, nil)
	if err != nil || !judged.Load() || res.Text != "done" {
		t.Fatalf("scoped judge: judged=%t requests=%d model=%q err=%v", judged.Load(), mock.Count(), res.State.Model, err)
	}
}

func TestRealOMPProjectContextMaintenance(t *testing.T) {
	// With promotion enabled OMP first tries a larger model. Otherwise
	// its summary requests go straight to the catalog's compactionModel.
	for _, mode := range []string{"promote", "compact"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.AllowedModels = []string{omptest.Model}
			r.ReadOnly = true
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				if q.Model != "local-model" {
					t.Errorf("unexpected project context model %q on request %d", q.Model, q.Number)
				}
				return omptest.Reply{Text: "done"}
			})
			catalog := filepath.Join(mock.AgentDir, "models.yml")
			data, err := os.ReadFile(catalog)
			if err != nil {
				t.Fatal(err)
			}
			models := strings.NewReplacer(
				"- id: local-model", `- id: local-model
        contextWindow: 100000
        contextPromotionTarget: local-thinking
        compactionModel: local-thinking`,
				"- id: local-thinking", `- id: local-thinking
        contextWindow: 200000`,
			).Replace(string(data))
			if err := os.WriteFile(catalog, []byte(models), 0600); err != nil {
				t.Fatal(err)
			}
			omptest.WriteConfig(t, mock.AgentDir, map[string]any{
				"contextPromotion": map[string]bool{"enabled": mode == "promote"},
				"compaction": map[string]any{
					"enabled": true, "asyncEnabled": false, "thresholdTokens": 25000,
					"keepRecentTokens": 50, "methodOrder": []string{"soft"},
				},
			})
			r.Prompt = strings.Repeat("region ", 34000)
			res, err := Run(ctx, r, nil, nil)
			if err != nil || res.State.Model != omptest.Model || mock.Count() != 1 {
				t.Fatalf("scoped context: requests=%d model=%q err=%v", mock.Count(), res.State.Model, err)
			}
		})
	}
}

// For a text-only model OMP would otherwise ask any available vision
// model for a description, even with the vision role pinned.
func TestRealOMPProjectImageFallback(t *testing.T) {
	ctx, r := realOMP(t)
	r.Model = omptest.ReasoningModel
	r.AllowedModels = []string{r.Model}
	r.Images = []Image{{MimeType: "image/png", Data: testPNG}}
	mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
		if q.Model != "local-thinking" {
			t.Errorf("unexpected project vision model %q", q.Model)
		}
		return omptest.Reply{Text: "done"}
	})
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{
		"images": map[string]any{"describeForTextModels": true, "questionRouting": "auto"},
	})
	res, err := Run(ctx, r, nil, nil)
	if err != nil || mock.Count() != 1 || res.State.Model != r.Model {
		t.Fatalf("scoped image: requests=%d model=%q err=%v", mock.Count(), res.State.Model, err)
	}
}

func TestScopedCompactControl(t *testing.T) {
	tr, events := collectingTurn()
	tr.allowedModels = []string{"provider/model"}
	if err := tr.control(t.Context(), Control{Kind: "compact"}); err != nil || tr.compactRequested || len(*events) != 1 || (*events)[0].Kind != "error" {
		t.Fatal("manual compaction must respect the project model list", err, *events)
	}
}
