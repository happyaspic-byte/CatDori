package omp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
	"github.com/happyaspic-byte/CatDori/internal/routing"
)

func requireRealOMP(t *testing.T) {
	t.Helper()
	if os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_OMP_TEST=1 with OMP " + TestedVersion + " on PATH")
	}
}

func realOMP(t *testing.T) (context.Context, Request) {
	t.Helper()
	requireRealOMP(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx, Request{
		Dir: t.TempDir(), SessionDir: t.TempDir(), SessionID: "catdori-integration-" + t.Name(),
		Model: omptest.Model, Prompt: "hello", MaxAgents: 2,
	}
}

func TestRealOMPProbe(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply { return omptest.Reply{Text: "unexpected"} })
	superkit := os.Getenv("CATDORI_OMP_TEST_SUPERKIT")
	caps, err := ProbeWithSuperkit(ctx, r.Executable, r.Dir, superkit)
	if err != nil {
		t.Fatal(err)
	}
	if caps.Protocol != 2 || !caps.Extension || caps.Version == "" || !slices.Contains(caps.Tools, "read") ||
		mock.Count() != 0 || caps.Superkit != (superkit != "") {
		t.Fatalf("invalid probe: version=%s protocol=%d extension=%v tools=%v superkit=%v calls=%d",
			caps.Version, caps.Protocol, caps.Extension, caps.Tools, caps.Superkit, mock.Count())
	}
	if len(caps.Models) != 2 {
		t.Fatalf("expected exactly two fixture models, discovered %d", len(caps.Models))
	}
	for _, id := range []string{omptest.Model, omptest.ReasoningModel} {
		i := slices.IndexFunc(caps.Models, func(m Model) bool { return m.Provider+"/"+m.ID == id })
		if i < 0 {
			t.Fatalf("missing simulated provider in %d models", len(caps.Models))
		}
		t.Logf("Detected %s, reasoning=%v levels=%v", id, caps.Models[i].Reasoning, caps.Models[i].Thinking)
	}
	t.Logf("OMP %s negotiated v%d, %d tools, %d commands, %d models, Superkit=%v",
		caps.Version, caps.Protocol, len(caps.Tools), len(caps.Commands), len(caps.Models), caps.Superkit)
}

// Hold the journal callback until OMP saves a second reply, then cancel
// before the adapter gets to its message_end. The peer and RPC are unmodified.
func TestRealOMPLateUsage(t *testing.T) {
	ctx, r := realOMP(t)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const marker = "final-reply-in-native-session"
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number == 1 {
			return omptest.Reply{Tool: "read", Args: map[string]any{"path": "README.md"}}
		}
		return omptest.Reply{Text: marker}
	})
	if err := os.WriteFile(filepath.Join(r.Dir, "README.md"), []byte("loopback only"), 0600); err != nil {
		t.Fatal(err)
	}
	r.Prompt = "Read README and summarize it"
	var session string
	var streamed int64
	var saved bool
	result, err := Run(ctx, r, func(e Event) error {
		if saved {
			t.Fatal("callback invoked again after cancellation")
		}
		if e.Usage != nil {
			streamed += e.Usage.Total
		}
		switch e.Kind {
		case "ready":
			session = e.State.SessionFile
		case "tool_end":
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) && ctx.Err() == nil {
				data, err := os.ReadFile(session)
				if err == nil && strings.Contains(string(data), marker) {
					saved = true
					cancel()
					return ctx.Err()
				}
				time.Sleep(25 * time.Millisecond)
			}
			return errors.New("timed out waiting for the native reply")
		}
		return nil
	}, nil)
	if !errors.Is(err, context.Canceled) || !saved || mock.Count() != 2 || streamed != 15 {
		t.Fatalf("late cancellation err=%v saved=%t calls=%d streamed=%d", err, saved, mock.Count(), streamed)
	}
	u, tail := result.Usage, result.Unstreamed
	t.Logf("calls=%d streamed=%d total=%d cost=%.5f", mock.Count(), streamed, u.Total, u.CostUSD)
	if u.Input != 20 || u.Output != 10 || u.Total != 30 || !u.CostKnown || math.Abs(u.CostUSD-0.00004) > 1e-12 ||
		len(tail) != 1 || tail[0].Model != omptest.Model || tail[0].Usage.Total != 15 || strings.Contains(result.Text, marker) {
		t.Fatalf("unexpected accounting or late text %#v", result)
	}
}

