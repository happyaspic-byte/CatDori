package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// This runs the installed OMP process. Only the provider is simulated.
func TestRealWorkerOMP(t *testing.T) {
	if os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_OMP_TEST=1 with OMP on PATH")
	}
	var resumed, inspected atomic.Bool
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		body, _ := json.Marshal(r.Messages)
		switch r.Number {
		case 1:
			return omptest.Reply{Tool: "write", Args: map[string]any{"path": "note.txt", "content": "worker proof\n"}}
		case 2:
			return omptest.Reply{Text: "writer-finished"}
		case 3:
			resumed.Store(strings.Contains(string(body), "writer-finished"))
			return omptest.Reply{Text: "resumed"}
		case 4:
			inspected.Store(strings.Contains(string(body), "+worker proof") && !strings.Contains(string(body), "writer-finished"))
			return omptest.Reply{Text: "reviewed"}
		}
		return omptest.Reply{Text: "unexpected"}
	})
	target := probe(t, local(t))
	if target.Identity == "" {
		t.Fatal("no worker identity")
	}
	// The target checkout has a private, repository-local Git identity.
	initTestRepo(t, target.Root)
	j := Job{ID: token(), TaskID: "writer", Dir: ".", Prompt: "Write a note.", Session: "logical-1", Mode: "run",
		Worktree: true, Commit: true, Test: []string{"git", "diff", "--exit-code"}, Model: omptest.Model, ApprovalMode: "always-ask", TimeoutSec: 60}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	target.SuperkitPath = filepath.Join(tmp(t), "absent")
	caps, err := Inspect(ctx, target, ".")
	must(t, err)
	if !caps.Extension || provider.Count() != 0 {
		t.Fatal("missing optional extension blocked base OMP discovery or triggered inference")
	}
	s, approvals := turn(t, ctx, target, j)
	if s.State != Succeeded || s.SHA == "" || s.SHA == s.Worktree.Base || s.Test == nil || !s.Test.Passed ||
		s.Result.Usage.Total == 0 || s.Result.Text != "writer-finished" || approvals != 1 {
		t.Fatalf("writer state=%s err=%q SHA=%s text=%q tokens=%d approvals=%d calls=%d", s.State, s.Error, s.SHA, s.Result.Text, s.Result.Usage.Total, approvals, provider.Count())
	}
	if _, err := os.Stat(filepath.Join(target.Root, "note.txt")); !os.IsNotExist(err) {
		t.Fatal("writer modified project root")
	}
	b, err := os.ReadFile(filepath.Join(s.Worktree.Path, "note.txt"))
	must(t, err)
	if strings.TrimSpace(string(b)) != "worker proof" {
		t.Fatal("missing worker edit")
	}
	j.ID, j.Prompt = token(), "Continue the previous conversation."
	s2, _ := turn(t, ctx, target, j)
	if !resumed.Load() || s2.Result.State.SessionID != s.Result.State.SessionID || s2.Result.Text != "resumed" || s2.SHA != s.SHA || s2.State != Succeeded {
		t.Fatalf("failed resume: %s %q, resumed=%v", s2.State, s2.Error, resumed.Load())
	}
	review := Job{ID: token(), TaskID: j.TaskID, Dir: ".", Mode: "review", SHA: s.SHA, Session: j.Session,
		Model: omptest.Model, Prompt: "Independently review the attached diff.", TimeoutSec: 60}
	s3, _ := turn(t, ctx, target, review)
	if !inspected.Load() || s3.Result.State.SessionID == s.Result.State.SessionID || s3.Result.Text != "reviewed" || s3.State != Succeeded || s3.SHA != s.SHA || provider.Count() != 4 {
		t.Fatalf("review failed: %s %q, inspected=%v calls=%d", s3.State, s3.Error, inspected.Load(), provider.Count())
	}
	t.Logf("OMP writer approved, committed, tested and resumed at %s; independent read-only review got exact diff", s.SHA)
}

