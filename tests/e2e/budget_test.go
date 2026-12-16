package e2e

import (
	"math"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// A duplicated empty response would leave only $0.00090 after the restart
// and incorrectly block a second job that fits in the actual $0.00094.
func TestCompiledEmptyRetryBudget(t *testing.T) {
	bin := binary(t)
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		if r.Number <= 2 {
			return omptest.Reply{}
		}
		return omptest.Reply{Text: "completed after retry"}
	})
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "budget", "path": temp(t)}, &p, "")
	var first hub.Task
	// An edit task loads the native observer for separate model calls.
	s.call("POST", "tasks", request(p.ID, "edit", "Edit the report."), &first, "")
	complete := s.await("empty response recovery", func(v hub.Snapshot) bool {
		return len(v.Tasks) == 1 && v.Tasks[0].ID == first.ID && v.Tasks[0].Status == hub.Completed
	})
	check := func(v hub.Snapshot) {
		t.Helper()
		if len(v.Tasks) != 1 || len(v.Usage) != 3 || len(v.Sessions) != 1 || v.Sessions[0].Tokens != 45 ||
			v.Tasks[0].ID != first.ID || v.Tasks[0].Attempts != 1 || !v.Tasks[0].CostKnown ||
			math.Abs(v.Tasks[0].Cost-0.00006) > 1e-12 || provider.Count() != 3 {
			t.Fatalf("unexpected metering requests=%d charges=%d tasks=%d", provider.Count(), len(v.Usage), len(v.Tasks))
		}
	}
	check(complete)
	s.shutdown()
	s.start()
	var restored hub.Snapshot
	s.call("GET", "snapshot", nil, &restored, "")
	check(restored)
	s.call("PATCH", "settings", map[string]any{"daily_budget": 0.001}, nil, "")
	next := request(p.ID, "question", "Check the project status.")
	next.EstimateUSD = 0.00092
	var second hub.Task
	s.call("POST", "tasks", next, &second, "")
	s.await("next job under daily budget", func(v hub.Snapshot) bool {
		for _, task := range v.Tasks {
			if task.ID == second.ID {
				if strings.Contains(task.Reason, "budget limit") {
					t.Fatal("incorrectly blocked an affordable task")
				}
				return task.Status == hub.Completed && task.Attempts == 1
			}
		}
		return false
	})
	s.shutdown()
	if provider.Count() != 4 {
		t.Fatalf("expected one more call, got %d total", provider.Count())
	}
	t.Logf("restored charges=%d tokens=%d cost=%.5f next estimate=%.5f calls=%d", len(restored.Usage), restored.Sessions[0].Tokens, restored.Tasks[0].Cost, next.EstimateUSD, provider.Count())
}
