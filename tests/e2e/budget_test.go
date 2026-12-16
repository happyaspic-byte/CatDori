package e2e

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

// A shrinking context must not free a reservation for already incurred costs.
// Hold the model reply until the CLI's compact command reaches the worker.
func TestCompiledReadOnlyCompactionBudget(t *testing.T) {
	bin := binary(t)
	waiting, ready := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(ready) })
	defer release()
	provider := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		switch req.Number {
		case 1:
			return omptest.Reply{Text: "first answer"}
		case 2:
			close(waiting)
			select {
			case <-ready:
			case <-t.Context().Done():
			}
			return omptest.Reply{Text: "second answer"}
		default:
			return omptest.Reply{Text: "condensed context"}
		}
	})
	omptest.WriteConfig(t, provider.AgentDir, map[string]any{
		"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}},
	})
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "context", "path": temp(t)}, &p, "")
	var task hub.Task
	s.call("POST", "tasks", request(p.ID, "question", strings.Repeat("region ", 3000)), &task, "")
	first := s.await("first answer", func(v hub.Snapshot) bool {
		return len(v.Tasks) == 1 && v.Tasks[0].Status == hub.Completed
	})
	if provider.Count() != 1 || len(first.Sessions) != 1 || first.Sessions[0].Tokens != 15 {
		t.Fatal("unexpected first turn")
	}
	sid := first.Sessions[0].ID
	s.cli("session", "send", sid, "finalize")
	select {
	case <-waiting:
	case <-time.After(2 * time.Minute):
		t.Fatal("follow-up request missing")
	}
	s.queueCompaction(sid)
	release()
	done := s.await("completed compaction", func(v hub.Snapshot) bool {
		return v.Tasks[0].Status == hub.Completed && v.Tasks[0].Attempts == 2
	})
	s.checkSummaryBudget("read-only", provider, p.ID, task.ID, sid, done)
}

// No compact command or lifecycle notice announces these summaries.
// Omitting even one would let an unaffordable task start after a restart.
func TestCompiledBackgroundBudget(t *testing.T) {
	bin := binary(t)
	provider := omptest.Start(t, func(omptest.Request) omptest.Reply {
		return omptest.Reply{Text: "brief reply"}
	})
	omptest.WriteConfig(t, provider.AgentDir, map[string]any{"compaction": map[string]any{
		"thresholdTokens": 3000, "keepRecentTokens": 50, "methodOrder": []string{"soft"},
	}})
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "summary", "path": temp(t)}, &p, "")
	var task hub.Task
	s.call("POST", "tasks", request(p.ID, "question", strings.Repeat("region ", 6500)), &task, "")
	done := s.await("answer with background summaries", func(v hub.Snapshot) bool {
		return len(v.Tasks) == 1 && v.Tasks[0].Status == hub.Completed
	})
	if len(done.Sessions) != 1 || done.Tasks[0].Attempts != 1 || provider.Count() != 3 {
		t.Fatalf("expected one foreground reply and two summaries, got %d calls", provider.Count())
	}
	s.checkSummaryBudget("background", provider, p.ID, task.ID, done.Sessions[0].ID, done)
}

func TestCompiledChildBudget(t *testing.T) {
	bin, dir := binary(t), temp(t)
	provider := omptest.ChildSummaries(t, dir, omptest.ChildScenario{Depth: 1})
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "child", "path": dir}, &p, "")
	s.call("PATCH", "settings", map[string]any{"approval_mode": "always-ask", "max_agents": 2}, nil, "")
	var task hub.Task
	s.call("POST", "tasks", request(p.ID, "edit", "Delegate one task using a native subagent."), &task, "")
	approved := map[string]bool{}
	done := s.await("native task and its summaries", func(v hub.Snapshot) bool {
		for _, a := range v.Approvals {
			if a.TaskID == task.ID && a.Kind == "approval" && a.Status == "pending" && !approved[a.ID] {
				approved[a.ID] = true
				s.call("POST", "approvals/"+a.ID+"/approve", nil, nil, "")
			}
		}
		return len(v.Tasks) == 1 && v.Tasks[0].Status == hub.Completed
	})
	if len(done.Sessions) != 1 || len(approved) == 0 || done.Tasks[0].Attempts != 1 || provider.Count() < 6 {
		t.Fatalf("unexpected native task result, approvals=%d calls=%d", len(approved), provider.Count())
	}
	s.checkSummaryBudget("child", provider, p.ID, task.ID, done.Sessions[0].ID, done)
}