func turn(t *testing.T, ctx context.Context, target Target, j Job, beforeApproval ...omp.Control) (Snapshot, int) {
	t.Helper()
	s, err := Start(ctx, target, j)
	must(t, err)
	approvals := 0
	for {
		for _, e := range s.Events {
			if e.Event.Kind == "approval" {
				approvals++
				for _, control := range beforeApproval {
					must(t, Control(ctx, target, j.ID, control))
				}
				beforeApproval = nil
				if target.Host != "" {
					// Exercise SSH replay and conflicts with an active OMP
					// recipient held open by this pending tool approval.
					checkControlReplay(t, target, j.ID)
				}
				must(t, Control(ctx, target, j.ID, omp.Control{Kind: "answer", ID: e.Event.ID, Approved: true}))
			}
		}
		if s.Terminal() && !s.More {
			return s, approvals
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(120 * time.Millisecond):
		}
		s, err = Poll(ctx, target, j.ID, s.Cursor)
		must(t, err)
	}
}

// Reopening a known conversation must fail before a model call if its
// transcript volume disappears, even if an empty directory replaces it.
func TestRealWorkerRequiresSessionHistory(t *testing.T) {
	if os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_OMP_TEST=1 with OMP on PATH")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		if r.Number == 1 {
			return omptest.Reply{Text: "saved answer"}
		}
		for _, m := range r.Messages {
			if m.Role == "assistant" && strings.Contains(string(m.Content), "saved answer") {
				return omptest.Reply{Text: "history restored"}
			}
		}
		return omptest.Reply{Text: "no prior answer"}
	})
	target := probe(t, local(t))
	j := Job{ID: token(), TaskID: "chat", Dir: ".", Prompt: "Remember this answer.", Session: "chat-1",
		Mode: "run", Model: omptest.Model, ReadOnly: true, TimeoutSec: 60}
	first, _ := turn(t, ctx, target, j)
	if first.State != Succeeded || first.Result.Text != "saved answer" {
		t.Fatalf("new session: %s %q", first.State, first.Error)
	}
	j.ID, j.Prompt = token(), "What was your answer?"
	j.RequireHistory = true
	second, _ := turn(t, ctx, target, j)
	if second.State != Succeeded || second.Result.Text != "history restored" || provider.Count() != 2 {
		t.Fatalf("resume: %s %q calls=%d", second.State, second.Error, provider.Count())
	}
	file := second.Result.State.SessionFile
	if !filepath.IsAbs(file) || !inside(target.StateDir, file) {
		t.Fatalf("unexpected fixture session path %q", file)
	}
	data, err := os.ReadFile(file)
	must(t, err)
	header, _, ok := bytes.Cut(data, []byte("\n"))
	if !ok {
		t.Fatal("fixture missing OMP session header")
	}
	dir := filepath.Dir(file)
	must(t, os.Rename(dir, dir+".saved"))
	for _, scenario := range []string{"missing", "empty", "header only"} {
		switch scenario {
		case "empty":
			must(t, os.MkdirAll(dir, 0700))
		case "header only":
			// A valid UUID and a nonempty file do not establish that OMP
			// recovered any messages. Keep the original fixture untouched.
			must(t, os.WriteFile(file, append(header, '\n'), 0600))
		}
		j.ID = token()
		s, _ := turn(t, ctx, target, j)
		if s.State != Failed || !strings.Contains(s.Error, "history") || provider.Count() != 2 {
			t.Errorf("%s transcript: state=%s error=%q calls=%d", scenario, s.State, s.Error, provider.Count())
		}
		if scenario == "missing" {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("recreated missing session directory")
			}
		}
	}
}