func TestRealOMPResume(t *testing.T) {
	ctx, r := realOMP(t)
	var history atomic.Bool
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number > 1 {
			for _, m := range req.Messages {
				if m.Role == "assistant" && strings.Contains(string(m.Content), "first response") {
					history.Store(true)
				}
			}
			return omptest.Reply{Text: "second response"}
		}
		return omptest.Reply{Text: "first response"}
	})
	r.Model, r.Thinking = omptest.ReasoningModel, "medium"
	r.MaxCost = 0.1
	r.Prompt = "ultrathink orchestrate workflowz jevify summarize"
	var ready bool
	first, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "ready" && e.PID > 0 && e.State != nil && e.State.SessionFile != "" {
			file, err := os.Open(e.State.SessionFile)
			if err != nil {
				return err
			}
			defer file.Close()
			if sessionHeader(file).ID != sessionID(r.SessionID) || mock.Count() != 0 {
				t.Error("expected the saved session header before the first model request")
			}
			ready = true
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ready || first.Text != "first response" || first.State.Thinking != "medium" || first.State.ContextTokens <= 0 || !first.State.Settled {
		t.Fatalf("unexpected first result %#v", first)
	}
	if _, err := os.Stat(first.State.SessionFile); err != nil {
		t.Fatal(err)
	}
	for _, keyword := range []string{"ultrathink", "orchestrate", "workflowz", "jevify"} {
		if !slices.Contains(first.Workflows, keyword) {
			t.Fatalf("missing %q in %v", keyword, first.Workflows)
		}
	}
	r.Prompt = "now explain the literal word `workflowz`"
	r.Model, r.Thinking = omptest.Model, "low"
	r.RequireHistory = true
	second, err := Run(ctx, r, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !history.Load() || first.State.SessionFile != second.State.SessionFile ||
		second.Text != "second response" || second.State.Model != r.Model || len(second.Workflows) > 0 {
		t.Fatalf("unexpected resumed result %#v, history=%v", second, history.Load())
	}
	for _, u := range []Usage{first.Usage, second.Usage} {
		if u.Total != 15 || u.Input != 10 || u.Output != 5 || u.TokensMissing || !u.CostKnown || math.Abs(u.CostUSD-0.00002) > 1e-12 {
			t.Fatalf("usage %#v", u)
		}
	}
	if mock.Count() != 2 {
		t.Fatalf("unexpected provider calls: %d", mock.Count())
	}
}

// A session must be writable before a billable request. Read-only
// reviews also need history, even though they disable all extensions.
func TestRealOMPUnwritableHistory(t *testing.T) {
	requireRealOMP(t)
	if goruntime.GOOS == "windows" {
		t.Skip("requires POSIX directory mode bits")
	}
	for _, mode := range []string{"new", "read-only", "resume"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.ReadOnly = mode == "read-only"
			mock := omptest.Start(t, func(omptest.Request) omptest.Reply {
				return omptest.Reply{Text: "one saved response"}
			})
			path, deny, restore := r.SessionDir, os.FileMode(0500), os.FileMode(0700)
			if mode == "resume" {
				first, err := Run(ctx, r, nil, nil)
				if err != nil || first.State.SessionFile == "" || mock.Count() != 1 {
					t.Fatalf("preparing saved session: %v", err)
				}
				path, deny, restore = first.State.SessionFile, 0400, 0600
				r.RequireHistory = true
			}
			if err := os.Chmod(path, deny); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(path, restore); err != nil {
					t.Error(err)
				}
			})
			var probe *os.File
			var err error
			if r.RequireHistory {
				probe, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			} else {
				probe, err = os.CreateTemp(path, "probe-")
			}
			if err == nil {
				probe.Close()
				t.Skip("worker bypasses POSIX write restrictions")
			} else if !os.IsPermission(err) {
				t.Fatal(err)
			}
			before := mock.Count()
			ready := false
			res, err := Run(ctx, r, func(e Event) error {
				if e.Kind == "ready" {
					ready = true
				}
				return nil
			}, nil)
			calls := mock.Count() - before
			t.Logf("write refused: mode=%s ready=%t calls=%d unstreamed=%d tokens=%d code=%s",
				mode, ready, calls, len(res.Unstreamed), res.Usage.Total, res.Code)
			if err == nil || res.Code != SessionPersistenceCode || res.Retryable || ready ||
				calls != 0 || res.Usage.Total != 0 || len(res.Unstreamed) != 0 {
				t.Fatalf("expected a persistence failure before prompting, result=%+v err=%v", res, err)
			}
		})
	}
}

// OMP's native clear_context preserves the UUID and journal on disk,
// so --resume can succeed without any context for the next model turn.
func TestRealOMPRejectsClearedHistory(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply { return omptest.Reply{Text: "old answer"} })
	first, err := Run(ctx, r, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.RequireHistory = true
	p, err := launch(ctx, r, false)
	if err != nil {
		t.Fatal(err)
	}
	dropped, err := p.ClearContext(ctx)
	closeErr := p.close(false)
	if err != nil || closeErr != nil || dropped.DroppedCount == 0 {
		t.Fatalf("clear_context dropped=%v err=%v close=%v", dropped.DroppedCount, err, closeErr)
	}
	if st, err := os.Stat(first.State.SessionFile); err != nil || st.Size() == 0 {
		t.Fatal("expected a persisted test session")
	}
	r.Prompt = "Continue from your earlier answer."
	out, err := Run(ctx, r, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "history") || mock.Count() != 1 || out.Text != "" {
		t.Fatalf("empty conversation reached model err=%v calls=%d", err, mock.Count())
	}
}

func TestRealOMPReadOnly(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		for _, tool := range req.Tools {
			if !slices.Contains([]string{"read", "grep", "glob"}, tool.Function.Name) {
				t.Errorf("unexpected tool %s", tool.Function.Name)
			}
		}
		return omptest.Reply{Text: "checked"}
	})
	extensions := filepath.Join(mock.AgentDir, "extensions")
	if err := os.MkdirAll(extensions, 0700); err != nil {
		t.Fatal(err)
	}
	// If a profile extension factory ever runs in review mode, it will
	// leave this marker even if the provider's tool list is restricted.
	marker := filepath.Join(mock.AgentDir, "factory-ran")
	path, err := json.Marshal(marker)
	if err != nil {
		t.Fatal(err)
	}
	factory := []byte("export default async () => { await Bun.write(" + string(path) + ", 'loaded') }")
	if err := os.WriteFile(filepath.Join(extensions, "check.ts"), factory, 0600); err != nil {
		t.Fatal(err)
	}
	r.ReadOnly = true
	r.Prompt = "ultrathink read README"
	r.Workflow = "ultrathink"
	res, err := Run(ctx, r, nil, nil)
	if err != nil || res.Text != "checked" {
		t.Fatalf("read-only reviewer: %v %#v", err, res)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("reviewer loaded a profile extension")
	}
}