// A completed subagent can cost more than the amount carried in the
// parent tool result. Retrying the same session must not add that
// difference to the remaining monthly allowance.
func TestCompiledChildRetryBudget(t *testing.T) {
	bin, dir := binary(t), temp(t)
	var retry atomic.Bool
	var follow atomic.Int64
	provider := omptest.ChildSummaries(t, dir, omptest.ChildScenario{
		Depth: 1,
		ParentReply: func(q omptest.Request) omptest.Reply {
			if retry.Load() {
				if follow.Add(1) <= 2 {
					return omptest.Reply{Tool: "read", Args: map[string]any{"path": "child.txt"}}
				}
				return omptest.Reply{Text: "unexpected"}
			}
			if q.Number >= 7 {
				return omptest.Reply{Text: " "} // native empty-response retries
			}
			return omptest.Reply{Text: "interim reply"}
		},
	})
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "retry", "path": dir}, &p, "")
	var task hub.Task
	s.call("POST", "tasks", request(p.ID, "edit", "Delegate one research task."), &task, "")
	wait := func(attempts int) hub.Snapshot {
		return s.await("worker settlement", func(v hub.Snapshot) bool {
			for _, a := range v.Approvals {
				if a.TaskID == task.ID && a.Kind == "approval" && a.Status == "pending" {
					s.call("POST", "approvals/"+a.ID+"/approve", nil, nil, "")
				}
			}
			return len(v.Tasks) == 1 && v.Tasks[0].Attempts == attempts && (v.Tasks[0].Status == hub.Failed || v.Tasks[0].Status == hub.Completed)
		})
	}
	first := wait(1)
	used := first.Tasks[0].Cost
	if first.Tasks[0].Status != hub.Failed || !first.Tasks[0].CostKnown || provider.Count() != 10 ||
		math.Abs(used-.0002) > 1e-12 || len(first.Sessions) != 1 || first.Sessions[0].Tokens != 150 {
		t.Fatalf("expected ten charged calls before retry, calls=%d used=%.6f", provider.Count(), used)
	}
	s.shutdown()
	s.start()
	monthly := used + .000019
	s.call("PATCH", "settings", map[string]any{"daily_budget": .01, "monthly_budget": monthly}, nil, "")
	retry.Store(true)
	s.cli("task", "retry", task.ID)
	end := wait(2)
	s.shutdown()
	last := end.Tasks[0]
	t.Logf("child retry monthly=%.6f prior=%.6f calls=%d total=%.6f status=%s", monthly, used, follow.Load(), last.Cost, last.Status)
	if follow.Load() != 1 || provider.Count() != 11 || last.Status != hub.Failed || !strings.Contains(strings.ToLower(last.Reason), "cost") ||
		math.Abs(last.Cost-.00022) > 1e-12 || len(end.Sessions) != 1 || end.Sessions[0].ID != first.Sessions[0].ID ||
		end.Sessions[0].Tokens != 165 || len(end.Usage) != 11 {
		t.Fatal("the first retry call should exhaust the remaining allowance")
	}
}

func (s *service) checkSummaryBudget(label string, provider *omptest.Server, projectID, taskID, sid string, done hub.Snapshot) {
	t := s.t
	t.Helper()
	calls := provider.Count()
	cost := float64(calls) * 0.00002
	check := func(v hub.Snapshot) {
		t.Helper()
		if len(v.Tasks) != 1 || len(v.Sessions) != 1 {
			t.Fatal("expected the same single task and session")
		}
		if calls < 3 || int64(len(v.Usage)) != calls || v.Sessions[0].ID != sid ||
			v.Sessions[0].Tokens != 15*calls || v.Tasks[0].ID != taskID || !v.Tasks[0].CostKnown ||
			math.Abs(v.Tasks[0].Cost-cost) > 1e-12 {
			t.Fatalf("calls=%d charges=%d tokens=%d cost=%.5f", calls, len(v.Usage), v.Sessions[0].Tokens, v.Tasks[0].Cost)
		}
	}
	check(done)
	s.shutdown()
	s.start()
	var after hub.Snapshot
	s.call("GET", "snapshot", nil, &after, "")
	check(after)
	const daily = 0.001
	s.call("PATCH", "settings", map[string]any{"daily_budget": daily}, nil, "")
	input := request(projectID, "question", "Can this start?")
	input.EstimateUSD = daily - cost + 0.00001
	var next hub.Task
	s.call("POST", "tasks", input, &next, "")
	s.await("over-budget hold", func(v hub.Snapshot) bool {
		for _, q := range v.Tasks {
			if q.ID == next.ID {
				if q.Attempts != 0 {
					t.Fatal("over-budget task dispatched")
				}
				return q.Status == hub.Blocked && strings.Contains(q.Reason, "budget limit")
			}
		}
		return false
	})
	s.shutdown()
	if provider.Count() != calls {
		t.Fatal("unexpected model request while held")
	}
	t.Logf("%s restored calls=%d charges=%d tokens=%d cost=%.5f next estimate=%.5f held=true", label, calls, len(after.Usage), after.Sessions[0].Tokens, after.Tasks[0].Cost, input.EstimateUSD)
}

