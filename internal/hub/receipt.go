package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/routing"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// Reconcile by immutable identity. A failed call may mean that the remote
// operation succeeded. Never replace such a job with a new attempt ID.
func (h *Hub) reconcile(ctx context.Context, key string) error {
	var r attempt
	var commands []command
	var stop, previousLaunch bool
	err := h.run(ctx, func(q *transaction) error {
		a, ok := get[attempt](q, "active", key)
		if !ok {
			return nil
		}
		if a.NextPoll.After(q.now) {
			return nil
		}
		r = a
		previousLaunch = r.Launching
		commands = list[command](q, "command", "AND parent=? ORDER BY CASE json_extract(data,'$.Control.kind') WHEN 'cancel' THEN 0 WHEN 'answer' THEN 1 ELSE 2 END, rowid LIMIT 32", key)
		t := must[Task](q, "task", a.TaskID)
		stop = t.Status == Paused || terminal(t.Status)
		if !r.Sent && !r.Launching {
			if stop {
				r.ID = ""
				return q.receipt(a, worker.Snapshot{ID: key, Identity: a.Target.Identity, State: worker.Canceled}, false)
			}
			r.Launching = true
			q.put("active", r.ID, r.TaskID, r)
		}
		return q.err
	})
	if err != nil || r.ID == "" {
		return err
	}
	var snap worker.Snapshot
	if !r.Sent && !stop && !r.Fencing {
		snap, err = h.transport.start(ctx, r.Target, r.Job)
		if errors.Is(err, worker.ErrRejected) {
			if !previousLaunch {
				return h.run(ctx, func(q *transaction) error {
					return q.receipt(r, worker.Snapshot{ID: key, Identity: r.Target.Identity, State: worker.Failed, Error: err.Error()}, false)
				})
			}
			// The first Start may still be in transit. A later rejection cannot
			// prove its outcome. Persist the fence before any further network I/O.
			if e := h.run(ctx, func(q *transaction) error {
				a := must[attempt](q, "active", key)
				a.Fencing = true
				q.put("active", key, a.TaskID, a)
				q.log("warn", "worker.start.uncertain", a.TaskID, "Reconciling earlier dispatch before retry: "+key)
				return q.err
			}); e != nil {
				return e
			}
			r.Fencing = true
		}
	} else if !r.Fencing {
		for _, c := range commands {
			if stop && c.Control.Kind != "cancel" {
				continue
			}
			failure := h.transport.control(ctx, r.Target, key, c.Control)
			if failure != nil && !errors.Is(failure, worker.ErrRejected) {
				// Ambiguous transport failures preserve the command ID for replay.
				break
			}
			if e := h.run(ctx, func(q *transaction) error {
				if failure != nil {
					msg := "Worker rejected " + c.Control.Kind + " · " + short(redact.Text(failure.Error()), 512)
					q.log("warn", "control.rejected", r.TaskID, msg)
					if r.Job.Session != "" {
						q.message(r.Job.Session, "system", msg)
					}
					q.notify(must[Task](q, "task", r.TaskID), "alert", msg, nil)
					if c.Control.Kind == "answer" {
						for _, d := range children[dialog](q, "dialog", r.TaskID) {
							if d.AttemptID == r.ID && d.RemoteID == c.Control.ID {
								d.Status = "expired"
								q.put("dialog", d.ID, d.TaskID, d)
							}
						}
					}
				}
				q.remove("command", c.ID)
				return nil
			}); e != nil {
				return e
			}
		}
		snap, err = h.transport.poll(ctx, r.Target, key, r.Cursor)
	}
	if r.Fencing {
		// Acknowledge a cancellation tombstone or collect a prior completed
		// result. Keep the original owner when either exchange is interrupted.
		err = h.transport.control(ctx, r.Target, key, omp.Control{ID: r.ID, Kind: "cancel"})
		if err == nil {
			snap, err = h.transport.poll(ctx, r.Target, key, r.Cursor)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return h.run(ctx, func(q *transaction) error {
			latest, ok := get[attempt](q, "active", key)
			if !ok {
				return nil
			}
			reason := short(redact.Text(err.Error()), 512)
			if latest.Error != reason {
				q.log("warn", "worker.reconcile", r.TaskID, reason)
				q.notify(must[Task](q, "task", r.TaskID), "alert", "Awaiting original worker: "+reason, nil)
			}
			latest.Error = reason
			latest.Misses++
			latest.NextPoll = q.now.Add(time.Second << min(6, latest.Misses-1))
			q.put("active", key, r.TaskID, latest)
			return q.err
		})
	}
	err = h.run(ctx, func(q *transaction) error { return q.receipt(r, snap, true) })
	if err == nil && (snap.More || snap.Terminal()) {
		h.wake()
	}
	return err
}

func (q *transaction) receipt(sent attempt, snap worker.Snapshot, ack bool) error {
	r, ok := get[attempt](q, "active", sent.ID)
	if !ok || r.Cursor != sent.Cursor {
		return q.err
	}
	if snap.ID != r.ID || snap.Identity != r.Target.Identity {
		return worker.ErrIdentity
	}
	a := must[planStep](q, "agent", r.AgentID)
	if a.AttemptID != r.ID {
		return errors.New("attempt ownership changed")
	}
	t := must[Task](q, "task", r.TaskID)
	if r.Error != "" {
		q.log("info", "worker.recovered", t.ID, "Reconnected to original attempt "+r.ID)
	}
	r.Sent = true
	r.Fencing = false
	r.Error = ""
	r.Misses = 0
	r.NextPoll = time.Time{}
	prev := r.Cursor
	for _, e := range snap.Events {
		if e.Seq != r.Cursor+1 {
			return errors.New("non-contiguous worker events")
		}
		r.Cursor = e.Seq
		q.applyEvent(&t, &a, &r, e)
	}
	if snap.Cursor != r.Cursor {
		return errors.New("invalid worker cursor")
	}
	r.State = snap.State
	if !snap.Heartbeat.IsZero() {
		r.Heartbeat = snap.Heartbeat
	}
	if snap.Progress.After(r.LastProgress) {
		r.LastProgress = snap.Progress
		r.NudgeStage = 0
	}
	if snap.Stage != "" {
		r.Stage = snap.Stage
	}
	if !snap.Terminal() || snap.More {
		if r.Cursor != prev {
			a.Progress = min(90, 10+int(r.Cursor))
			if a.Mode == "review" {
				a.Progress = t.ReviewProgress.percent(a.Progress)
			}
			q.saveAgent(&a)
			q.progress(&t)
		}
		q.watch(&t, &r, snap)
		q.put("active", r.ID, t.ID, r)
		return q.err
	}
	// Persist all deltas, evidence and terminal transitions in the same commit.
	q.remove("active", r.ID)
	if n, ok := get[node](q, "worker", r.WorkerID); ok && n.Active > 0 && !r.Started.After(parse(n.UpdatedAt)) {
		n.Active--
		q.put("worker", n.ID, "", n)
	}
	// Any unsent command could race the last response. Do not replay a
	// potentially delivered instruction as a new user turn.
	for _, pending := range children[command](q, "command", r.ID) {
		if pending.Control.Kind == "cancel" {
			continue
		}
		msg := fmt.Sprintf("Attempt ended before delivery of %s was confirmed. Check the transcript before resending.", pending.Control.Kind)
		q.log("warn", "control.unconfirmed", t.ID, msg+" "+pending.ID)
		if a.SessionID != "" {
			q.message(a.SessionID, "system", msg)
		}
		q.notify(t, "alert", msg, nil)
		if pending.Control.Kind == "answer" {
			for _, d := range children[dialog](q, "dialog", t.ID) {
				if d.AttemptID == r.ID && d.RemoteID == pending.Control.ID {
					d.Status = "expired"
					q.put("dialog", d.ID, d.TaskID, d)
				}
			}
		}
	}
	q.exec("DELETE FROM records WHERE kind='command' AND parent=?", r.ID)
	for _, d := range children[dialog](q, "dialog", t.ID) {
		if d.Status == "pending" && d.AttemptID == r.ID {
			d.Status = "expired"
			q.put("dialog", d.ID, t.ID, d)
		}
	}
	q.clearWaiting(&t)
	if ack {
		q.put("ack", r.ID, t.ID, attempt{ID: r.ID, TaskID: t.ID, Target: r.Target, Cursor: r.Cursor})
	}
	if a.SessionID != "" {
		q.state(a.SessionID, snap.Result.State)
		q.settleUsage(&t, &r, a.SessionID, snap)
	}
	a.AttemptID = ""
	a.Result = short(redact.Text(snap.Result.Text), 64000)
	// OMP persists native messages for metered turns, even for a provider
	// refusal with missing token counts. Pin their history on subsequent runs.
	a.HasHistory = a.HasHistory || r.Measured || a.Result != "" || a.Prompt != ""
	if a.SessionID != "" && r.missingUsage(snap.State) {
		q.recordUsage(&t, &r, a.SessionID, r.ObservedModel, omp.Usage{TokensMissing: true}, q.now)
	}
	for _, name := range snap.Result.Workflows {
		if !slices.Contains(a.Evidence, name) {
			a.Evidence = append(a.Evidence, name)
		}
	}
	if snap.ReviewPart != nil {
		q.reviewStarted(&t, &r, *snap.ReviewPart)
	}
	request := r.Job
	// Save a minimal receipt, not another copy of the request or transcript.
	r.Finished, r.SHA, r.Test = q.now, snap.SHA, snap.Test
	if snap.Result.State.Model != "" {
		r.ObservedModel = snap.Result.State.Model
	}
	r.Target = worker.Target{}
	r.Job = worker.Job{ID: r.ID, Mode: r.Job.Mode, Model: r.Job.Model, Session: r.Job.Session, Role: r.Job.Role, Workflow: r.Job.Workflow}
	if snap.Result.HistoryUncertain() {
		// Cancellation can replace the worker diagnostic. Keep this warning
		// visible in both the attempt receipt and the task summary.
		snap.Error = "unconfirmed OMP session history. Inspect the worker before explicit retry. " + snap.Error
	}
	r.Error = short(redact.Text(snap.Error), 2048)
	q.put("receipt", r.ID, t.ID, r)
	interrupted := t.Status == Paused || terminal(t.Status)
	// Loss or uncertain history overrides a pause or cancellation. A
	// routine resume must never replay work with unconfirmed effects.
	if snap.State == worker.Lost || snap.Result.HistoryUncertain() {
		q.failure(&t, &a, snap)
		return q.err
	}
	if interrupted && snap.State != worker.Succeeded {
		a.Status = t.Status
		q.saveAgent(&a)
		q.put("task", t.ID, t.ProjectID, t)
		return q.err
	}
	if a.Mode == "cleanup" && snap.State == worker.Failed {
		a.Status = Failed
		q.saveAgent(&a)
		q.log("warn", "git.cleanup.retained", t.ID, snap.Error)
		q.transition(&t, Completed, "worktree retained for manual cleanup")
		return q.err
	}
	if snap.State != worker.Succeeded {
		q.failure(&t, &a, snap)
		return q.err
	}
	p := must[Project](q, "project", t.ProjectID)
	proofErr := routing.ValidateProof(a.Workflow, a.Evidence)
	if proofErr == nil {
		proofErr = q.verify(&t, &a, p, &request, snap)
	}
	if proofErr != nil {
		r.Error = "verification: " + short(redact.Text(proofErr.Error()), 2048)
		q.put("receipt", r.ID, t.ID, r)
		if interrupted {
			a.Status = t.Status
			q.saveAgent(&a)
			q.put("task", t.ID, t.ProjectID, t)
			q.incident(t, a, "verification", proofErr.Error())
			q.log("warn", "receipt.invalid", t.ID, proofErr.Error())
		} else {
			q.incident(t, a, "verification", proofErr.Error())
			q.stop(&t, &a, proofErr.Error())
		}
		return q.err
	}
	if a.Mode == "review" && t.ReviewProgress != nil && !t.ReviewProgress.Complete {
		q.continueReview(&t, &a, interrupted)
		return q.err
	}
	a.Progress = 100
	a.Status = Completed
	if a.Mode == "run" && (t.Result == "" || !a.ReadOnly || a.Role == "lead") {
		t.Result = a.Result
	}
	q.saveAgent(&a)
	q.recovered(t, a, r)
	q.log("info", "agent.complete", t.ID, a.Role+" · "+r.ID)
	if interrupted {
		q.put("task", t.ID, t.ProjectID, t)
	} else {
		q.advance(&t, p)
	}
	return q.err
}

func (q *transaction) progress(t *Task) {
	steps := children[planStep](q, "agent", t.ID)
	if len(steps) == 0 {
		return
	}
	sum := 0
	for _, a := range steps {
		sum += a.Progress
	}
	pct := min(99, sum/len(steps))
	if pct/25 > t.Progress/25 {
		q.notify(*t, "progress", fmt.Sprintf("%s · %d%%", t.Title, pct), nil)
	}
	t.Progress = max(t.Progress, pct)
	t.UpdatedAt = stamp(q.now)
	q.put("task", t.ID, t.ProjectID, t)
}

func (q *transaction) watch(t *Task, r *attempt, snap worker.Snapshot) {
	if terminal(t.Status) || t.Status == Paused {
		return
	}
	watch := routing.Watch{Started: r.Started, Heartbeat: snap.Heartbeat, Progress: r.LastProgress, Stage: r.NudgeStage, Waiting: t.Status == Waiting || snap.Stage == "approval", LongRunning: snap.Stage != "omp"}
	switch routing.Evaluate(q.now, watch) {
	case routing.Nudge:
		q.control(r.ID, omp.Control{Kind: "steer", Text: "Please report observable progress and any blocker before continuing."})
		q.log("info", "freshness.nudge", t.ID, r.ID)
		r.NudgeStage++
	case routing.Dead, routing.Escalate:
		if r.NudgeStage < 3 {
			q.log("warn", "freshness.escalated", t.ID, "Awaiting a conclusive worker receipt for "+r.ID)
			q.notify(*t, "alert", "No recent progress. Check worker "+r.WorkerID, nil)
			r.NudgeStage = 3
		}
	}
}
func (q *transaction) state(sid string, state omp.State) {
	s := must[Session](q, "session", sid)
	if state.Model != "" {
		s.Model = state.Model
	}
	// OMP may resolve an unsupported Persistent request to its unset default.
	if state.Thinking != "" || state.Model != "" && s.Thinking == "persistent" {
		s.Thinking = state.Thinking
	}
	if state.ContextWindow != 0 || state.ContextPercent != 0 {
		s.ContextPercent = state.ContextPercent
	}
	if state.Model != "" || state.SessionID != "" || state.UsageLimit != "" {
		s.Limit = state.UsageLimit
		s.ResetsAt = state.ResetsAt
	}
	s.UpdatedAt = stamp(q.now)
	q.put("session", sid, s.TaskID, s)
}

// settleUsage compares this attempt's final totals to its durable stream.
// Cancellation can interrupt the journal after OMP counted a final message.
// Never charge a previously delivered event again or subtract a partial total.
func (q *transaction) settleUsage(t *Task, r *attempt, sid string, snap worker.Snapshot) {
	u := snap.Result.Usage
	prior := r.Metered
	// A canceled or failed journal callback may still have committed its
	// event. Use per-model attribution only when the ordered sum exactly
	// matches the final total. Otherwise reconcile the aggregate below.
	if tail := snap.Result.Unstreamed; len(tail) > 0 {
		sum := prior
		valid := true
		for _, item := range tail {
			if err := sum.Add(item.Usage); err != nil {
				valid = false
				break
			}
		}
		if valid && sum == u {
			for _, item := range tail {
				q.recordUsage(t, r, sid, item.Model, item.Usage, q.now)
			}
			q.log("info", "usage.reconciled", t.ID, r.ID)
			return
		}
	}
	if !r.Measured {
		if u.Total != 0 || u.Input+u.Output+u.CacheRead+u.CacheWrite != 0 || u.CostUSD != 0 || u.CostKnown || u.TokensMissing || snap.State == worker.Succeeded {
			q.recordUsage(t, r, sid, snap.Result.State.Model, u, q.now)
		}
	} else {
		delta := omp.Usage{
			Input: max(0, u.Input-prior.Input), Output: max(0, u.Output-prior.Output),
			CacheRead: max(0, u.CacheRead-prior.CacheRead), CacheWrite: max(0, u.CacheWrite-prior.CacheWrite),
			Total: max(0, u.Total-prior.Total), Reasoning: max(0, u.Reasoning-prior.Reasoning),
			CostUSD: max(0, u.CostUSD-prior.CostUSD), CostKnown: u.CostKnown, TokensMissing: u.TokensMissing && !prior.TokensMissing,
		}
		if delta.Total > 0 || delta.CostUSD > 0 || delta.Input+delta.Output+delta.CacheRead+delta.CacheWrite > 0 || delta.Reasoning > 0 || delta.TokensMissing {
			q.recordUsage(t, r, sid, snap.Result.State.Model, delta, q.now)
			q.log("info", "usage.reconciled", t.ID, r.ID)
		}
	}
}

// An unpriced interruption does not establish that OMP wrote any history.
// Lost executors may also have spent more since the last reported delta.
func (r attempt) missingUsage(state string) bool {
	if state == worker.Lost {
		return r.Measured || r.Cursor > 0 || r.Stage == "omp" || r.Stage == "tool" || r.Stage == "approval"
	}
	return (state == worker.Canceled || state == worker.Failed) && r.InferenceReady && !r.Measured
}

func (q *transaction) recordUsage(t *Task, r *attempt, sid, model string, u omp.Usage, when time.Time) {
	s := must[Session](q, "session", sid)
	if model == "" {
		model = s.Model
	}
	provider, _, ok := strings.Cut(model, "/")
	if !ok {
		provider = ""
	}
	if when.IsZero() || when.After(q.now.Add(5*time.Minute)) {
		when = q.now
	}
	before := r.Metered.Total
	if err := r.Metered.Add(u); err != nil {
		q.fail(err)
		return
	}
	total := r.Metered.Total - before
	item := Usage{ID: id(), TaskID: t.ID, SessionID: sid, ProjectID: t.ProjectID, WorkerID: r.WorkerID, AttemptID: r.ID, AttemptNumber: r.Number, Model: model, Provider: provider, Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Cost: u.CostUSD, CostKnown: u.CostKnown && !u.TokensMissing, CreatedAt: stamp(when), Total: total, TokensMissing: u.TokensMissing || u.Total == 0, Reasoning: u.Reasoning}
	q.put("usage", item.ID, t.ID, item)
	t.Cost += u.CostUSD
	t.CostKnown = t.CostKnown && item.CostKnown
	s.Tokens += item.Total
	s.Cost += u.CostUSD
	s.CostKnown = s.CostKnown && item.CostKnown
	r.Measured = true
	r.Budget = max(0, r.Budget-u.CostUSD)
	q.put("session", sid, t.ID, s)
	q.put("task", t.ID, t.ProjectID, *t)
}
func (q *transaction) applyEvent(t *Task, a *planStep, r *attempt, e worker.Event) {
	v := e.Event
	if a.SessionID == "" {
		return
	}
	if v.State != nil {
		if v.State.Model != "" {
			r.ObservedModel = v.State.Model
		}
		q.state(a.SessionID, *v.State)
	}
	if v.Usage != nil {
		q.recordUsage(t, r, a.SessionID, v.Model, *v.Usage, e.Time)
	}
	switch v.Kind {
	case "review_part":
		var part worker.ReviewPart
		if json.Unmarshal([]byte(v.Text), &part) == nil {
			q.reviewStarted(t, r, part)
		}
	case "ready":
		// OMP emits this immediately before the request, after startup checks.
		r.InferenceReady = true
	case "approval", "question":
		if t.Status == Paused || terminal(t.Status) {
			return
		}
		d := dialog{Approval: Approval{ID: id(), TaskID: t.ID, SessionID: a.SessionID, Kind: v.Kind, Question: redact.Text(v.Text), Options: append([]string{}, v.Options...), Status: "pending", CreatedAt: stamp(q.now)}, AttemptID: r.ID, RemoteID: v.ID}
		q.put("dialog", d.ID, t.ID, d)
		q.transition(t, Waiting, "operator response required")
		q.notify(*t, v.Kind, d.Question, &d)
	case "dialog_closed":
		for _, d := range children[dialog](q, "dialog", t.ID) {
			if d.AttemptID == r.ID && d.RemoteID == v.ID && d.Status == "pending" {
				d.Status = "expired"
				q.put("dialog", d.ID, t.ID, d)
			}
		}
		q.clearWaiting(t)
	case "assistant":
		a.HasHistory = true
		q.message(a.SessionID, "assistant", v.Text)
	case "workflow":
		if v.Workflow != "" && !slices.Contains(a.Evidence, v.Workflow) {
			a.Evidence = append(a.Evidence, v.Workflow)
		}
	case "tool_start", "tool_end":
		a.HasHistory = true
		q.message(a.SessionID, "tool", v.Kind+" "+v.Tool)
	case "agent", "notice", "error":
		q.message(a.SessionID, "system", strings.TrimSpace(v.Agent+" "+v.Text))
		if v.Kind == "error" {
			q.log("warn", "omp.error", t.ID, v.Text)
		}
	}
}
func (q *transaction) stop(t *Task, a *planStep, reason string) {
	a.Status = Failed
	q.saveAgent(a)
	q.interrupt(t.ID)
	q.transition(t, Failed, reason)
}
func (q *transaction) failure(t *Task, a *planStep, snap worker.Snapshot) {
	reason := snap.Error
	if reason == "" {
		reason = snap.State
	}
	diagnostic := reason
	if code := snap.Result.Code; code != "" {
		if status, ok := strings.CutPrefix(code, "http_"); ok {
			code = "HTTP " + status
		}
		diagnostic = code + " " + reason
	}
	f := routing.Classify(errors.New(diagnostic), a.Tries-1, t.MaxRetries)
	if snap.State == worker.Lost || snap.Result.HistoryUncertain() || snap.Result.Code == omp.CostUnconfirmedCode {
		// A transient error in the same receipt cannot authorize replay
		// when the native history or a pending charge is uncertain.
		f = routing.Failure{Class: "uncertain"}
	} else if snap.Result.Code == omp.RetryExhaustedCode {
		// The native retry loop already finished. Earlier tool actions
		// may remain in the worktree even when no reply was delivered.
		f = routing.Failure{Class: "provider"}
	}
	q.incident(*t, *a, f.Class, reason)
	q.log("warn", "failure."+f.Class, t.ID, reason)
	if snap.State == worker.Lost {
		reason = "unconfirmed effects after executor loss; inspect before explicit retry"
	} else if snap.State == worker.Failed && (a.Mode == "run" || a.Mode == "review") && a.Tries <= t.MaxRetries && (f.Retry || f.Class == "unknown" && snap.Result.Retryable) {
		if a.Mode == "run" && a.ReadOnly && !a.HasHistory {
			a.WorkerID = ""
			if t.AgentCount == 1 {
				t.WorkerID = ""
			}
		}
		if f.Failover && len(a.Failover) > 0 {
			q.selectFailover(*t, a)
		}
		a.Next = q.now.Add(max(f.Delay, 2*time.Second))
		a.Status = Queued
		a.Progress = 0
		if a.Mode == "review" {
			a.Progress = t.ReviewProgress.percent(0)
		}
		q.saveAgent(a)
		if t.Status != Waiting {
			q.transition(t, Queued, "backoff: "+f.Class)
		}
		return
	}
	q.stop(t, a, reason)
}