// OMP can yield an interim answer before its task finishes. The refusal
// of the final model call must prevent a commit of the approved edit.
func TestRealWorkerLateCostRefusal(t *testing.T) {
	if os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_OMP_TEST=1 with OMP on PATH")
	}
	for _, mode := range []string{"refused", "complete"} {
		t.Run(mode, func(t *testing.T) {
			target := local(t)
			write := omptest.Reply{Tool: "write", Args: map[string]any{"path": "note.txt", "content": "approved edit\n"}}
			mock := omptest.ChildSummaries(t, target.Root, omptest.ChildScenario{Depth: 1, BeforeTask: &write})
			target = probe(t, target)
			initTestRepo(t, target.Root)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			git := func(dir string, args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(ctx, "git", args...)
				cmd.Dir = dir
				cmd.Env = omp.Environment(os.Environ())
				out, err := cmd.Output()
				must(t, err)
				return strings.TrimSpace(string(out))
			}
			git(target.Root, "add", "child.txt")
			git(target.Root, "commit", "--no-gpg-sign", "-qm", "input")
			job := Job{ID: token(), TaskID: "limited", Dir: ".", Session: "cost", Prompt: "Write a note and delegate a review.", Mode: "run",
				Worktree: true, Commit: true, Test: []string{"git", "diff", "--exit-code"}, Model: omptest.Model, ApprovalMode: "always-ask",
				MaxAgents: 3, TurnBudget: .000139, TimeoutSec: 90}
			if mode == "complete" {
				job.TurnBudget = .000159
			}
			s, approvals := turn(t, ctx, target, job)
			data, err := os.ReadFile(filepath.Join(s.Worktree.Path, "note.txt"))
			must(t, err)
			head := git(s.Worktree.Path, "rev-parse", "HEAD")
			changed := head != s.Worktree.Base
			t.Logf("late cap=%.6f calls=%d state=%s code=%s tokens=%d committed=%t tested=%t", job.TurnBudget, mock.Count(), s.State, s.Result.Code, s.Result.Usage.Total, changed, s.Test != nil)
			if approvals == 0 || string(data) != "approved edit\n" || !s.Result.Usage.CostKnown || s.Result.Usage.Total != 15*mock.Count() {
				t.Fatalf("missing approval, edit or usage, error=%q", s.Error)
			}
			if mode == "refused" {
				if mock.Count() != 7 || s.State != Failed || s.Result.Code != "cost_cap" || s.Result.Retryable || changed || s.SHA != "" || s.Test != nil {
					t.Fatal("a refused final call must leave the edit uncommitted")
				}
			} else if mock.Count() != 8 || s.State != Succeeded || !changed || s.SHA != head || s.Test == nil || !s.Test.Passed {
				t.Fatalf("successful turn did not commit and verify: %s", s.Error)
			}
		})
	}
}

// An optional operator command runs after the answer, while the worker
// still owns an uncommitted edit. Refusing that command on cost grounds
// must stop the same automatic commit as a refused foreground call.
func TestRealWorkerBudgetedCompact(t *testing.T) {
	if os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_OMP_TEST=1 with OMP on PATH")
	}
	for _, mode := range []string{"refused", "complete"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				switch q.Number {
				case 1:
					return omptest.Reply{Tool: "write", Args: map[string]any{"path": "note.txt", "content": "approved edit\n"}}
				case 2:
					return omptest.Reply{Text: "writer done"}
				default:
					return omptest.Reply{Text: "short summary"}
				}
			})
			omptest.WriteConfig(t, mock.AgentDir, map[string]any{
				"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}},
			})
			target := probe(t, local(t))
			initTestRepo(t, target.Root)
			job := Job{ID: token(), TaskID: "compact", Session: "writer", Dir: ".", Mode: "run",
				Prompt: "Write note.txt. " + strings.Repeat("region ", 3000), Worktree: true, Commit: true,
				Test: []string{"git", "diff", "--exit-code"}, Model: omptest.ReasoningModel, Thinking: "auto",
				ApprovalMode: "always-ask", MaxAgents: 2, TurnBudget: .000039, TimeoutSec: 90}
			want := compactReceipt{calls: 2, code: "cost_cap"}
			if mode == "complete" {
				job.TurnBudget, want = .000099, compactReceipt{calls: 4}
			}
			checkCompactEdit(t, ctx, target, job, mock, 1, want)
		})
	}
}