func TestRealOMPDialogs(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		switch req.Number {
		case 1, 2:
			return omptest.Reply{Tool: "write", Args: map[string]any{"path": "note.txt", "content": "test-only"}}
		case 3:
			return omptest.Reply{Tool: "ask", Args: map[string]any{"html": `<form><label>Color <input name="color" required></label></form>`}}
		case 4:
			if !strings.Contains(string(req.Messages[len(req.Messages)-1].Content), "blue") {
				t.Error("missing ask reply")
			}
			return omptest.Reply{Text: "done"}
		}
		return omptest.Reply{Text: "unexpected"}
	})
	r.ApprovalMode = "always-ask"
	r.Prompt = "write a note and ask a question"
	inbox := make(chan Control, 4)
	approvals, questions := 0, 0
	result, err := Run(ctx, r, func(e Event) error {
		switch e.Kind {
		case "approval":
			approvals++
			if !strings.Contains(e.Text, "note.txt") {
				t.Errorf("missing path in approval: %s", e.Text)
			}
			if _, err := os.Stat(filepath.Join(r.Dir, "note.txt")); !os.IsNotExist(err) {
				t.Error("unexpected write before approval")
			}
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: approvals == 2}
		case "question":
			questions++
			if !strings.Contains(e.Text, "Color") {
				t.Errorf("question: %q", e.Text)
			}
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: true, Text: "blue"}
		case "error":
			t.Errorf("unexpected error: %s", e.Text)
		}
		return nil
	}, inbox)
	if err != nil {
		t.Fatal(err)
	}
	if approvals != 2 || questions != 1 || result.Text != "done" || mock.Count() != 4 || result.Usage.Total != 60 {
		t.Fatalf("dialogs approvals=%d questions=%d calls=%d result=%#v", approvals, questions, mock.Count(), result)
	}
	data, err := os.ReadFile(filepath.Join(r.Dir, "note.txt"))
	if err != nil || strings.TrimSpace(string(data)) != "test-only" {
		t.Fatalf("read note: %q %v", data, err)
	}
}

func TestRealOMPSuperkit(t *testing.T) {
	path := os.Getenv("CATDORI_OMP_TEST_SUPERKIT")
	if path == "" {
		t.Skip("set CATDORI_OMP_TEST_SUPERKIT to Superkit release directory")
	}
	for _, name := range routing.Workflows() {
		if !routing.NeedsSuperkit(name) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			ctx, r := realOMP(t)
			var hasPolicy atomic.Bool
			omptest.Start(t, func(req omptest.Request) omptest.Reply {
				expected := "<omp-" + name + "-pointer>"
				if name == "super" || name == "superstack" {
					expected = "<omp-" + name + "-policy>"
				}
				for _, m := range req.Messages {
					if strings.Contains(string(m.Content), expected) {
						hasPolicy.Store(true)
					}
				}
				return omptest.Reply{Text: "ok"}
			})
			r.SuperkitPath = path
			r.Workflow = name
			r.Prompt = routing.ApplyWorkflow(name, "summarize")
			result, err := Run(ctx, r, nil, nil)
			if err != nil || !hasPolicy.Load() || !slices.Contains(result.Workflows, name) {
				t.Fatalf("wire policy=%v observed=%v err=%v", hasPolicy.Load(), result.Workflows, err)
			}
			t.Logf("active %v", result.Workflows)
		})
	}
}

func TestRealOMPCancellation(t *testing.T) {
	ctx, r := realOMP(t)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		cancel()
		return omptest.Reply{Text: "too late", Delay: 10 * time.Second}
	})
	_, err := Run(ctx, r, nil, nil)
	if !errors.Is(err, context.Canceled) || mock.Count() != 1 {
		t.Fatalf("cancel: %v (%d calls)", err, mock.Count())
	}
}

func TestRealOMPSubagent(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		switch req.Number {
		case 1:
			return omptest.Reply{Tool: "task", Args: map[string]any{
				"name": "child", "agent": "task", "task": "report child", "solutionSpace": "none",
			}}
		default:
			// OMP's async task tool can yield an interim parent answer
			// before the child completes. Do not pin the call ordering.
			if strings.Contains(string(req.Messages[len(req.Messages)-1].Content), "report child") && req.Messages[len(req.Messages)-1].Role == "user" {
				return omptest.Reply{Text: "child response"}
			}
			return omptest.Reply{Text: "parent response"}
		}
	})
	r.ApprovalMode = "always-ask"
	r.Prompt = "delegate one task to a worker"
	inbox := make(chan Control, 4)
	var states []string
	var childUsage int64
	res, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "approval" {
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: true}
		}
		if e.Kind == "usage" && e.Agent != "" {
			childUsage += e.Usage.Total
		}
		if e.Kind == "agent" {
			states = append(states, e.Text)
		}
		return nil
	}, inbox)
	if err != nil || !slices.Equal(states, []string{"started", "completed"}) || mock.Count() < 3 ||
		childUsage != 15 || res.Usage.Total != 15*mock.Count() || res.Text != "parent response" {
		t.Fatalf("subagent status=%v child tokens=%d calls=%d res=%#v err=%v", states, childUsage, mock.Count(), res, err)
	}
}

