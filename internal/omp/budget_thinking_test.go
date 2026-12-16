package omp

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

func runApproved(ctx context.Context, r Request) (Result, error) {
	in := make(chan Control, 8)
	return Run(ctx, r, func(e Event) error {
		if e.Kind == "approval" {
			in <- Control{Kind: "answer", ID: e.ID, Approved: true}
		}
		return nil
	}, in)
}

// The judge calls for auto thinking and smart stop detection reach the
// usage journal but bypass the native cost gate in OMP 19.7.0. A valid
// low classification alone costs more than the capped turn can spend.
func TestRealOMPBudgetedThinking(t *testing.T) {
	requireRealOMP(t)
	for _, mode := range []string{"read-only", "profile", "fixed", "uncapped"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.Model, r.Thinking = omptest.ReasoningModel, "auto"
			r.Prompt = "Check the measurements in this short report."
			r.TurnBudget = .000019
			config := map[string]any{}
			switch mode {
			case "read-only":
				r.ReadOnly = true
			case "profile":
				config["defaultThinkingLevel"] = "auto"
				r.Thinking = ""
			case "fixed":
				r.Thinking = "medium"
				r.TurnBudget, r.MaxCost = 0, .000019
				config["features"] = map[string]any{"unexpectedStopDetection": "smart"}
			case "uncapped":
				r.TurnBudget = 0
			}
			var judges atomic.Int64
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				if len(q.Tools) <= 1 {
					judges.Add(1)
					if mode == "fixed" {
						return omptest.Reply{Text: "no"}
					}
					return omptest.Reply{Text: "low"}
				}
				return omptest.Reply{Text: "The results agree."}
			})
			omptest.WriteConfig(t, mock.AgentDir, config)
			file := filepath.Join(mock.AgentDir, "config.yml")
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var notice bool
			res, err := Run(ctx, r, func(e Event) error {
				if e.Kind == "notice" && strings.Contains(e.Text, "auto thinking") {
					notice = true
				}
				return nil
			}, nil)
			s := res.State
			t.Logf("mode=%s calls=%d judges=%d thinking=%s configured=%s cost=%.6f notice=%t", mode, mock.Count(), judges.Load(), s.Thinking, s.ConfiguredThinking, res.Usage.CostUSD, notice)
			if err != nil || res.Text != "The results agree." || !res.Usage.CostKnown ||
				math.Abs(res.Usage.CostUSD-.00002*float64(mock.Count())) > 1e-12 || res.Usage.Total != 15*mock.Count() {
				t.Fatalf("unexpected answer or usage=%+v err=%v", res.Usage, err)
			}
			after, err := os.ReadFile(file)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("profile changed, read error=%v", err)
			}
			if mode == "uncapped" {
				if mock.Count() != 2 || judges.Load() != 1 || s.ConfiguredThinking != "auto" || s.Thinking != "low" || notice {
					t.Fatal("expected native classification")
				}
				return
			}
			if mock.Count() != 1 || judges.Load() != 0 || s.ConfiguredThinking == "auto" || s.Thinking == "" {
				t.Fatal("expected one foreground request with fixed effort")
			}
			if mode == "fixed" && (s.Thinking != "medium" || notice) || mode != "fixed" && !notice {
				t.Fatal("unexpected effort or missing operator notice")
			}
		})
	}
}