// A split compaction starts two summaries together. Its optional short
// title sees both responses and must include the earlier task label in
// the balance before OMP admits it. An omitted title is still a successful
// compact. A refusal before the summaries is a failed operator command.
func TestRealWorkerLabelCompactionBudget(t *testing.T) {
	if os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_OMP_TEST=1 with OMP on PATH")
	}
	for _, tc := range []struct {
		name      string
		cap       float64
		summaries int64
	}{
		{"refused", .000119, 0},
		{"below", .000159, 2},
		{"exact", .000160, 2},
		{"above", .000161, 3},
		{"late-refused", .000118, 0},
		{"late-below", .000158, 2},
		{"late-above", .000162, 3},
		{"late-retry", .000141, 2},
		{"unanswered", .000200, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			var side, children atomic.Int64
			var inherited, titleReady atomic.Bool
			var labelBody atomic.Value
			childStarted := make(chan struct{})
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				switch q.Number {
				case 1:
					return omptest.Reply{Tool: "write", Args: map[string]any{"path": "note.txt", "content": "approved edit\n"}}
				case 2:
					return omptest.Reply{Tool: "task", Args: map[string]any{
						"name": "leaf", "agent": "task", "task": "Check the measurements in the report.", "solutionSpace": "none",
					}}
				}
				if len(q.Tools) <= 1 {
					body, _ := json.Marshal(q.Messages)
					if labelBody.CompareAndSwap(nil, string(body)) {
						// Leave the title outstanding through the child's reply
						// as the parent waits to finish and compact.
						if tc.name == "unanswered" {
							return omptest.Reply{Delay: time.Minute}
						}
						if strings.HasPrefix(tc.name, "late-") {
							select {
							case <-childStarted:
							case <-time.After(15 * time.Second):
								t.Error("child never started")
							}
							time.Sleep(1600 * time.Millisecond)
						}
						if tc.name == "late-retry" {
							return omptest.Reply{Status: 503}
						}
						titleReady.Store(true)
						return omptest.Reply{Text: "<title>Local report</title>"}
					}
					if tc.name == "late-retry" && labelBody.Load() == string(body) && !titleReady.Swap(true) {
						return omptest.Reply{Text: "<title>Retry label</title>"}
					}
					if !titleReady.Load() {
						t.Error("summary started before the pending label settled")
					}
					switch side.Add(1) {
					case 1:
						return omptest.Reply{Text: "part_alpha", Delay: 300 * time.Millisecond}
					case 2:
						return omptest.Reply{Text: "part_beta", Delay: 450 * time.Millisecond}
					default:
						inherited.Store(bytes.Contains(body, []byte("part_alpha")) && bytes.Contains(body, []byte("part_beta")))
						return omptest.Reply{Text: "short reference"}
					}
				}
				if q.Model == "local-thinking" {
					if children.Add(1) == 1 {
						close(childStarted)
					}
					return omptest.Reply{Text: "child replied", Delay: 700 * time.Millisecond}
				}
				return omptest.Reply{Text: "writer done"}
			})
			config := map[string]any{
				"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}},
				"task":       map[string]any{"agentModelOverrides": map[string]any{"task": omptest.ReasoningModel}},
				"modelRoles": map[string]any{"tiny": omptest.Model},
			}
			if tc.name == "exact" {
				// Both summaries pass the gate together, even when the
				// provider queues their HTTP requests one at a time.
				config["providers"] = map[string]any{"maxInFlightRequests": map[string]int{"catdori-test": 1}}
			}
			omptest.WriteConfig(t, mock.AgentDir, config)
			target := probe(t, local(t))
			initTestRepo(t, target.Root)
			job := Job{ID: token(), TaskID: "compact", Session: "writer", Dir: ".", Mode: "run",
				Prompt: "Write a note and delegate a review. " + strings.Repeat("region ", 3000), Worktree: true, Commit: true,
				Test: []string{"git", "diff", "--exit-code"}, Model: omptest.Model, Thinking: "off",
				ApprovalMode: "always-ask", MaxAgents: 3, TurnBudget: tc.cap, TimeoutSec: 90}
			want := compactReceipt{calls: 6 + tc.summaries}
			if tc.summaries == 0 {
				want.code = "cost_cap"
			}
			switch tc.name {
			case "late-retry":
				want.calls++ // One unbilled 503.
				want.unbilled = 1
			case "unanswered":
				// No continuation or compact while the title is unconfirmed.
				want = compactReceipt{calls: 5, unbilled: 1, code: "cost_unconfirmed"}
			}
			s := checkCompactEdit(t, ctx, target, job, mock, 2, want)
			b, err := os.ReadFile(s.Result.State.SessionFile)
			must(t, err)
			labels := bytes.Count(b, []byte(`"purpose":"task-label"`))
			summaries := int64(bytes.Count(b, []byte(`"purpose":"compaction:soft"`)))
			t.Logf("split cap=%.6f labels=%d summaries=%d inherited=%t", tc.cap, labels, summaries, inherited.Load())
			if children.Load() != 1 || side.Load() != tc.summaries || inherited.Load() != (tc.summaries == 3) ||
				(tc.name != "unanswered" && labels != 1) || summaries != tc.summaries {
				t.Fatalf("unexpected compact requests, child=%d side=%d", children.Load(), side.Load())
			}
		})
	}
}

