package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// Exercise the CLI's detached worker path with a local, scripted RPC peer.
// The child uses the same test executable, never a model, profile or network.
func TestMain(m *testing.M) {
	if dir := os.Getenv("TEST_HUB_RPC_DIR"); dir != "" && len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "worker-agent":
			err = worker.Agent(os.Args[2:])
		case "--version":
			fmt.Println("omp/19.7.0")
		case "--mode":
			err = serveReceiptRPC(dir)
		default:
			os.Exit(m.Run())
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func serveReceiptRPC(dir string) error {
	i := slices.Index(os.Args, "--session-id")
	if i < 0 || i+1 >= len(os.Args) {
		return errors.New("missing fixture session")
	}
	sid := os.Args[i+1]
	type frame = map[string]any
	// Model the same persistent journal as the RPC peer. A missing file
	// cannot establish that the two responses are the only charges.
	j := slices.Index(os.Args, "--session-dir")
	if j < 0 || j+1 >= len(os.Args) {
		return errors.New("missing fixture session directory")
	}
	file := filepath.Join(os.Args[j+1], "test_"+sid+".jsonl")
	journal, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer journal.Close()
	appendRow := json.NewEncoder(journal).Encode
	if err := appendRow(frame{"type": "session", "id": sid}); err != nil {
		return err
	}
	entries := []frame{}
	recv, send := json.NewDecoder(os.Stdin).Decode, json.NewEncoder(os.Stdout).Encode
	if err := send(frame{"type": "ready", "protocolVersion": 1, "supportedProtocolVersions": []int{1, 2}, "maxFrameBytes": 1048576, "maxReassembledFrameBytes": 67108864}); err != nil {
		return err
	}
	mark := func(file string) error {
		return os.WriteFile(filepath.Join(dir, file), nil, 0600)
	}
	done := 0
	scenario := os.Getenv("TEST_HUB_RPC_SCENARIO")
	var late frame
	for {
		var req frame
		if err := recv(&req); err != nil {
			if errors.Is(err, io.EOF) {
				if scenario == "lease" && done > 0 {
					return send(frame{"type": "notice", "source": "session-persistence", "level": "error", "message": "private storage diagnostic"})
				}
				if late != nil {
					return send(late)
				}
				return nil
			}
			return err
		}
		data := frame{}
		switch req["type"] {
		case "negotiate_protocol":
			data["protocolVersion"] = 2
		case "set_cache_warming":
			data["mode"] = "off"
		case "get_state":
			if done > 0 && scenario == "hold" {
				if err := mark("settled"); err != nil {
					return err
				}
				deadline := time.Now().Add(15 * time.Second)
				for {
					if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
						break
					}
					if time.Now().After(deadline) {
						return errors.New("fixture timed out awaiting release")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			data = frame{"sessionId": sid, "sessionFile": file, "isSettled": true,
				"model": frame{"id": "fixture", "provider": "local", "name": "Fixture", "api": "test", "baseUrl": "", "reasoning": false, "input": []string{"text"},
					"cost": frame{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0}, "contextWindow": 4000, "maxTokens": 1000},
				"dumpTools": []frame{{"name": "read", "description": "fixture only"}}}
		case "get_entries":
			data = frame{"entries": entries, "leafId": nil}
			if len(entries) > 0 {
				data["leafId"] = entries[len(entries)-1]["id"]
			}
		case "set_event_filter":
			data["events"] = req["events"]
		case "set_subagent_subscription":
			data["level"] = req["level"]
		case "get_session_stats":
			data = frame{"sessionId": sid, "userMessages": done, "assistantMessages": done, "toolCalls": 0, "toolResults": 0, "totalMessages": done * 2,
				"tokens": frame{"input": done, "output": done, "cacheRead": 0, "cacheWrite": 0, "total": done * 2}, "premiumRequests": 0, "cost": float64(done) * 0.25}
		case "steer":
			if err := mark("steered"); err != nil {
				return err
			}
		case "prompt":
			f, err := os.OpenFile(filepath.Join(dir, "prompts"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(f, sid)
			if closeErr := f.Close(); closeErr != nil {
				return closeErr
			}
			if err != nil {
				return err
			}
			data["agentInvoked"] = true
		}
		if err := send(frame{"type": "response", "id": req["id"], "command": req["type"], "success": true, "data": data}); err != nil {
			return err
		}
		if req["type"] != "prompt" {
			continue
		}
		done = 1
		if scenario == "meter" || scenario == "late" {
			done = 2
		}
		for n := range done {
			msg := frame{"role": "assistant", "content": []frame{{"type": "text", "text": "fixture done"}}, "api": "test", "provider": "local", "model": "fixture",
				"usage": frame{"input": 1, "output": 1, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 2,
					"cost": frame{"input": 0.125, "output": 0.125, "cacheRead": 0, "cacheWrite": 0, "total": 0.25}},
				"stopReason": "stop", "timestamp": n + 1}
			event := frame{"type": "message_end", "message": msg}
			delay := scenario == "late" && n == 1
			if delay {
				// Both messages appear in the session statistics above.
				// Hold the second event until the worker closes stdin.
				msg["model"] = "other"
			}
			entry := frame{"type": "message", "id": fmt.Sprintf("reply-%d", n), "message": msg}
			if err := appendRow(entry); err != nil {
				return err
			}
			entries = append(entries, entry)
			if delay {
				late = event
				continue
			}
			if err := send(event); err != nil {
				return err
			}
		}
		if err := send(frame{"type": "prompt_result", "id": req["id"], "agentInvoked": true, "status": "completed", "sessionSettled": true}); err != nil {
			return err
		}
	}
}

func receiptProcess(t *testing.T, scenario string) (*Hub, context.Context, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	dir := t.TempDir()
	t.Setenv("TEST_HUB_RPC_DIR", dir)
	t.Setenv("TEST_HUB_RPC_SCENARIO", scenario)
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	h := newTestHub(t)
	h.online(t)
	program, err := os.Executable()
	check(t, err)
	h.config.OMP = program
	info, err := worker.Probe(ctx, h.target(node{}))
	check(t, err)
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Identity = info.Identity
		q.put("worker", n.ID, "", n)
	})
	return h, ctx, dir
}

func waitForReceipt(t *testing.T, ctx context.Context, h *Hub, r attempt) Snapshot {
	t.Helper()
	for {
		check(t, h.reconcile(ctx, r.ID))
		v := h.view(t)
		if terminal(v.Tasks[0].Status) {
			return v
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func TestDelayedStartProcess(t *testing.T) {
	h, ctx, dir := receiptProcess(t, "replay")
	now := time.Now()
	h.clock = func() time.Time { return now }
	checkout := filepath.Join(dir, "checkout")
	p := h.submit(t, "projects", Project{Name: "receipt", Path: checkout}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "What is the project status?", Model: "local/fixture"}).(Task)
	first := h.take(t)[0]
	// Delay just the original request. The retransmission reaches the worker
	// while the checkout is absent. Then a checkout appears before delivery.
	h.transport.start = func(context.Context, worker.Target, worker.Job) (worker.Snapshot, error) {
		h.transport.start = worker.Start
		return worker.Snapshot{}, errors.New("lost start response")
	}
	check(t, h.reconcile(ctx, first.ID))
	now = now.Add(2 * time.Second)
	check(t, h.reconcile(ctx, first.ID))
	if got := h.view(t).Tasks[0]; got.Status != Failed || got.Cost != 0 {
		t.Fatalf("retransmission: %s, cost %.2f", got.Status, got.Cost)
	}
	check(t, os.Mkdir(checkout, 0700))
	old, err := worker.Start(ctx, first.Target, first.Job)
	check(t, err)
	for !old.Terminal() || old.More {
		time.Sleep(40 * time.Millisecond)
		old, err = worker.Poll(ctx, first.Target, first.ID, old.Cursor)
		check(t, err)
	}
	journal := filepath.Join(dir, "prompts")
	if _, err := os.Stat(journal); !errors.Is(err, os.ErrNotExist) || old.State != worker.Failed || old.Stage != "admission" || old.Error == "" {
		t.Errorf("delayed start must retain the failed admission without a prompt, state=%s stage=%s journal=%v", old.State, old.Stage, err)
	}
	check(t, h.change(t, "POST", "tasks", task.ID, "retry", nil))
	runs := h.take(t)
	if len(runs) != 1 || runs[0].ID == first.ID || runs[0].Job.Session != first.Job.Session {
		t.Fatal("retry did not create one new attempt on the same session")
	}
	v := waitForReceipt(t, ctx, h, runs[0])
	data, err := os.ReadFile(journal)
	check(t, err)
	prompts := len(strings.Fields(string(data)))
	t.Logf("delayed start=%s/%s, explicit retry=%s, prompts=%d, charged $%.2f", old.State, old.Stage, v.Tasks[0].Status, prompts, v.Tasks[0].Cost)
	if prompts != 1 || v.Tasks[0].Status != Completed || v.Tasks[0].Cost != 0.25 || v.Tasks[0].Attempts != 2 {
		t.Fatal("expected only the explicit retry to invoke and charge for one prompt")
	}
}

func TestLateSteerProcess(t *testing.T) {
	h, ctx, dir := receiptProcess(t, "hold")
	p := h.project(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Review the report", Model: "local/fixture"})
	r := h.take(t)[0]
	// Pause the final get_state after prompt_result. The worker still owns
	// the attempt, but OMP is no longer accepting follow-up controls.
	release := func() { check(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0600)) }
	defer release()
	for {
		check(t, h.reconcile(ctx, r.ID))
		if _, err := os.Stat(filepath.Join(dir, "settled")); err == nil {
			break
		}
		if got := h.view(t).Tasks[0]; terminal(got.Status) {
			t.Fatal("early exit:", got.Reason)
		}
		time.Sleep(35 * time.Millisecond)
	}
	check(t, h.change(t, "POST", "sessions", r.Job.Session, "message", map[string]string{"text": "Please also review the next report"}))
	check(t, h.reconcile(ctx, r.ID))
	db, err := sql.Open("sqlite", "file:"+filepath.Join(r.Target.StateDir, "worker.sqlite")+"?mode=ro&_pragma=busy_timeout(3000)")
	check(t, err)
	defer db.Close()
	// Cover two full inbox polls while the RPC loop is blocked.
	time.Sleep(550 * time.Millisecond)
	var pending int
	check(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM inbox WHERE attempt=? AND body IS NOT NULL", r.ID).Scan(&pending))
	release()
	v := waitForReceipt(t, ctx, h, r)
	snap, err := worker.Poll(ctx, r.Target, r.ID, 0)
	check(t, err)
	var warning string
	for _, e := range snap.Events {
		if e.Event.Kind == "error" && strings.Contains(e.Event.Text, "delivery") {
			warning = e.Event.Text
		}
	}
	logged := slices.ContainsFunc(v.Logs, func(l Log) bool {
		return l.TaskID == r.TaskID && l.Event == "omp.error" && l.Level == "warn" && l.Message == warning
	})
	var transcript bool
	h.test(t, func(q *transaction) {
		transcript = slices.ContainsFunc(children[Message](q, "message", r.Job.Session), func(m Message) bool {
			return m.Kind == "system" && m.Text == warning
		})
	})
	t.Logf("pending=%d, worker warning=%q, omp.error=%t, session warning=%t", pending, warning, logged, transcript)
	if _, err := os.Stat(filepath.Join(dir, "steered")); !errors.Is(err, os.ErrNotExist) || pending != 1 || v.Tasks[0].Status != Completed || warning == "" || !logged || !transcript {
		t.Fatal("accepted but undelivered control must remain pending until a visible warning is committed")
	}
}

func TestInterruptedMeterProcess(t *testing.T) {
	h, ctx, _ := receiptProcess(t, "meter")
	p := h.project(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 0.50}))
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Review the report", Model: "local/fixture", EstimateUSD: 0.50})
	r := h.take(t)[0]
	// Interrupt the second usage journal write, but permit terminal receipts.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(r.Target.StateDir, "worker.sqlite")+"?mode=rw&_pragma=busy_timeout(3000)")
	check(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, `CREATE TRIGGER interrupt_meter BEFORE INSERT ON events
		WHEN json_extract(NEW.event,'$.kind')='usage' AND EXISTS(
			SELECT 1 FROM events WHERE attempt=NEW.attempt AND json_extract(event,'$.kind')='usage'
		)
		BEGIN SELECT RAISE(ABORT,'fixture interrupted second usage write'); END`)
	check(t, err)
	waitForReceipt(t, ctx, h, r)
	snap, err := worker.Poll(ctx, r.Target, r.ID, 0)
	check(t, err)
	if snap.State != worker.Failed || snap.Result.Usage.Total != 4 || snap.Result.Usage.CostUSD != 0.50 || !strings.Contains(snap.Error, "fixture interrupted second usage write") {
		t.Fatalf("unexpected fixture result %s %+v %q", snap.State, snap.Result.Usage, snap.Error)
	}
	check(t, h.run(ctx, func(q *transaction) error { return q.receipt(r, snap, true) }))
	v := h.view(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "One more update", Model: "local/fixture", EstimateUSD: 0.25})
	runs := h.take(t)
	t.Logf("worker=4 tokens/$0.50, hub=%d tokens/$%.2f, admitted=%d", v.Sessions[0].Tokens, v.Tasks[0].Cost, len(runs))
	if len(runs) != 0 || v.Tasks[0].Status != Failed || v.Tasks[0].Cost != 0.50 || v.Sessions[0].Tokens != 4 {
		t.Fatal("expected the terminal spend to count exactly once and exhaust the budget")
	}
}

func TestLostLeaseProcess(t *testing.T) {
	h, ctx, _ := receiptProcess(t, "lease")
	p := h.project(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Review the report", Model: "local/fixture", MaxRetries: 2})
	r := h.take(t)[0]
	waitForReceipt(t, ctx, h, r)
	snap, err := worker.Poll(ctx, r.Target, r.ID, 0)
	check(t, err)
	u := snap.Result.Usage
	if !snap.Result.HistoryUncertain() || snap.Result.Retryable || u.Total != 2 || u.CostUSD != .25 || u.CostKnown || !u.TokensMissing {
		t.Fatalf("unconfirmed receipt code=%s usage=%+v", snap.Result.Code, u)
	}
	check(t, h.run(ctx, func(q *transaction) error { return q.receipt(r, snap, true) }))
	v := h.view(t)
	job, session := v.Tasks[0], v.Sessions[0]
	if job.Status != Failed || job.Attempts != 1 || job.Cost != .25 || job.CostKnown || session.Tokens != 2 ||
		session.Cost != .25 || session.CostKnown || len(v.Usage) != 2 || strings.Contains(job.Reason, "private") {
		t.Fatalf("invalid lease settlement: %s task=%g session=%g entries=%d", job.Status, job.Cost, session.Cost, len(v.Usage))
	}
}

func TestLateMeterProcess(t *testing.T) {
	h, ctx, _ := receiptProcess(t, "late")
	p := h.project(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 0.50}))
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Review the report", Model: "local/fixture", EstimateUSD: 0.50})
	r := h.take(t)[0]
	waitForReceipt(t, ctx, h, r)
	snap, err := worker.Poll(ctx, r.Target, r.ID, 0)
	check(t, err)
	if snap.State != worker.Succeeded || snap.Result.Usage.Total != 4 || snap.Result.Usage.CostUSD != 0.50 ||
		len(snap.Result.Unstreamed) != 1 || snap.Result.Unstreamed[0].Model != "local/other" {
		t.Fatalf("overlapping stats and final frame state=%s usage=%+v late=%+v err=%s",
			snap.State, snap.Result.Usage, snap.Result.Unstreamed, snap.Error)
	}
	// A retried poll must not add a third charge.
	check(t, h.run(ctx, func(q *transaction) error { return q.receipt(r, snap, true) }))
	v := h.view(t)
	models := map[string]int64{}
	for _, item := range v.Usage {
		if !item.CostKnown || item.Cost != 0.25 || item.AttemptID != r.ID {
			t.Fatalf("unexpected charge %+v", item)
		}
		models[item.Model] += item.Total
	}
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "One more update", Model: "local/fixture", EstimateUSD: 0.25})
	runs := h.take(t)
	t.Logf("worker=%d tokens, hub=%v cost=$%.2f, admitted=%d", snap.Result.Usage.Total, models, v.Tasks[0].Cost, len(runs))
	if len(v.Usage) != 2 || models["local/fixture"] != 2 || models["local/other"] != 2 ||
		v.Tasks[0].Status != Completed || v.Tasks[0].Cost != 0.50 || v.Sessions[0].Tokens != 4 || len(runs) != 0 {
		t.Fatal("expected each model to count once and exhaust the budget")
	}
}
