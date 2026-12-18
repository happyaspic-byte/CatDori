package hub

import (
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

func terminal(s string) bool { return s == Completed || s == Failed || s == Canceled }

func (q *transaction) transition(t *Task, status, reason string) {
	reason = short(redact.Text(reason), 2048)
	changed := t.Status != status || t.Reason != reason
	t.Status = status
	t.Reason = reason
	t.UpdatedAt = stamp(q.now)
	if status == Completed {
		t.Progress = 100
	}
	if terminal(status) {
		t.FinishedAt = t.UpdatedAt
	} else {
		t.FinishedAt = ""
	}
	q.put("task", t.ID, t.ProjectID, *t)
	if !changed {
		return
	}
	level, kind := "info", "progress"
	text := fmt.Sprintf("%s · %s (%d%%)", t.Title, status, t.Progress)
	if reason != "" {
		text += " — " + reason
	}
	switch status {
	case Failed, Blocked:
		level, kind = "warn", "alert"
	case Completed:
		kind = "result"
		text += "\n" + t.Result
	}
	q.log(level, "task."+status, t.ID, text)
	q.notify(*t, kind, text, nil)
}
func (q *transaction) dependencies(t Task) error {
	if len(t.Dependencies) > 128 {
		return invalid("too many dependencies")
	}
	queue := slices.Clone(t.Dependencies)
	visited := map[string]bool{}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		if key == t.ID {
			return invalid("circular task dependency")
		}
		if visited[key] {
			continue
		}
		visited[key] = true
		dep, ok := get[Task](q, "task", key)
		if !ok || dep.ProjectID != t.ProjectID {
			return invalid("dependency must belong to this project")
		}
		queue = append(queue, dep.Dependencies...)
	}
	return q.err
}

func (q *transaction) create(in Input, source string) (Task, error) {
	t := Task{ID: id(), Input: in, CreatedAt: stamp(q.now), CostKnown: true, Source: source}
	if err := q.plan(&t); err != nil {
		return Task{}, err
	}
	q.put("policy", t.ID, t.ProjectID, policyHash(must[Project](q, "project", t.ProjectID)))
	q.transition(&t, Queued, "")
	return t, q.err
}

// Resolve the project default once, independently of tool authorization.
// An explicit thinking choice (including auto) takes precedence.
func (p Project) thinking(level string) string {
	if level == "" && p.Persistent {
		return "persistent"
	}
	return level
}