func TestRealOMPBudgetedChildThinking(t *testing.T) {
	requireRealOMP(t)
	for _, tc := range []struct {
		name                    string
		budget                  float64
		calls, children, labels int64
		code                    string
	}{
		{"no-label", .000059, 3, 1, 0, "cost_cap"},
		{"before-label", .000019, 1, 0, 0, "cost_cap"},
		{"after-label", .000079, 4, 1, 1, "cost_cap"},
		{"blank-label", .000099, 5, 1, 1, ""},
		{"number", .000099, 4, 1, 0, ""},
		{"greeting", .000099, 4, 1, 0, ""},
		{"unavailable", .000099, 4, 1, 0, ""},
		{"eval-named", .000099, 3, 1, 0, ""},
		{"eval-auto", .000099, 4, 1, 1, ""},
		{"eval-number", .000099, 3, 1, 0, ""},
		{"complete", .000099, 5, 1, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.Thinking, r.TurnBudget = "off", tc.budget
			r.Prompt = "Delegate a report and review the results."
			r.ApprovalMode = "always-ask"
			var child, auxiliary atomic.Int64
			assignment := "Check the measurements in the report."
			switch tc.name {
			case "number", "eval-number":
				assignment = "42"
			case "greeting":
				assignment = "Hello there, good morning!"
			}
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				if len(q.Tools) <= 1 {
					auxiliary.Add(1)
					if tc.name == "blank-label" {
						return omptest.Reply{Text: " "}
					}
					return omptest.Reply{Text: "<title>Local report</title>"}
				}
				if q.Number == 1 {
					if strings.HasPrefix(tc.name, "eval-") {
						label := " "
						if tc.name == "eval-named" {
							label = "Report"
						}
						code := fmt.Sprintf(`await (await agent(%q, {agent:"task", label:%q})).wait()`, assignment, label)
						return omptest.Reply{Tool: "eval", Args: map[string]any{"language": "js", "code": code}}
					}
					return omptest.Reply{Tool: "task", Args: map[string]any{
						"name": "leaf", "agent": "task", "task": assignment, "solutionSpace": "none",
					}}
				}
				if q.Model == "local-thinking" {
					child.Add(1)
					return omptest.Reply{Text: "child replied", Delay: 600 * time.Millisecond}
				}
				return omptest.Reply{Text: "The report checks out."}
			})
			config := map[string]any{
				"task": map[string]any{"agentModelOverrides": map[string]any{"task": omptest.ReasoningModel}},
			}
			if tc.name != "no-label" {
				config["modelRoles"] = map[string]any{"tiny": omptest.Model}
			}
			if tc.name == "unavailable" {
				config["modelRoles"] = map[string]any{"tiny": "catdori-test/unavailable"}
			}
			if strings.HasPrefix(tc.name, "eval-") {
				config["eval"] = map[string]any{"js": true, "py": false, "autoProvision": false}
			}
			if tc.name == "blank-label" {
				// OMP can try another paid model when the title is empty.
				config["modelRoles"] = map[string]any{"tiny": omptest.Model, "commit": omptest.ReasoningModel}
				config["retry"] = map[string]any{"modelFallback": true}
			}
			omptest.WriteConfig(t, mock.AgentDir, config)
			file := filepath.Join(mock.AgentDir, "config.yml")
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			res, err := runApproved(ctx, r)
			b, readErr := os.ReadFile(res.State.SessionFile)
			if readErr != nil {
				t.Fatalf("read journal: %v, turn error=%v", readErr, err)
			}
			if after, readErr := os.ReadFile(file); readErr != nil || !bytes.Equal(before, after) {
				t.Fatal("turn changed the user's profile")
			}
			labels := int64(bytes.Count(b, []byte(`"purpose":"task-label"`)))
			t.Logf("mode=%s calls=%d child=%d labels=%d auxiliary=%d cost=%.6f known=%t code=%s", tc.name, mock.Count(), child.Load(), labels, auxiliary.Load(), res.Usage.CostUSD, res.Usage.CostKnown, res.Code)
			// An extension abort can leave a zero-token interrupted request.
			// Preserve the measured charges and allow that total to be incomplete.
			if (err != nil) != (tc.code != "") || res.Code != tc.code || res.Retryable || mock.Count() != tc.calls ||
				child.Load() != tc.children || labels != tc.labels || auxiliary.Load() != labels ||
				res.Usage.Total != 15*tc.calls || !res.Usage.CostKnown && tc.name != "after-label" ||
				math.Abs(res.Usage.CostUSD-.00002*float64(tc.calls)) > 1e-12 {
				t.Fatalf("unexpected subagent usage=%+v err=%v", res.Usage, err)
			}
		})
	}
}