func TestRealOMPChildSummaries(t *testing.T) {
	requireRealOMP(t)
	for _, mode := range []string{"nested", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			r.Prompt, r.MaxAgents, r.ApprovalMode = "Delegate one research task.", 3, "always-ask"
			depth := 2
			var pending func() omptest.Reply
			if mode == "cancel" {
				depth = 1
				pending = func() omptest.Reply {
					// Interrupt only after OMP has committed both summaries.
					tick := time.NewTicker(25 * time.Millisecond)
					defer tick.Stop()
					for {
						select {
						case <-ctx.Done():
							return omptest.Reply{Status: 400}
						case <-tick.C:
							files, _ := filepath.Glob(filepath.Join(r.SessionDir, "*", "leaf.jsonl"))
							if len(files) == 1 {
								data, _ := os.ReadFile(files[0])
								if bytes.Count(data, []byte(`"purpose":"compaction:soft"`)) == 2 {
									cancel()
									return omptest.Reply{Text: "never sent", Delay: time.Minute}
								}
							}
						}
					}
				}
			}
			mock := omptest.ChildSummaries(t, r.Dir, omptest.ChildScenario{Depth: depth, LeafReply: pending})
			inbox := make(chan Control, 8)
			var streamed int64
			var late, starts int
			res, err := Run(ctx, r, func(e Event) error {
				if ctx.Err() != nil {
					late++
				}
				switch e.Kind {
				case "approval":
					inbox <- Control{Kind: "answer", ID: e.ID, Approved: true}
				case "agent":
					if e.Text == "started" {
						starts++
					}
				case "usage":
					streamed += e.Usage.Total
				}
				return nil
			}, inbox)
			complete := mock.Count()
			interrupted := mode == "cancel"
			if interrupted {
				complete--
			}
			u := res.Usage
			// On cancellation even a completed child reply can still be
			// queued for terminal delivery alongside the two summaries.
			var terminal int64
			for _, charge := range res.Unstreamed {
				if charge.Model == omptest.Model {
					terminal += charge.Usage.Total
				}
			}
			t.Logf("depth=%d calls=%d streamed=%d confirmed=%d cost=%.5f known=%t late=%d", depth, mock.Count(), streamed, u.Total, u.CostUSD, u.CostKnown, late)
			if starts != depth || late != 0 || interrupted && !errors.Is(err, context.Canceled) || !interrupted && err != nil ||
				u.Total != complete*15 || terminal < 30 || u.Total != streamed+terminal || u.CostKnown == interrupted || u.TokensMissing != interrupted ||
				math.Abs(u.CostUSD-float64(complete)*.00002) > 1e-12 {
				t.Fatalf("unexpected charge, starts=%d usage=%+v err=%v", starts, u, err)
			}
		})
	}
}

func TestRealOMPLiveModel(t *testing.T) {
	requireRealOMP(t)
	t.Run("explicit", func(t *testing.T) { liveModel(t, "high", 0) })
	t.Run("auto-with-budget", func(t *testing.T) { liveModel(t, "auto", .000039) })
}

func liveModel(t *testing.T, requested string, budget float64) {
	ctx, r := realOMP(t)
	r.TurnBudget = budget
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number == 1 {
			return omptest.Reply{Tool: "ask", Args: map[string]any{"html": `<form><label>Color <input name="color"></label></form>`}}
		}
		if req.Model != "local-thinking" {
			t.Errorf("wrong model after live change %q", req.Model)
		}
		return omptest.Reply{Text: "done"}
	})
	inbox := make(chan Control, 4)
	res, err := Run(ctx, r, func(e Event) error {
		switch e.Kind {
		case "question":
			inbox <- Control{Kind: "model", Model: omptest.ReasoningModel, Thinking: requested}
			inbox <- Control{Kind: "state"}
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: true, Text: "red"}
		case "error":
			t.Error(e.Text)
		}
		return nil
	}, inbox)
	if err != nil || mock.Count() != 2 || res.State.Model != omptest.ReasoningModel ||
		res.State.Thinking != "high" || res.State.ConfiguredThinking == "auto" || res.Text != "done" {
		t.Fatalf("live model switch err=%v calls=%d result=%#v", err, mock.Count(), res)
	}
}

const testPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a5X8AAAAASUVORK5CYII="

func TestRealOMPImage(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if !strings.Contains(string(req.Messages[len(req.Messages)-1].Content), "image_url") {
			t.Error("no image in provider request")
		}
		return omptest.Reply{Text: "image received"}
	})
	r.Images = []Image{{MimeType: "image/png", Data: testPNG}}
	res, err := Run(ctx, r, nil, nil)
	if err != nil || mock.Count() != 1 || res.Text != "image received" {
		t.Fatalf("attachment err=%v calls=%d result=%#v", err, mock.Count(), res)
	}
}

func TestRealOMPProviderError(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		return omptest.Reply{Status: 400}
	})
	res, err := Run(ctx, r, nil, nil)
	if err == nil || mock.Count() != 1 || res.Code == "" || res.Retryable {
		t.Fatalf("provider error err=%v calls=%d result=%#v", err, mock.Count(), res)
	}
}

func TestRealOMPCompaction(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number <= 2 {
			return omptest.Reply{Text: "work completed"}
		}
		return omptest.Reply{Text: "condensed context"}
	})
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{
		"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}},
	})
	r.Prompt = strings.Repeat("region ", 3000)
	if _, err := Run(ctx, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	r.Prompt = "finalize"
	inbox := make(chan Control, 2)
	var committed bool
	res, err := Run(ctx, r, func(e Event) error {
		switch e.Kind {
		case "ready":
			inbox <- Control{Kind: "compact"}
			inbox <- Control{Kind: "compact"}
		case "notice":
			if e.Text == "OMP compact committed" {
				committed = true
			}
		case "error":
			t.Error(e.Text)
		}
		return nil
	}, inbox)
	if err != nil || !committed || res.Text != "work completed" || !res.State.Settled || res.State.ContextTokens <= 0 || res.Usage.Total != (mock.Count()-1)*15 {
		t.Fatalf("compaction err=%v committed=%v calls=%d result=%#v", err, committed, mock.Count(), res)
	}
	t.Logf("post-compact calls=%d usage=%+v context=%d", mock.Count(), res.Usage, res.State.ContextTokens)
}