func (q *transaction) plan(t *Task) error {
	p := must[Project](q, "project", t.ProjectID)
	if q.err != nil {
		return q.err
	}
	if strings.TrimSpace(t.Prompt) == "" || len(t.Prompt) > 64000 || len(t.Title) > 512 {
		return invalid("supply a prompt of 1–64000 bytes and a title of up to 512 bytes")
	}
	if t.Priority < 0 || t.Priority > 100 || t.AgentCount < 0 || t.AgentCount > 32 || t.MaxRetries < 0 || t.MaxRetries > 5 || t.EstimateUSD < 0 {
		return invalid("priority 0–100, agents 0–32, retries 0–5 and nonnegative estimate required")
	}
	t.Thinking = p.thinking(t.Thinking)
	if err := validateModel(t.Model, t.Thinking); err != nil {
		return err
	}
	if err := p.checkModel(t.Model); err != nil {
		return err
	}
	if err := q.dependencies(*t); err != nil {
		return err
	}
	if t.Dependencies == nil {
		t.Dependencies = []string{}
	}
	if strings.TrimSpace(t.Title) == "" {
		t.Title = short(strings.Split(strings.TrimSpace(t.Prompt), "\n")[0], 96)
	}
	t.Title = redact.Text(t.Title)
	s := must[Settings](q, "settings", "global")
	left, limited := q.remaining(s)
	if !limited {
		left = 0
	}
	request := routing.Input{Prompt: t.Prompt, Kind: t.Kind, Model: t.Model, Thinking: t.Thinking, Workflow: t.Workflow, Roles: p.planningRoles(s.Roles),
		Superkit: s.Superkit, SuperkitUnavailable: true, RequireReview: p.Worktree, Agents: t.AgentCount,
		DependencyCount: len(t.Dependencies), BudgetUSD: max(left, 0), EstimateUSD: t.EstimateUSD}
	d := routing.Plan(request)
	// Establish the principal and pinned review models before automatically
	// enabling a worker-specific workflow. An explicit workflow is never
	// replaced when a dependency is unavailable.
	if d.Error == "" && d.Heavy && d.Workflow == "" && t.Workflow != "none" {
		for _, n := range all[node](q, "worker") {
			if n.Status != "online" || n.Error != "" || n.OMPVersion == "" || projectDir(p, n) == "" {
				continue
			}
			writer, eligible := false, true
			for _, step := range d.Steps {
				writer = writer || !step.ReadOnly
				if writer && !p.offers(n, step.Model) {
					eligible = false
					break
				}
			}
			if !writer || !eligible {
				continue
			}
			if n.Caps.Superkit {
				request.SuperkitUnavailable = false
			}
			if slices.Contains(n.Caps.Tools, "task") {
				request.Tools = []string{"task"}
			}
		}
		if !request.SuperkitUnavailable || len(request.Tools) > 0 {
			d = routing.Plan(request)
		}
	}
	if d.Error != "" {
		return invalid(d.Error)
	}
	if len(d.Steps) == 0 {
		return invalid("empty task plan")
	}
	t.Kind = d.Kind
	t.Workflow = d.Workflow
	t.MemoryMB = d.MemoryMB
	t.DiskMB = d.DiskMB
	t.Heavy = d.Heavy
	q.put("agent_limit", t.ID, t.ProjectID, t.AgentCount)
	t.AgentCount = 0
	// Worktree publication always passes an independent review. Auxiliary steps
	// never receive Git credentials through the review protocol.
	writer := false
	for _, step := range d.Steps {
		mode := "run"
		if writer && p.Worktree {
			mode = "review"
		}
		writer = writer || !step.ReadOnly
		q.step(t, step, mode)
	}
	q.log("info", "route", t.ID, d.Reason)
	return q.err
}
func (q *transaction) step(t *Task, step routing.Step, mode string) planStep {
	a := planStep{Agent: Agent{ID: id(), TaskID: t.ID, Step: step, Status: Queued, Evidence: []string{}, UpdatedAt: stamp(q.now)}, Mode: mode}
	if mode == "run" || mode == "review" {
		t.AgentCount++
		q.newSession(&a, t)
	}
	q.put("agent", a.ID, t.ID, a)
	return a
}
func (q *transaction) newSession(a *planStep, t *Task) {
	a.SessionID = id()
	s := Session{ID: a.SessionID, TaskID: t.ID, ProjectID: t.ProjectID, Role: a.Role, Status: a.Status, Model: a.Model, Thinking: a.Thinking, CostKnown: true, UpdatedAt: stamp(q.now)}
	if a.Mode == "review" && t.ReviewProgress != nil {
		part := t.ReviewProgress.next()
		s.ReviewPart = &part
	}
	q.put("session", s.ID, t.ID, s)
}

