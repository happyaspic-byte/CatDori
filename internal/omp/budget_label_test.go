package omp

import (
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// A title call retries transient HTTP errors even when model fallback is
// off. Settle the second foreground charge during that retry's backoff.
func TestRealOMPLabelRetryBudget(t *testing.T) {
	requireRealOMP(t)
	for _, mode := range []string{"roles", "offline"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.Thinking, r.ApprovalMode, r.TurnBudget = "off", "always-ask", .000039
			r.Prompt = "Delegate a report and review the results."
			var labels, main, child atomic.Int64
			started := make(chan struct{})
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				if len(q.Tools) <= 1 {
					if labels.Add(1) == 1 {
						close(started)
						return omptest.Reply{Status: 503}
					}
					return omptest.Reply{Text: "<title>Unwanted retry</title>"}
				}
				if q.Model == "local-thinking" {
					child.Add(1)
					return omptest.Reply{Text: "child replied", Delay: 2 * time.Second}
				}
				if main.Add(1) == 1 {
					return omptest.Reply{Tool: "task", Args: map[string]any{
						"name": "leaf", "agent": "task", "task": "Check the measurements in the report.", "solutionSpace": "none",
					}}
				}
				select {
				case <-started:
				case <-time.After(10 * time.Second):
					t.Error("task label never started")
				}
				return omptest.Reply{Text: "Report reviewed.", Delay: 150 * time.Millisecond}
			})
			config := map[string]any{
				"task": map[string]any{"agentModelOverrides": map[string]any{"task": omptest.ReasoningModel}},
			}
			if mode == "roles" {
				config["modelRoles"] = map[string]any{"tiny": omptest.Model, "commit": omptest.ReasoningModel}
			} else {
				// Even without a title role OMP can use the active model.
				config["models"] = map[string]any{"offline": true}
			}
			omptest.WriteConfig(t, mock.AgentDir, config)
			res, err := runApproved(ctx, r)
			u := res.Usage
			t.Logf("label retry mode=%s calls=%d main=%d child=%d labels=%d code=%s tokens=%d cost=%.6f known=%t",
				mode, mock.Count(), main.Load(), child.Load(), labels.Load(), res.Code, u.Total, u.CostUSD, u.CostKnown)
			// The first child request can already be in flight at exhaustion.
			if err == nil || res.Code != "cost_cap" || res.Retryable || labels.Load() != 1 || main.Load() != 2 ||
				child.Load() > 1 || u.Total != 30 || math.Abs(u.CostUSD-.00004) > 1e-12 || u.CostKnown {
				t.Fatalf("unexpected title attempts or settlement=%+v err=%v", u, err)
			}
		})
	}
}

// A task label shares the task's signal, but a blocking task never
// appears in the job list and a fast child used to leave it too soon.
// In both cases a transient title failure could outlive the budget.
func TestRealOMPLabelLifetime(t *testing.T) {
	requireRealOMP(t)
	for _, tc := range []struct {
		mode   string
		cap    float64
		billed int64
	}{
		{"async", .000059, 3},
		{"offline", .000059, 3},
		{"blocking", .000039, 2},
		{"funded", .000119, 5},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.Thinking, r.ApprovalMode, r.TurnBudget = "off", "always-ask", tc.cap
			r.Prompt = "Delegate a local report and write the result."
			agent := "task"
			if tc.mode == "blocking" {
				agent = "inline"
			}
			var labels, main, child atomic.Int64
			started, unavailable := make(chan struct{}), make(chan struct{})
			await := func(ch <-chan struct{}) {
				select {
				case <-ch:
				case <-time.After(10 * time.Second):
					t.Error("child and label requests did not overlap")
				}
			}
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				if len(q.Tools) <= 1 {
					if labels.Add(1) == 1 {
						await(started)
						close(unavailable)
						return omptest.Reply{Status: 503}
					}
					return omptest.Reply{Text: "<title>Local report</title>"}
				}
				if q.Model == "local-thinking" {
					if child.Add(1) == 1 {
						close(started)
						await(unavailable)
						if agent == "inline" {
							return omptest.Reply{Tool: "bash", Args: map[string]any{"command": "sleep 2"}}
						}
					}
					return omptest.Reply{Text: "child finished"}
				}
				switch main.Add(1) {
				case 1:
					return omptest.Reply{Tool: "task", Args: map[string]any{
						"name": "leaf", "agent": agent, "task": "Review the local report.", "solutionSpace": "none",
					}}
				case 2:
					await(unavailable)
					return omptest.Reply{Tool: "write", Args: map[string]any{
						"path": "review.txt", "content": "Reviewed.\n",
					}, Delay: 120 * time.Millisecond}
				default:
					return omptest.Reply{Text: "The report is ready."}
				}
			})
			cfg := map[string]any{
				"task": map[string]any{"agentModelOverrides": map[string]any{agent: omptest.ReasoningModel}},
			}
			if tc.mode == "offline" {
				cfg["models"] = map[string]any{"offline": true}
			} else {
				cfg["modelRoles"] = map[string]any{"tiny": omptest.Model}
			}
			omptest.WriteConfig(t, mock.AgentDir, cfg)
			if agent == "inline" {
				dir := filepath.Join(mock.AgentDir, "agents")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				def := "---\nname: inline\ndescription: Local reviewer\nblocking: true\n---\nReview the local report.\n"
				if err := os.WriteFile(filepath.Join(dir, "inline.md"), []byte(def), 0600); err != nil {
					t.Fatal(err)
				}
			}
			in := make(chan Control, 4)
			approvals := 0
			res, err := Run(ctx, r, func(e Event) error {
				if e.Kind == "approval" {
					approvals++
					if approvals == 2 {
						// Keep the session open longer than the retry delay.
						select {
						case <-time.After(1500 * time.Millisecond):
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					in <- Control{Kind: "answer", ID: e.ID, Approved: true}
				}
				return nil
			}, in)
			u := res.Usage
			t.Logf("lifetime mode=%s requests=%d labels=%d approvals=%d code=%s tokens=%d known=%t",
				tc.mode, mock.Count(), labels.Load(), approvals, res.Code, u.Total, u.CostKnown)
			if child.Load() != 1 || mock.Count() != tc.billed+1 || u.Total != 15*tc.billed ||
				math.Abs(u.CostUSD-.00002*float64(tc.billed)) > 1e-12 {
				t.Fatalf("unexpected requests or usage=%+v err=%v", u, err)
			}
			if tc.mode == "funded" {
				if err != nil || !u.CostKnown || labels.Load() != 2 || approvals != 2 {
					t.Fatalf("expected a successful retry, err=%v", err)
				}
			} else if err == nil || res.Code != "cost_cap" || res.Retryable || labels.Load() != 1 || u.CostKnown {
				t.Fatalf("expected an interrupted title and no retry, err=%v", err)
			}
		})
	}
}