func TestRealOMPDiscovery(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		return omptest.Reply{Text: "gateway ok"}
	})
	mock.Discover(t)
	caps, err := Probe(ctx, r.Executable, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(caps.Models, func(m Model) bool { return m.Provider+"/"+m.ID == omptest.Model }) {
		t.Fatalf("missing discovered custom model in %d entries", len(caps.Models))
	}
	res, err := Run(ctx, r, nil, nil)
	if err != nil || res.Text != "gateway ok" || res.Usage.CostKnown || res.Usage.Total != 15 {
		t.Fatalf("discovery err=%v result=%#v", err, res)
	}
}

func TestRealOMPRole(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		return omptest.Reply{Text: "role ok"}
	})
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{
		"modelRoles": map[string]string{"smol": omptest.ReasoningModel + ":medium"},
	})
	r.Model = "@smol"
	res, err := Run(ctx, r, nil, nil)
	if err != nil || res.State.Model != omptest.ReasoningModel || res.State.Thinking != "medium" || res.Text != "role ok" {
		t.Fatalf("configured role err=%v result=%#v", err, res)
	}
}

func TestRealOMPNoProfile(t *testing.T) {
	ctx, r := realOMP(t)
	omptest.ReapHelpers(t)
	if os.PathSeparator != '/' {
		t.Skip("test uses a POSIX shell to isolate the environment")
	}
	for _, name := range []string{"HOME", "PI_CONFIG_DIR", "PI_CODING_AGENT_DIR"} {
		t.Setenv(name, t.TempDir())
	}
	omptest.WriteConfig(t, os.Getenv("PI_CODING_AGENT_DIR"), nil)
	// An empty environment alone still permits host-based model discovery.
	// Point discovery at a disposable loopback server so a regression is
	// visible even on machines without EC2 or a running local model server.
	var requests atomic.Int64
	ambient := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"ambient","object":"model"}]}`))
	}))
	defer ambient.Close()
	t.Setenv("OMP_TEST_ENDPOINT", ambient.URL)
	executable := filepath.Join(t.TempDir(), "empty-profile-omp")
	const wrapper = `#!/bin/sh
exec env -i PATH="$PATH" HOME="$HOME" PI_CONFIG_DIR="$PI_CONFIG_DIR" \
  AWS_EC2_METADATA_DISABLED=true AWS_EC2_METADATA_SERVICE_ENDPOINT="$OMP_TEST_ENDPOINT" \
  OLLAMA_HOST="$OMP_TEST_ENDPOINT" LLAMA_CPP_BASE_URL="$OMP_TEST_ENDPOINT/v1" \
  LM_STUDIO_BASE_URL="$OMP_TEST_ENDPOINT/v1" \
  PI_CODING_AGENT_DIR="$PI_CODING_AGENT_DIR" OMP_DAEMON_IDLE_GRACE_MS=100 omp "$@"