func (q *transaction) saveAgent(a *planStep) {
	a.UpdatedAt = stamp(q.now)
	q.put("agent", a.ID, a.TaskID, *a)
	if a.SessionID != "" {
		s := must[Session](q, "session", a.SessionID)
		s.Status = a.Status
		s.WorkerID = a.WorkerID
		s.UpdatedAt = a.UpdatedAt
		q.put("session", s.ID, a.TaskID, s)
	}
}
func (q *transaction) control(attemptID string, c omp.Control) {
	if c.Kind != "cancel" {
		r := must[attempt](q, "active", attemptID)
		if r.Fencing || r.Stage == "finalize" || r.Stage == "commit" || r.Stage == "verify" {
			q.fail(conflict("agent turn is no longer accepting input"))
			return
		}
	}
	key := id()
	if c.ID == "" {
		c.ID = key
	}
	if err := worker.ValidateControl(c); err != nil {
		q.fail(invalid(err.Error()))
		return
	}
	q.put("command", key, attemptID, command{key, attemptID, c})
}
func (q *transaction) interrupt(taskID string) {
	for _, r := range children[attempt](q, "active", taskID) {
		q.control(r.ID, omp.Control{Kind: "cancel"})
	}
	for _, d := range children[dialog](q, "dialog", taskID) {
		if d.Status == "pending" {
			d.Status = "expired"
			q.put("dialog", d.ID, taskID, d)
		}
	}
}
func (q *transaction) action(t *Task, action string) error {
	agents := children[planStep](q, "agent", t.ID)
	status := t.Status
	switch action {
	case "archive", "unarchive":
		// Archiving hides finished work without discarding its evidence,
		// usage or review history. It never changes the execution state.
		if action == "archive" {
			if !terminal(status) {
				return conflict("only completed, failed or canceled tasks can be archived")
			}
			if t.ArchivedAt != "" {
				return conflict("task already archived")
			}
			t.ArchivedAt = stamp(q.now)
			q.log("info", "task.archive", t.ID, short(redact.Text(t.Title), 512)+" — archived")
		} else {
			if t.ArchivedAt == "" {
				return conflict("task is not archived")
			}
			t.ArchivedAt = ""
			q.log("info", "task.unarchive", t.ID, short(redact.Text(t.Title), 512)+" — unarchived")
		}
		q.put("task", t.ID, t.ProjectID, *t)
	case "pause", "cancel":
		if t.ArchivedAt != "" {
			return conflict("task is archived; unarchive it first")
		}
		if terminal(status) || action == "pause" && status != Running && status != Queued {
			return conflict("action incompatible with task state")
		}
		if status == Review && action == "cancel" {
			if e, _ := get[evidence](q, "evidence", t.ID); e.MergedSHA != "" || e.Merging || e.Publishing {
				return conflict("publication in progress or already merged")
			}
		}
		next := Paused
		if action == "cancel" {
			next = Canceled
		}
		q.interrupt(t.ID)
		for _, a := range agents {
			if a.Status == Completed || a.AttemptID != "" {
				continue
			}
			a.Status = next
			q.saveAgent(&a)
		}
		q.transition(t, next, "operator request")
	case "resume", "retry":
		if t.ArchivedAt != "" {
			return conflict("task is archived; unarchive it first")
		}
		if err := q.checkPolicy(*t, must[Project](q, "project", t.ProjectID)); err != nil {
			return err
		}
		if (action == "resume" && status != Paused && status != Blocked) || (action == "retry" && status != Failed && status != Canceled) {
			return conflict("action incompatible with task state")
		}
		if len(children[attempt](q, "active", t.ID)) > 0 {
			return conflict("worker receipt pending; reconcile before resuming")
		}
		ev, _ := get[evidence](q, "evidence", t.ID)
		if ev.MergedSHA != "" {
			if ev.Revert != nil && status != Paused && status != Canceled {
				return conflict("revert already prepared locally")
			}
			for _, a := range agents {
				if a.Status != Completed && a.Mode != "regression" && a.Mode != "cleanup" && a.Mode != "rollback" {
					return conflict("cannot rerun a published stage")
				}
			}
		}
		pending := false
		for _, a := range agents {
			if a.Status == Completed {
				continue
			}
			pending = true
			a.Status = Queued
			a.Next = time.Time{}
			a.Progress = 0
			if a.Mode == "review" {
				a.Progress = t.ReviewProgress.percent(0)
			}
			if action == "retry" {
				a.Tries = 0
			}
			q.saveAgent(&a)
		}
		if !pending {
			if len(agents) == 0 {
				return conflict("no remaining stage; submit a new task")
			}
			p := must[Project](q, "project", t.ProjectID)
			if ev.PushedSHA != "" && (!ev.ready(*t, p) || ev.PushedSHA != t.Commit) {
				return conflict("publication evidence invalidated; submit a new task")
			}
			if status == Failed {
				return conflict("no failed stage to retry; submit a new task")
			}
			// A conclusive receipt can win a race with pause. Advance from
			// the saved result without replaying an already completed writer.
			q.advance(t, p)
		} else {
			q.transition(t, Queued, "")
		}
	default:
		return missing("action")
	}
	return q.err
}
func (q *transaction) editTask(t *Task, in Input) error {
	if t.Status != Queued && t.Status != Paused && t.Status != Blocked {
		return conflict("only queued, blocked or paused tasks may be edited")
	}
	if in.ProjectID != t.ProjectID {
		return invalid("cannot reassign a task to another project")
	}
	needsPlan := in.Kind != t.Kind || in.Workflow != t.Workflow || in.AgentCount != t.AgentCount ||
		in.Prompt != t.Prompt || !slices.Equal(in.Dependencies, t.Dependencies)
	if t.Attempts == 0 && needsPlan {
		if in.AgentCount == t.AgentCount {
			// The displayed count includes any required independent review.
			// Restore the originally requested limit for a fresh plan.
			requested, _ := get[int](q, "agent_limit", t.ID)
			in.AgentCount = requested
		}
		for _, a := range children[planStep](q, "agent", t.ID) {
			q.remove("agent", a.ID)
			q.remove("session", a.SessionID)
		}
		t.Input = in
		if err := q.plan(t); err != nil {
			return err
		}
	} else {
		if needsPlan {
			return conflict("started tasks keep their prompt, plan and dependencies")
		}
		if in.Priority < 0 || in.Priority > 100 || strings.TrimSpace(in.Title) == "" || len(in.Title) > 512 || in.MaxRetries < 0 || in.MaxRetries > 5 || in.EstimateUSD < 0 {
			return invalid("invalid task settings")
		}
		if err := validateModel(in.Model, in.Thinking); err != nil {
			return err
		}
		p := must[Project](q, "project", t.ProjectID)
		in.Thinking = p.thinking(in.Thinking)
		if err := p.checkModel(in.Model); err != nil {
			return err
		}
		if t.Model != in.Model || t.Thinking != in.Thinking {
			for _, a := range children[planStep](q, "agent", t.ID) {
				if a.Status == Completed || a.SessionID == "" {
					continue
				}
				var model, thinking *string
				if t.Model != in.Model {
					model = &in.Model
				}
				if t.Thinking != in.Thinking {
					thinking = &in.Thinking
				}
				if err := q.changeModel(a.SessionID, model, thinking); err != nil {
					return err
				}
			}
		}
		in.Title = redact.Text(in.Title)
		t.Input = in
	}
	q.transition(t, t.Status, t.Reason)
	return q.err
}
func validateModel(model, thinking string) error {
	if len(model) > 256 || strings.ContainsAny(model, " \n\r\t\x00") || strings.HasPrefix(model, "-") {
		return invalid("invalid model identifier")
	}
	switch thinking {
	case "", "auto", "max", "off", "minimal", "low", "medium", "high", "xhigh", "persistent":
		return nil
	}
	return invalid("unsupported thinking level")
}