func (s *service) queueCompaction(sid string) {
	s.t.Helper()
	s.cli("session", "compact", sid)
	s.await("queued compaction", func(hub.Snapshot) bool {
		var messages []hub.Message
		s.call("GET", "sessions/"+sid+"/messages", nil, &messages, "")
		for _, m := range messages {
			if m.Kind == "system" && m.Text == "OMP compact queued for end of turn" {
				return true
			}
		}
		return false
	})
}

// OMP 19.7.0 queues abort behind manual compaction. Hold the second
// summary past shutdown so that history cannot be confirmed. Completed
// charges and the unknown remainder must survive a hub restart.
func TestCompiledSummaryCancellation(t *testing.T) {
	bin := binary(t)
	for _, mode := range []string{"question", "edit"} {
		t.Run(mode, func(t *testing.T) {
			ready := make(chan struct{})
			release := sync.OnceFunc(func() { close(ready) })
			defer release()
			provider := omptest.Start(t, func(req omptest.Request) omptest.Reply {
				switch req.Number {
				case 1:
					select {
					case <-ready:
					case <-t.Context().Done():
					}
					return omptest.Reply{Text: "answer"}
				case 2:
					return omptest.Reply{Text: "first summary"}
				default:
					return omptest.Reply{Text: "pending", Delay: time.Minute}
				}
			})
			omptest.WriteConfig(t, provider.AgentDir, map[string]any{"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}}})
			s := launch(t, bin)
			var p hub.Project
			s.call("POST", "projects", map[string]any{"name": "stop-summary", "path": temp(t)}, &p, "")
			var task hub.Task
			s.call("POST", "tasks", request(p.ID, mode, strings.Repeat("region ", 3000)), &task, "")
			first := s.await("live model request", func(v hub.Snapshot) bool {
				return provider.Count() == 1 && len(v.Sessions) == 1 && v.Sessions[0].Status == hub.Running
			})
			sid := first.Sessions[0].ID
			s.queueCompaction(sid)
			release()
			s.await("second summary", func(v hub.Snapshot) bool {
				if v.Tasks[0].Status == hub.Completed {
					t.Fatalf("premature completion, requests=%d", provider.Count())
				}
				return provider.Count() == 3
			})
			s.cli("task", "cancel", task.ID)
			result := s.await("interrupted summary receipt", func(v hub.Snapshot) bool {
				return len(v.Tasks) == 1 && v.Tasks[0].Status == hub.Failed
			})
			check := func(v hub.Snapshot, stage string) {
				t.Helper()
				if len(v.Tasks) != 1 || len(v.Sessions) != 1 {
					t.Fatal("unexpected number of tasks or sessions")
				}
				job, session := v.Tasks[0], v.Sessions[0]
				var charged, missing int
				for _, u := range v.Usage {
					if u.TokensMissing && !u.CostKnown && u.Total == 0 && u.Cost == 0 {
						missing++
					}
					if u.Total == 15 && u.CostKnown && math.Abs(u.Cost-.00002) < 1e-12 && u.Model == omptest.Model {
						charged++
					}
				}
				t.Logf("summary %s %s requests=%d task=%s session=%s attempts=%d tokens=%d cost=%.5f taskKnown=%t sessionKnown=%t charged=%d missing=%d", mode, stage, provider.Count(),
					job.Status, session.Status, job.Attempts, session.Tokens, job.Cost, job.CostKnown, session.CostKnown, charged, missing)
				if provider.Count() != 3 || job.ID != task.ID || session.ID != sid || job.Attempts != 1 ||
					job.Status != hub.Failed || session.Status != hub.Failed || !strings.Contains(job.Reason, "unconfirmed OMP session history") {
					t.Fatal("expected a single interrupted attempt with an explicit history warning")
				}
				if session.Tokens != 30 || math.Abs(job.Cost-.00004) > 1e-12 || math.Abs(session.Cost-job.Cost) > 1e-12 ||
					job.CostKnown || session.CostKnown || len(v.Usage) != 3 || charged != 2 || missing != 1 {
					t.Fatal("lost or repeated usage or missing uncertainty flag")
				}
			}
			check(result, "before")
			s.shutdown()
			s.start()
			var after hub.Snapshot
			s.call("GET", "snapshot", nil, &after, "")
			check(after, "restored")
			s.shutdown()
		})
	}
}