`
	if err := os.WriteFile(executable, []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	caps, err := Probe(ctx, executable, r.Dir)
	if !errors.Is(err, ErrNoModel) || caps.Version == "" || requests.Load() != 0 {
		t.Fatalf("empty profile version=%q ambient requests=%d err=%v", caps.Version, requests.Load(), err)
	}
}

func TestRealOMPSuperkitDiscovery(t *testing.T) {
	ctx, r := realOMP(t)
	path := os.Getenv("CATDORI_OMP_TEST_SUPERKIT")
	if path == "" {
		t.Skip("provide a Superkit release directory")
	}
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		expected := "<omp-super-policy>"
		if req.Number == 1 {
			expected = "Packaged Superstack directory: "
		}
		found := false
		for _, m := range req.Messages {
			found = found || strings.Contains(string(m.Content), expected)
		}
		if !found {
			t.Error("profile extension did not send its packaged policy")
		}
		return omptest.Reply{Text: "ok"}
	})
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{"extensions": []string{path}})
	caps, err := Probe(ctx, r.Executable, r.Dir)
	if err != nil || !caps.Superkit || mock.Count() != 0 {
		t.Fatalf("auto-discovered Superkit=%v calls=%d err=%v", caps.Superkit, mock.Count(), err)
	}
	for _, name := range []string{"superstack", "super"} {
		r.Workflow = name
		r.SessionID = "registered-" + name
		r.Prompt = routing.ApplyWorkflow(name, "summarize")
		res, err := Run(ctx, r, nil, nil)
		if err != nil || !slices.Contains(res.Workflows, r.Workflow) {
			t.Fatalf("auto-loaded policy=%v calls=%d err=%v", res.Workflows, mock.Count(), err)
		}
	}
}

func TestRealOMPCostLimit(t *testing.T) {
	ctx, r := realOMP(t)
	// The provider's computed charge can round one ULP below this price.
	r.MaxCost = 0.00002
	if err := os.WriteFile(filepath.Join(r.Dir, "input.txt"), []byte("input"), 0600); err != nil {
		t.Fatal(err)
	}
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number == 1 {
			return omptest.Reply{Tool: "read", Args: map[string]any{"path": "input.txt"}}
		}
		return omptest.Reply{Text: "unexpected"}
	})
	inbox := make(chan Control, 2)
	res, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "approval" {
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: true}
		}
		return nil
	}, inbox)
	if err == nil || res.Code != "cost_cap" || res.Retryable || mock.Count() != 1 || res.Usage.Total != 15 {
		t.Fatalf("cost guard err=%v calls=%d result=%#v", err, mock.Count(), res)
	}
}

func TestRealOMPResumedCostLimit(t *testing.T) {
	requireRealOMP(t)
	for _, mode := range []string{"read-only", "edit"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			r.ReadOnly = mode == "read-only"
			if err := os.WriteFile(filepath.Join(r.Dir, "small.txt"), []byte("input"), 0600); err != nil {
				t.Fatal(err)
			}
			var read atomic.Bool
			mock := omptest.Start(t, func(omptest.Request) omptest.Reply {
				if read.Swap(false) {
					return omptest.Reply{Tool: "read", Args: map[string]any{"path": "small.txt"}}
				}
				return omptest.Reply{Text: "reply"}
			})
			first, err := Run(ctx, r, nil, nil)
			if err != nil || mock.Count() != 1 || first.Usage.Total != 15 {
				t.Fatalf("initial turn usage=%+v err=%v", first.Usage, err)
			}
			r.RequireHistory = true
			r.Prompt = "Read the input and summarize it."
			for _, budget := range []float64{.000020, .000021} {
				r.TurnBudget = budget
				read.Store(true)
				before := mock.Count()
				inbox := make(chan Control, 2)
				res, err := Run(ctx, r, func(e Event) error {
					if e.Kind == "approval" {
						inbox <- Control{Kind: "answer", ID: e.ID, Approved: true}
					}
					return nil
				}, inbox)
				calls := mock.Count() - before
				t.Logf("resumed %s allowance=%.6f calls=%d tokens=%d code=%s", mode, budget, calls, res.Usage.Total, res.Code)
				if res.State.SessionID != first.State.SessionID || res.Usage.Total != 15*calls || !res.Usage.CostKnown {
					t.Fatalf("incorrect resumed usage=%+v err=%v", res.Usage, err)
				}
				if budget == .000020 {
					if calls != 1 || err == nil || res.Code != "cost_cap" || res.Retryable {
						t.Fatalf("expected the first read to exhaust the budget, got %d calls err=%v", calls, err)
					}
				} else if calls != 2 || err != nil || res.Text != "reply" {
					t.Fatalf("a positive remainder must admit the next call, got %d calls err=%v", calls, err)
				}
			}
		})
	}
}

func TestRealOMPSteer(t *testing.T) {
	ctx, r := realOMP(t)
	const marker = "please include a summary"
	var steered atomic.Bool
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number == 1 {
			return omptest.Reply{Tool: "ask", Args: map[string]any{"html": `<form><input name="answer"></form>`}}
		}
		for _, m := range req.Messages {
			if strings.Contains(string(m.Content), marker) {
				steered.Store(true)
			}
		}
		return omptest.Reply{Text: "summary"}
	})
	inbox := make(chan Control, 4)
	res, err := Run(ctx, r, func(e Event) error {
		switch e.Kind {
		case "question":
			inbox <- Control{Kind: "steer", Text: marker}
			inbox <- Control{Kind: "answer", ID: e.ID, Text: "ok", Approved: true}
		case "error":
			t.Error(e.Text)
		}
		return nil
	}, inbox)
	if err != nil || !steered.Load() || res.Text != "summary" || res.Usage.Total != mock.Count()*15 {
		t.Fatalf("steer err=%v calls=%d delivered=%v result=%#v", err, mock.Count(), steered.Load(), res)
	}
}

func TestRealOMPCallbackError(t *testing.T) {
	ctx, r := realOMP(t)
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply { return omptest.Reply{Text: "unexpected"} })
	stopped := errors.New("event sink closed")
	_, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "ready" {
			return stopped
		}
		return nil
	}, nil)
	if !errors.Is(err, stopped) || mock.Count() != 0 {
		t.Fatalf("callback error failed to prevent turn: %v (%d calls)", err, mock.Count())
	}
}

func TestRealOMPSkillsAndMCP(t *testing.T) {
	ctx, r := realOMP(t)
	t.Setenv("OMP_MCP_STARTUP_TIMEOUT_MS", "0")
	t.Setenv("OMP_DAEMON_IDLE_GRACE_MS", "3000")
	r.Prompt = "Call mcp__fixture_ping using the configured fixture."
	var skill, called atomic.Bool
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		for _, message := range req.Messages {
			content := string(message.Content)
			if strings.Contains(content, "catdori-fixture") {
				skill.Store(true)
			}
			if strings.Contains(content, "local-mcp-proof") {
				called.Store(true)
			}
		}
		if req.Number == 1 {
			return omptest.Reply{Tool: "mcp__fixture_ping", Args: map[string]any{}}
		}
		return omptest.Reply{Text: "done"}
	})
	skillDir := filepath.Join(mock.AgentDir, "skills", "catdori-fixture")
	if err := os.MkdirAll(skillDir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(skillDir, "SKILL.md"), "---\nname: catdori-fixture\ndescription: Test-only guidance\n---\nReturn a concise response.\n")
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{
		"mcp": map[string]any{"shared": false, "startupTimeoutMs": 20000},
	})
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mcpConfig, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"fixture": map[string]any{
		"type": "stdio", "command": helper, "args": []string{"mcp-test-server"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(mock.AgentDir, "mcp.json"), string(mcpConfig))
	r.ApprovalMode = "always-ask"
	inbox := make(chan Control, 2)
	res, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "approval" {
			inbox <- Control{Kind: "answer", ID: e.ID, Approved: true}
		}
		if e.Kind == "error" || (e.Kind == "tool_end" && e.Text != "completed") {
			t.Errorf("MCP tool %q failed", e.Tool)
		}
		return nil
	}, inbox)
	if err != nil || !called.Load() || !skill.Load() || res.Text != "done" {
		t.Fatalf("profile skill=%v MCP=%v calls=%d err=%v", skill.Load(), called.Load(), mock.Count(), err)
	}
}
func TestRealOMPIncompleteSuperkit(t *testing.T) {
	ctx, r := realOMP(t)
	path := os.Getenv("CATDORI_OMP_TEST_SUPERKIT")
	if path == "" || os.PathSeparator != '/' {
		t.Skip("requires the Superkit package and POSIX extension symlinks")
	}
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply { return omptest.Reply{Text: "unexpected"} })
	extensions := filepath.Join(mock.AgentDir, "extensions")
	if err := os.MkdirAll(extensions, 0700); err != nil {
		t.Fatal(err)
	}
	// A module loaded by native extension discovery registers the commands
	// but can omit the package's companion skill tree.
	if err := os.Symlink(path, filepath.Join(extensions, "omp-superkit")); err != nil {
		t.Fatal(err)
	}
	r.Workflow = "superstack"
	r.Prompt = routing.ApplyWorkflow(r.Workflow, "summarize")
	_, err := Run(ctx, r, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Superstack skill missing") || mock.Count() != 0 {
		t.Fatalf("expected a missing skill error before any request, got err=%v calls=%d", err, mock.Count())
	}
}

// Empty replies are still billed. OMP moves their previous measurements
// into discarded-turn records while recovering the conversation.
func TestRealOMPEmptyRetries(t *testing.T) {
	requireRealOMP(t)
	for _, mode := range []string{"recovered", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
				if mode == "recovered" && req.Number > 2 {
					return omptest.Reply{Text: "recovered"}
				}
				return omptest.Reply{}
			})
			var streamed int64
			res, err := Run(ctx, r, func(e Event) error {
				if e.Usage != nil {
					streamed += e.Usage.Total
				}
				return nil
			}, nil)
			t.Logf("mode=%s calls=%d streamed=%d total=%d cost=%.5f code=%s", mode, mock.Count(), streamed, res.Usage.Total, res.Usage.CostUSD, res.Code)
			calls := int64(3)
			if mode == "exhausted" {
				calls = 4
				if err == nil || res.Code != RetryExhaustedCode || res.Retryable {
					t.Errorf("retry failure lost err=%v code=%q retryable=%t", err, res.Code, res.Retryable)
				}
			} else if err != nil || res.Text != "recovered" {
				t.Errorf("recovery failed err=%v text=%q", err, res.Text)
			}
			if mock.Count() != calls || streamed != 15*calls || res.Usage.Total != streamed ||
				!res.Usage.CostKnown || math.Abs(res.Usage.CostUSD-float64(calls)*0.00002) > 1e-12 {
				t.Fatal("expected one charge per provider request including empty replies")
			}
			if mode == "recovered" {
				r.Prompt, r.RequireHistory = "Continue the discussion", true
				next, err := Run(ctx, r, nil, nil)
				if err != nil || mock.Count() != calls+1 || next.Usage.Total != 15 || !next.Usage.CostKnown ||
					math.Abs(next.Usage.CostUSD-0.00002) > 1e-12 {
					t.Fatalf("unexpected charge on resume %#v err=%v", next.Usage, err)
				}
			}
		})
	}
}

// Read-only OMP cannot load the observer. Active-window totals alone lose
// part of the cost when compaction drops the previous conversation.
func TestRealOMPReadOnlyCompaction(t *testing.T) {
	requireRealOMP(t)
	for _, tc := range []struct {
		name  string
		empty int64
	}{{"ordinary", 0}, {"recovered", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			empty := tc.empty
			ctx, r := realOMP(t)
			r.ReadOnly = true
			mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
				switch {
				case req.Number == 1:
					return omptest.Reply{Text: "initial"}
				case req.Number <= empty+1:
					return omptest.Reply{}
				case req.Number == empty+2:
					return omptest.Reply{Text: "finished"}
				default:
					return omptest.Reply{Text: "short summary"}
				}
			})
			omptest.WriteConfig(t, mock.AgentDir, map[string]any{
				"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}},
			})
			r.Prompt = strings.Repeat("region ", 3000)
			first, err := Run(ctx, r, nil, nil)
			if err != nil || mock.Count() != 1 || first.Usage.Total != 15 {
				t.Fatalf("initial turn usage=%+v err=%v", first.Usage, err)
			}
			r.Prompt, r.RequireHistory = "finish", true
			inbox := make(chan Control, 1)
			var committed bool
			var streamed int64
			res, err := Run(ctx, r, func(e Event) error {
				if e.Kind == "ready" {
					inbox <- Control{Kind: "compact"}
				}
				if e.Kind == "notice" && e.Text == "OMP compact committed" {
					committed = true
				}
				if e.Usage != nil {
					if e.Model != omptest.Model {
						t.Errorf("wrong attribution %q", e.Model)
					}
					streamed += e.Usage.Total
				}
				return nil
			}, inbox)
			calls := mock.Count() - 1
			t.Logf("read-only compact empty=%d calls=%d streamed=%d tokens=%d cost=%.5f known=%t", empty, calls, streamed, res.Usage.Total, res.Usage.CostUSD, res.Usage.CostKnown)
			if err != nil || !committed || res.Text != "finished" || !res.State.Settled || calls < empty+2 || streamed != 15*calls || res.Usage.Total != streamed || !res.Usage.CostKnown || math.Abs(res.Usage.CostUSD-float64(calls)*0.00002) > 1e-12 {
				t.Fatalf("compaction committed=%t usage=%+v err=%v", committed, res.Usage, err)
			}
			r.Prompt = "continue after compaction"
			next, err := Run(ctx, r, nil, nil)
			if err != nil || mock.Count() != calls+2 || next.Usage.Total != 15 || !next.Usage.CostKnown || math.Abs(next.Usage.CostUSD-0.00002) > 1e-12 {
				t.Fatalf("resumed turn usage=%+v err=%v", next.Usage, err)
			}
		})
	}
}

// OMP can prepare summaries on another branch without applying them.
// Wait for the two actual journal entries before answering or canceling.
func TestRealOMPBackgroundSummary(t *testing.T) {
	requireRealOMP(t)
	for _, mode := range []string{"finish", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, r := realOMP(t)
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			r.ReadOnly = true
			var active atomic.Pointer[string]
			mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
				path := active.Load()
				if path == nil {
					return omptest.Reply{Text: "plain answer"}
				}
				if len(q.Tools) == 0 {
					return omptest.Reply{Text: "background summary"}
				}
				tick := time.NewTicker(25 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return omptest.Reply{Status: 503}
					case <-tick.C:
						data, err := os.ReadFile(*path)
						if err != nil || bytes.Count(data, []byte(`"purpose":"compaction:soft"`)) < 2 {
							continue
						}
						if mode == "cancel" {
							cancel()
							return omptest.Reply{Text: "late", Delay: time.Minute}
						}
						return omptest.Reply{Text: "finished"}
					}
				}
			})
			configure := func(enabled bool) {
				omptest.WriteConfig(t, mock.AgentDir, map[string]any{"compaction": map[string]any{
					"enabled": enabled, "idleEnabled": false, "autoContinue": false, "thresholdTokens": 25000,
					"keepRecentTokens": 50, "methodOrder": []string{"soft"},
				}})
			}
			configure(false)
			r.Prompt = strings.Repeat("region ", 13800)
			first, err := Run(ctx, r, nil, nil)
			if err != nil || mock.Count() != 1 || first.Usage.Total != 15 {
				t.Fatalf("initial turn usage=%+v err=%v", first.Usage, err)
			}
			configure(true)
			active.Store(&first.State.SessionFile)
			r.Prompt, r.RequireHistory = "finish the answer", true
			notices := 0
			res, err := Run(ctx, r, func(e Event) error {
				if e.Kind == "notice" && strings.Contains(e.Text, "context compaction") {
					notices++
				}
				return nil
			}, nil)
			active.Store(nil)
			interrupted := mode == "cancel"
			want := int64(45)
			if interrupted {
				want = 30
			}
			u := res.Usage
			t.Logf("background %s calls=%d notices=%d tokens=%d cost=%.5f known=%t", mode, mock.Count()-1, notices, u.Total, u.CostUSD, u.CostKnown)
			if mock.Count() != 4 || notices != 0 || u.Total != want || u.CostKnown == interrupted || u.TokensMissing != interrupted ||
				math.Abs(u.CostUSD-float64(want/15)*0.00002) > 1e-12 {
				t.Fatalf("background settlement usage=%+v err=%v", u, err)
			}
			if interrupted {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation, got %v", err)
				}
				return
			}
			if err != nil || res.Text != "finished" {
				t.Fatalf("lost foreground answer: %v", err)
			}
			configure(false)
			r.Prompt, r.TurnBudget = "another question", .000019
			next, err := Run(ctx, r, nil, nil)
			if err != nil || mock.Count() != 5 || next.Usage.Total != 15 || !next.Usage.CostKnown {
				t.Fatalf("resumed turn usage=%+v err=%v", next.Usage, err)
			}
		})
	}
}

// OMP 19.7.0 makes two summary calls for this conversation. Cancel while
// the second one is in flight, before get_entries can run on the serial queue.
func TestRealOMPInterruptedCompaction(t *testing.T) {
	requireRealOMP(t)
	t.Run("read-only", func(t *testing.T) { interruptedSummary(t, true) })
	t.Run("writable", func(t *testing.T) { interruptedSummary(t, false) })
}

func interruptedSummary(t *testing.T, readOnly bool) {
	ctx, r := realOMP(t)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.ReadOnly = readOnly
	mock := omptest.Start(t, func(q omptest.Request) omptest.Reply {
		if q.Number == 4 {
			cancel()
			return omptest.Reply{Text: "pending", Delay: time.Minute}
		}
		return omptest.Reply{Text: "answer"}
	})
	omptest.WriteConfig(t, mock.AgentDir, map[string]any{
		"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}},
	})
	r.Prompt = strings.Repeat("region ", 3000)
	first, err := Run(ctx, r, nil, nil)
	if err != nil || first.Usage.Total != 15 || mock.Count() != 1 {
		t.Fatalf("initial turn err=%v", err)
	}
	r.Prompt, r.RequireHistory = "finish", true
	inbox := make(chan Control, 1)
	var streamed int64
	res, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "ready" {
			inbox <- Control{Kind: "compact"}
		}
		if e.Usage != nil {
			streamed += e.Usage.Total
		}
		return nil
	}, inbox)
	t.Logf("interrupted compact calls=%d streamed=%d total=%d cost=%.5f known=%t missing=%t readOnly=%t", mock.Count()-1, streamed, res.Usage.Total, res.Usage.CostUSD, res.Usage.CostKnown, res.Usage.TokensMissing, readOnly)
	if mock.Count() != 4 || !errors.Is(err, context.Canceled) || streamed != 15 || res.Usage.Total != 30 ||
		math.Abs(res.Usage.CostUSD-.00004) > 1e-12 || res.Usage.CostKnown || !res.Usage.TokensMissing ||
		len(res.Unstreamed) == 0 || res.Unstreamed[0].Model != omptest.Model || res.Unstreamed[0].Usage.Total != 15 {
		t.Fatalf("lost completed summary or treated partial cost as final: %+v err=%v", res.Usage, err)
	}
}