// A missing field preserves the plan's request. The effective session level
// may be lower than requested on a model without native Persistent support.
func (q *transaction) changeModel(sid string, model, thinking *string) error {
	s := must[Session](q, "session", sid)
	p := must[Project](q, "project", s.ProjectID)
	for _, a := range children[planStep](q, "agent", s.TaskID) {
		if a.SessionID != sid {
			continue
		}
		if model != nil {
			if err := p.checkModel(*model); err != nil {
				return err
			}
			if len(p.AllowedModels) > 0 {
				if !q.sessionOffers(p, a, *model) {
					return invalid("choose a project model available on this session's worker")
				}
				// Explicitly pinning the current automatic pick also ends rotation.
				a.Failover = nil
			}
			if s.Model != *model {
				s.Limit, s.ResetsAt = "", 0
				s.Thinking = a.Thinking
			}
			s.Model, a.Model = *model, *model
			a.Failover = slices.DeleteFunc(a.Failover, func(candidate string) bool { return candidate == a.Model })
		}
		if thinking != nil {
			a.Thinking = p.thinking(*thinking)
			s.Thinking = a.Thinking
		}
		if err := validateModel(a.Model, a.Thinking); err != nil {
			return err
		}
		q.put("session", sid, s.TaskID, s)
		q.saveAgent(&a)
		if a.AttemptID != "" {
			ctrl := omp.Control{Kind: "model", Thinking: a.Thinking}
			if model != nil || ctrl.Thinking == "" {
				ctrl.Model = s.Model
			}
			q.control(a.AttemptID, ctrl)
		}
		q.log("info", "model.change", s.TaskID, s.Model+" "+a.Thinking)
		return q.err
	}
	return missing("agent")
}