// Hold both children and the foreground request open during a title retry.
// The only new cost signal is another title, written outside the agent loop.
func TestRealOMPParallelLabelBudget(t *testing.T) {
	requireRealOMP(t)
	observer, err := filepath.Abs("testdata/label-balance.ts")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"limited", "funded"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.Thinking, r.ApprovalMode, r.TurnBudget = "off", "always-ask", .000039
			if mode == "funded" {
				r.TurnBudget = .000399
			}
			r.Prompt = "Delegate two independent checks and review both results."
			var waiting, labels, children atomic.Int64
			started := make(chan struct{})
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				if q.Number == 1 {
					return omptest.Reply{Tool: "task", Args: map[string]any{
						"context": "Check the local report.",
						"tasks": []any{
							map[string]any{"name": "north", "agent": "task", "task": "Inspect the northern totals.", "solutionSpace": "none"},
							map[string]any{"name": "south", "agent": "task", "task": "Inspect the southern totals.", "solutionSpace": "none"},
						},
					}}
				}
				if waiting.Add(1) == 5 {
					close(started)
				}
				select {
				case <-started:
				case <-time.After(12 * time.Second):
					t.Error("requests did not overlap")
					return omptest.Reply{Status: 400}
				}
				if len(q.Tools) <= 1 {
					if labels.Add(1) == 1 {
						return omptest.Reply{Status: 503}
					}
					return omptest.Reply{Text: "<title>Regional totals</title>", Delay: 100 * time.Millisecond}
				}
				if q.Model == "local-thinking" {
					children.Add(1)
					return omptest.Reply{Text: "Figures confirmed.", Delay: 2400 * time.Millisecond}
				}
				return omptest.Reply{Text: "Report reviewed.", Delay: 2 * time.Second}
			})
			omptest.WriteConfig(t, mock.AgentDir, map[string]any{
				"extensions": []string{observer},
				"task":       map[string]any{"batch": true, "agentModelOverrides": map[string]any{"task": omptest.ReasoningModel}},
				"modelRoles": map[string]any{"tiny": omptest.Model},
			})
			res, err := runApproved(ctx, r)
			u := res.Usage
			t.Logf("parallel mode=%s requests=%d labels=%d children=%d code=%s tokens=%d known=%t",
				mode, mock.Count(), labels.Load(), children.Load(), res.Code, u.Total, u.CostKnown)
			if children.Load() != 2 || math.Abs(u.CostUSD-.00002*float64(u.Total)/15) > 1e-12 {
				t.Fatalf("unexpected child work or charges=%+v err=%v", u, err)
			}
			// Another title can retry less than a millisecond after a charge.
			// Check the debit at append, independently of wall-clock jitter.
			want := "19\nrestored\n"
			if mode == "funded" {
				want = "379\n359\nrestored\n"
			}
			limits, readErr := os.ReadFile(filepath.Join(r.Dir, "limits"))
			t.Logf("title limits at append in microdollars: %q", limits)
			if readErr != nil || string(limits) != want {
				t.Errorf("limit after each paid label = %q, want %q, read error: %v", limits, want, readErr)
			}
			if mode == "limited" {
				if err == nil || res.Code != "cost_cap" || res.Retryable || labels.Load() != 2 || mock.Count() != 6 ||
					u.Total != 30 || u.CostKnown {
					t.Fatalf("expected one paid title and no retry, usage=%+v err=%v", u, err)
				}
			} else if err != nil || labels.Load() != 3 || mock.Count() != 8 || u.Total != 105 || !u.CostKnown {
				t.Fatalf("expected a successful retry and two paid titles, usage=%+v err=%v", u, err)
			}
		})
	}
}