type compactReceipt struct {
	calls, unbilled int64
	code            string
}

func checkCompactEdit(t *testing.T, ctx context.Context, target Target, job Job, mock *omptest.Server, wantApprovals int, want compactReceipt) Snapshot {
	t.Helper()
	s, approvals := turn(t, ctx, target, job, omp.Control{Kind: "compact", ID: "compact-after-edit"})
	note, err := os.ReadFile(filepath.Join(s.Worktree.Path, "note.txt"))
	must(t, err)
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	cmd.Dir = s.Worktree.Path
	cmd.Env = omp.Environment(os.Environ())
	head, err := cmd.Output()
	must(t, err)
	current := strings.TrimSpace(string(head))
	changed := current != s.Worktree.Base
	u := s.Result.Usage
	t.Logf("compact cap=%.6f calls=%d state=%s code=%s tokens=%d committed=%t tested=%t", job.TurnBudget, mock.Count(), s.State, s.Result.Code, u.Total, changed, s.Test != nil)
	billed := want.calls - want.unbilled
	if approvals != wantApprovals || mock.Count() != want.calls || string(note) != "approved edit\n" || u.Total != 15*billed ||
		math.Abs(u.CostUSD-.00002*float64(billed)) > 1e-12 {
		t.Fatalf("unexpected approval, edit or usage=%+v error=%s", u, s.Error)
	}
	if want.code != "" {
		if s.State != Failed || s.Result.Code != want.code || s.Result.Retryable || changed || s.SHA != "" || s.Test != nil {
			t.Fatalf("refused compact mismatch: want %s, got %s, commit=%t, test=%t", want.code, s.Result.Code, changed, s.Test != nil)
		}
		if want.code == "cost_unconfirmed" && (u.CostKnown || !u.TokensMissing) {
			t.Fatal("unresolved title must leave the measured total incomplete")
		}
	} else if !u.CostKnown || s.State != Succeeded || !changed || s.SHA != current || s.Test == nil || !s.Test.Passed {
		t.Fatalf("expected a summary, commit and successful test, got %s", s.Error)
	}
	return s
}

// OMP can end an exhausted series of empty stops with a completed prompt
// result. A prior tool edit must stay on disk for inspection, uncommitted.
func TestRealWorkerExhaustedRetry(t *testing.T) {
	if os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_OMP_TEST=1 with OMP on PATH")
	}
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number == 1 {
			return omptest.Reply{Tool: "write", Args: map[string]any{"path": "note.txt", "content": "pending\n"}}
		}
		return omptest.Reply{Text: " "}
	})
	target := probe(t, local(t))
	initTestRepo(t, target.Root)
	job := Job{ID: token(), TaskID: "incomplete", Dir: ".", Prompt: "Write a note.", Session: "pending", Mode: "run",
		Worktree: true, Commit: true, Test: []string{"git", "diff", "--exit-code"}, Model: omptest.Model, ApprovalMode: "always-ask", TimeoutSec: 90}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	s, approvals := turn(t, ctx, target, job)
	data, err := os.ReadFile(filepath.Join(s.Worktree.Path, "note.txt"))
	must(t, err)
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	cmd.Dir = s.Worktree.Path
	cmd.Env = omp.Environment(os.Environ())
	head, err := cmd.Output()
	must(t, err)
	unchanged := strings.TrimSpace(string(head)) == s.Worktree.Base
	t.Logf("state=%s calls=%d tokens=%d price=%.5f unchanged=%t tested=%t", s.State, mock.Count(), s.Result.Usage.Total,
		s.Result.Usage.CostUSD, unchanged, s.Test != nil)
	if approvals != 1 || string(data) != "pending\n" || mock.Count() != 5 ||
		s.State != Failed || s.Result.Code != omp.RetryExhaustedCode || s.Result.Retryable || s.SHA != "" ||
		s.Test != nil || !unchanged || s.Result.Usage.Total != 75 || !s.Result.Usage.CostKnown ||
		math.Abs(s.Result.Usage.CostUSD-0.00010) > 1e-12 {
		t.Fatalf("unexpected result after retry limit code=%s error=%q", s.Result.Code, s.Error)
	}
}