// A standalone review request is conversational. A reviewer assigned
// after a writer instead supplies an independent completion verdict.
func (a planStep) independent(t Task) bool {
	return a.Mode == "review" || (a.Role == "reviewer" && t.Kind != "review")
}

func (q *transaction) follow(sid, text string) error {
	if strings.TrimSpace(text) == "" || len(text) > 64000 {
		return invalid("message must be 1–64000 bytes")
	}
	s := must[Session](q, "session", sid)
	t := must[Task](q, "task", s.TaskID)
	if q.err != nil {
		return q.err
	}
	if t.ArchivedAt != "" {
		return conflict("task is archived; unarchive it first")
	}
	for _, a := range children[planStep](q, "agent", t.ID) {
		if a.SessionID != sid {
			continue
		}
		if a.Mode != "run" || a.independent(t) {
			return conflict("independent review sessions cannot be steered")
		}
		if a.AttemptID != "" && t.Status == Running {
			q.control(a.AttemptID, omp.Control{Kind: "steer", Text: text})
			q.message(sid, "user", text)
			return q.err
		}
		if t.Status == Completed && t.AgentCount == 1 && t.Commit == "" && a.ReadOnly {
			if err := q.checkPolicy(t, must[Project](q, "project", t.ProjectID)); err != nil {
				return err
			}
			a.Prompt = text
			a.Status = Queued
			a.Progress = 0
			a.Tries = 0
			a.Evidence = []string{}
			t.Progress = 0
			t.Result = ""
			t.Prompt = text
			q.saveAgent(&a)
			q.transition(&t, Queued, "")
			return q.err
		}
		return conflict("only running jobs and completed single read-only sessions accept messages")
	}
	return missing("agent")
}
func (q *transaction) answer(d *dialog, approve bool, text string) error {
	if d.Status != "pending" {
		return conflict("dialog no longer active")
	}
	if len(text) > 8192 || approve && len(d.Options) > 0 && !slices.Contains(d.Options, text) {
		return invalid("provide a valid answer")
	}
	r := must[attempt](q, "active", d.AttemptID)
	if q.err != nil {
		return q.err
	}
	if r.TaskID != d.TaskID {
		return errors.New("invalid dialog owner")
	}
	t := must[Task](q, "task", d.TaskID)
	if t.Status != Waiting {
		return conflict("task is not waiting")
	}
	d.Status = "rejected"
	if approve {
		d.Status = "approved"
	}
	d.Answer = redact.Text(text)
	q.put("dialog", d.ID, t.ID, *d)
	q.control(r.ID, omp.Control{Kind: "answer", ID: d.RemoteID, Approved: approve, Text: text})
	q.log("info", "dialog."+d.Status, t.ID, d.ID)
	q.clearWaiting(&t)
	return q.err
}
func (q *transaction) clearWaiting(t *Task) {
	if t.Status != Waiting {
		return
	}
	for _, other := range children[dialog](q, "dialog", t.ID) {
		if other.Status == "pending" {
			return
		}
	}
	q.transition(t, Running, "")
}
