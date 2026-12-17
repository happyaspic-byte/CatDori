package omp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
	"github.com/google/uuid"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/routing"
)

// Run supervises a single turn until OMP reports session quiescence. Cancel
// ctx to interrupt the model and withdraw queued steering. A nil inbox means
// that no approvals can be answered and all dialogs are explicitly canceled.
func Run(ctx context.Context, r Request, emit func(Event) error, inbox <-chan Control) (result Result, err error) {
	cmd, err := prompt(r)
	if err != nil {
		return result, err
	}
	if _, err = Version(ctx, r.Executable); err != nil {
		return result, err
	}
	p, err := launch(ctx, r, false)
	if err != nil {
		if r.RequireHistory {
			return result, fmt.Errorf("open OMP session history: %w", err)
		}
		return result, err
	}
	// In the exceptional case of a peer that won't read stdin, cancellation
	// must interrupt writes too. Allow the normal abort and EOF path first.
	go func() {
		select {
		case <-p.done:
			return
		case <-ctx.Done():
		}
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			p.kill()
		}
	}()
	t := turn{runtime: p, allowedModels: r.AllowedModels, inbox: inbox, dialogs: make(map[string]dialog)}
	t.emit = func(event Event) error {
		// A read can finish after cancellation. Keep metering any
		// completed batch without sending late events to the operator.
		if err := ctx.Err(); err != nil || emit == nil {
			return err
		}
		return emit(event)
	}
	defer func() {
		// The SDK keeps unread frames available after Close. Do not call
		// the operator's callback again after cancellation or a log error.
		t.emit = nil
		shutdownErr := p.shutdown(err != nil, t.collectPending)
		if e := t.finishJournal(r, err != nil || shutdownErr != nil); e != nil {
			err = errors.Join(err, e)
		}
		result, err = t.outcome(err, shutdownErr)
	}()
	err = t.run(ctx, r, cmd)
	if ctx.Err() != nil && !errors.Is(err, errSessionPersistence) {
		err = ctx.Err()
	}
	return result, err
}

func (t *turn) outcome(err, shutdownErr error) (Result, error) {
	// A scoped extension refusal uses ctx.abort(). Keep cancellations from
	// the caller and any unrelated storage or provider error intact.
	if t.costUnconfirmed && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.result.Code, t.result.Retryable = CostUnconfirmedCode, false
		err = errors.Join(errors.New("OMP did not confirm task label costs. Check provider usage and workspace before retrying"), err)
	} else if t.costRefused && (err == nil || err == errPromptAborted) {
		t.result.Code, t.result.Retryable = "cost_cap", false
		err = errors.New("OMP cost limit prevented a model request. Check the budget and workspace before retrying")
	}
	// The last assistant message can have stopReason=stop even when OMP
	// exhausted empty-output retries. Its completed prompt_result alone
	// cannot authorize a worker commit. Keep explicit provider errors intact.
	if err == nil && t.retryFailed {
		t.result.Code, t.result.Retryable = RetryExhaustedCode, false
		err = errors.New("OMP retries ended without a successful response. Inspect the session and workspace before retrying")
	}
	if t.journal != nil && t.journal.pending && !t.result.Usage.TokensMissing {
		// No trustworthy final boundary for this compaction. Retain
		// measured amounts while marking the final cost incomplete.
		if e := t.addUsage("", "", Usage{TokensMissing: true}); e != nil {
			err = errors.Join(err, e)
		}
	}
	if t.window != nil {
		// Only supplement what is still missing after the final frames.
		if e := t.reconcileUsage(t.window.before, t.window.after); e != nil {
			err = errors.Join(err, e)
		}
	}
	err = t.result.finish(err, shutdownErr)
	// A lost lease or a still-pending label can hide charges from both
	// the final journal and the RPC window. Preserve measured charges.
	// With no measurements the hub uses its ready event.
	u := t.result.Usage
	if (t.result.HistoryUncertain() || t.costUnconfirmed) && !u.TokensMissing && (u.Total > 0 || u.CostUSD > 0) {
		if e := t.addUsage("", "", Usage{TokensMissing: true}); e != nil {
			err = errors.Join(err, e)
		}
	}
	return t.result, err
}

func (r *Result) finish(err, shutdownErr error) error {
	if shutdownErr != nil {
		err = errors.Join(err, fmt.Errorf("OMP shutdown: %w", shutdownErr))
	}
	// A late storage error takes precedence over provider retry advice.
	// Keep all measured usage even if OMP could not save the transcript.
	switch {
	case errors.Is(err, errSessionPersistence):
		r.Code, r.Retryable = SessionPersistenceCode, false
	case shutdownErr != nil:
		r.Code, r.Retryable = SessionShutdownCode, false
	}
	return err
}

func prompt(r Request) (rpc.PromptCommand, error) {
	var cmd rpc.PromptCommand
	if !filepath.IsAbs(r.Dir) || !filepath.IsAbs(r.SessionDir) || r.SessionID == "" {
		return cmd, errors.New("OMP requires absolute workspace and session directories and a session ID")
	}
	if r.SuperkitPath != "" && !filepath.IsAbs(r.SuperkitPath) {
		return cmd, errors.New("expected an absolute Superkit path")
	}
	if r.MaxAgents < 0 || math.IsNaN(r.MaxCost) || math.IsInf(r.MaxCost, 0) || r.MaxCost < 0 ||
		math.IsNaN(r.TurnBudget) || math.IsInf(r.TurnBudget, 0) || r.TurnBudget < 0 {
		return cmd, errors.New("invalid OMP resource limits")
	}
	switch r.ApprovalMode {
	case "", "write", "always-ask":
	default:
		return cmd, errors.New("invalid OMP approval mode")
	}
	if !validModel(r.Model) || !validThinking(r.Thinking) {
		return cmd, errors.New("invalid OMP model or thinking selector")
	}
	if len(r.AllowedModels) > 0 && (!slices.Contains(r.AllowedModels, r.Model) ||
		slices.ContainsFunc(r.AllowedModels, func(id string) bool { return !ExactModelID(id) })) {
		return cmd, errors.New("expected an exact model within the project model list")
	}
	if r.Workflow != "" && r.Workflow != "none" {
		if !slices.Contains(routing.Workflows(), r.Workflow) {
			return cmd, errors.New("unsupported OMP workflow")
		}
		if r.ReadOnly && r.Workflow != "ultrathink" {
			return cmd, errors.New("workflow requires capabilities disabled in read-only mode")
		}
	}
	if !ordinaryInput(r.Prompt) {
		return cmd, errors.New("expected an OMP task prompt, not a slash or shell command")
	}
	cmd.Message = r.Prompt
	size := len(r.Prompt)
	for _, im := range r.Images {
		size += len(im.Data)
		if size > maxInputBytes {
			return cmd, errors.New("OMP prompt and images exceed RPC input limit")
		}
		raw, err := base64.StdEncoding.DecodeString(im.Data)
		if err != nil || !slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, im.MimeType) || http.DetectContentType(raw) != im.MimeType {
			return cmd, errors.New("invalid OMP image attachment")
		}
		cmd.Images = append(cmd.Images, rpc.ImageContent{Data: im.Data, MimeType: im.MimeType})
	}
	data, err := rpc.EncodeCommand(strings.Repeat("0", 36), "prompt", cmd)
	if err != nil || len(data) > maxInputBytes {
		return cmd, errors.New("OMP prompt exceeds RPC input limit")
	}
	return cmd, nil
}

const maxInputBytes = 1<<20 - 1

func ordinaryInput(text string) bool {
	input := strings.TrimSpace(text)
	return input != "" && len(text) <= maxInputBytes && !strings.HasPrefix(input, "/") && !strings.HasPrefix(input, "!")
}

// ExactModelID excludes role aliases, lists and OMP scope patterns. Router
// model IDs may contain additional slashes (e.g. gateway/vendor/model).
func ExactModelID(model string) bool {
	provider, id, ok := strings.Cut(model, "/")
	return ok && provider != "" && id != "" && len(model) <= 256 && validModel(model) &&
		!strings.HasPrefix(provider, "@") && !strings.ContainsAny(model, "*?[],\\") &&
		!strings.Contains(model, "//") && !strings.HasSuffix(model, "/")
}

func validModel(model string) bool {
	return !strings.HasPrefix(model, "-") && !strings.ContainsAny(model, " \t\r\n\x00") && len(model) <= 512
}

func validThinking(level string) bool {
	switch level {
	case "", "off", "auto", "inherit", "minimal", "low", "medium", "high", "xhigh", "max", "persistent":
		return true
	}
	return false
}

type usageWindow struct {
	before, after rpc.SessionStats
}

type turn struct {
	*runtime
	allowedModels                  []string
	emit                           func(Event) error
	inbox                          <-chan Control
	dialogs                        map[string]dialog
	messages                       map[messageKey]struct{}
	charges                        map[chargeKey]struct{}
	children                       *childJournals
	mainMetered                    bool
	window                         *usageWindow
	journal                        *compactionCursor
	requestID                      string
	result                         Result
	lastUpdate                     time.Time
	acknowledged, yielded, settled bool
	compactRequested, retryFailed  bool
	costRefused, costUnconfirmed   bool
}

// OMP owns the transcript. Verify the selected file's identity and
// append access without writing any bytes to it. Read-only reviews run
// without extensions, so a new journal may not exist until OMP replies.
func sessionStorageReady(r Request, s State) bool {
	if !ownSession(r, s) {
		return false
	}
	root, err := os.OpenRoot(r.SessionDir)
	if err != nil {
		return false
	}
	defer root.Close()
	name := filepath.Base(s.SessionFile)
	info, err := root.Lstat(name)
	if os.IsNotExist(err) && r.ReadOnly && !r.RequireHistory {
		// Probe creation with a unique empty file outside OMP's *.jsonl set.
		probe := ".catdori-" + uuid.NewString()
		f, err := root.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return false
		}
		return errors.Join(f.Close(), root.Remove(probe)) == nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := root.OpenFile(name, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	return err == nil && os.SameFile(info, st) && sessionHeader(f).ID == s.SessionID
}

func (t *turn) run(ctx context.Context, r Request, cmd rpc.PromptCommand) error {
	state, tools, err := t.startup(ctx)
	if err != nil {
		return err
	}
	if state.SessionID != sessionID(r.SessionID) {
		return errors.New("OMP opened a different session")
	}
	if err := t.seed.confirm(ctx, r, projectState(state), t.sessionCost); err != nil {
		return err
	}
	// A saved session can contain just a header. Count the restored native
	// context, which can include a compaction summary instead of raw turns.
	if r.RequireHistory && (value(state.SessionFile) == "" || state.MessageCount <= 0) {
		return errors.New("OMP session history is empty. Restore the original session before retrying")
	}
	if !state.IsSettled {
		return errors.New("OMP session still has work in flight")
	}
	if state.Model == nil {
		return ErrNoModel
	}
	if !sessionStorageReady(r, projectState(state)) {
		return errSessionPersistence
	}
	actual := state.Model.Provider + "/" + state.Model.ID
	if strings.Contains(r.Model, "/") && actual != r.Model {
		return fmt.Errorf("OMP selected %s instead of the requested model", actual)
	}
	for _, tool := range routing.Requirements(r.Workflow) {
		if !slices.Contains(tools, tool) {
			return fmt.Errorf("%s requires active OMP tool %s", r.Workflow, tool)
		}
	}
	if routing.NeedsSuperkit(r.Workflow) {
		commands, err := t.GetAvailableCommands(ctx)
		if err != nil {
			return err
		}
		if !supportsSuperkit(commands) {
			return errors.New("requested workflow requires a loaded Superkit extension")
		}
		if r.Workflow == "superstack" && !t.superstack {
			return errors.New("Superstack skill missing, configure the Superkit release directory")
		}
	}
	if _, err = t.SetEventFilter(ctx, rpc.SetEventFilterCommand{Events: []string{
		"message_end", "tool_execution_start", "tool_execution_end", "tool_execution_update", "tool_stream_update",
		"auto_retry_start", "auto_retry_end", "retry_fallback_applied", "model_changed", "thinking_level_changed", "notice",
		"auto_compaction_start", "auto_compaction_end", "manual_compaction_start", "manual_compaction_end",
	}}); err != nil {
		return err
	}
	if _, err = t.SetSubagentSubscription(ctx, rpc.SetSubagentSubscriptionCommand{Level: rpc.SubagentSubscriptionLevelEvents}); err != nil {
		return err
	}
	if r.Thinking != "" {
		if err = t.setModel(ctx, "", r.Thinking); err != nil {
			return err
		}
	}
	t.beginJournal(ctx, r, state)
	before, err := t.GetSessionStats(ctx)
	if err != nil {
		return err
	}
	if err = t.snapshot(ctx, "ready"); err != nil {
		return err
	}
	if r.Thinking == "persistent" && t.result.State.Thinking != "persistent" {
		if err = t.emit(Event{Kind: "notice", Text: "OMP did not activate native Persistent on this model. The project goal and verification instructions still apply."}); err != nil {
			return err
		}
	}
	if t.maxCost > 0 {
		notice := "OMP cost limit active. Using fixed effort and mechanical stop detection. Automatic prewalk, task splitting, judged rules and automatic memory recall are disabled."
		if !r.ReadOnly {
			notice += " OMP model fallback is off for this turn. Hub retry policy still applies."
		}
		if err = t.emit(Event{Kind: "notice", Text: notice}); err != nil {
			return err
		}
	}
	if !r.ReadOnly {
		t.children = childBaseline(r, t.result.State)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Acknowledgement can arrive after an extension dialog, or even after
	// prompt_result. The SDK's PromptAndWait retains every event. Consume
	// Frames instead so multi-hour runs do not retain a second transcript.
	t.requestID = uuid.NewString()
	ack := make(chan error, 1)
	go func() {
		response, err := t.Prompt(rpc.WithRequestID(ctx, t.requestID), cmd)
		if err == nil && response.AgentInvoked != nil && !*response.AgentInvoked {
			err = errors.New("OMP handled the prompt locally without starting an agent")
		}
		ack <- err
	}()
	if err = t.wait(ctx, ack); err != nil {
		return err
	}
	if err = t.snapshot(ctx, "state"); err != nil {
		return err
	}
	if !t.result.State.Settled {
		return errors.New("OMP is still busy after session_settled")
	}
	after, err := t.GetSessionStats(ctx)
	if err != nil {
		return err
	}
	t.window = &usageWindow{before, after}
	return routing.ValidateProof(r.Workflow, t.result.Workflows)
}

func (t *turn) wait(ctx context.Context, ack <-chan error) error {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	var compact chan error
	var awaitingEnd <-chan time.Time
	var compactEnd bool
	for {
		if awaitingEnd != nil && compactEnd {
			return t.emit(Event{Kind: "notice", Text: "OMP compact committed"})
		}
		if t.acknowledged && t.yielded && t.settled && compact == nil {
			if !t.compactRequested {
				return nil
			}
			// The native gate can miss an already billed task label.
			// Do not send a queued compact after a refusal or after the
			// observed charges have exhausted this turn's allowance.
			if t.costUnconfirmed {
				return t.emit(Event{Kind: "error", Text: "OMP task label cost unconfirmed before manual compaction"})
			}
			if t.costRefused || t.exhausted(t.result.Usage.CostUSD) {
				t.costRefused = true
				return t.emit(Event{Kind: "error", Text: "OMP cost limit reached before manual compaction"})
			}
			// Manual OMP compaction interrupts a live turn. Wait until all
			// async tasks settle, then keep servicing hooks during compact.
			compact = make(chan error, 1)
			go func() {
				_, err := t.Call(ctx, "compact", rpc.CompactCommand{}, 5*time.Minute)
				compact <- err
			}()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-ack:
			if err != nil {
				return err
			}
			t.acknowledged = true
		case err := <-compact:
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if compactRefused(err) {
					t.costRefused = true
				}
				return t.emit(Event{Kind: "error", Text: redact.Text("OMP compact failed: " + err.Error())})
			}
			// The SDK can deliver the command response before earlier queued
			// events. Drain through manual_compaction_end for usage records.
			awaitingEnd = time.After(5 * time.Second)
		case <-awaitingEnd:
			return errors.New("missing OMP manual_compaction_end event")
		case <-tick.C:
			if err := t.snapshot(ctx, "state"); err != nil {
				return err
			}
		case control, ok := <-t.inbox:
			if !ok {
				t.inbox = nil
				for id := range t.dialogs {
					if err := t.respond(Control{ID: id}); err != nil {
						return err
					}
				}
				continue
			}
			if err := t.control(ctx, control); err != nil {
				return err
			}
		case frame, ok := <-t.Frames():
			if !ok {
				return t.Err()
			}
			if err := t.trackCompaction(ctx, frame.Value); err != nil {
				return err
			}
			if err := t.receive(frame.Value); err != nil {
				return err
			}
			if _, changed := frame.Value.(rpc.ModelChangedEvent); changed {
				if err := t.snapshot(ctx, "state"); err != nil {
					return err
				}
			}
			if _, end := frame.Value.(rpc.ManualCompactionEndEvent); end && compact != nil {
				compactEnd = true
			}
		}
	}
}

func (t *turn) snapshot(ctx context.Context, kind string) error {
	s, err := t.GetState(ctx)
	if err != nil {
		return err
	}
	// OMP 19.7.0 bills its auto classifier ahead of before_agent_start
	// without consulting or charging the session cost gate. Pin OMP's own
	// effective level before the prompt and after a live model switch.
	// Inspect the actual session to cover profile defaults and resumes.
	if t.maxCost > 0 && value(s.ConfiguredThinkingLevel) == rpc.ConfiguredThinkingLevelAuto {
		level := string(value(s.ThinkingLevel))
		if level == "" {
			level = "off"
		}
		if err := t.setModel(ctx, "", level); err != nil {
			return err
		}
		pinned, err := t.GetState(ctx)
		if err != nil {
			return err
		}
		if pinned.SessionID != s.SessionID || value(pinned.ConfiguredThinkingLevel) == rpc.ConfiguredThinkingLevelAuto {
			return errors.New("could not disable OMP auto thinking under a cost limit")
		}
		s = pinned
		if err := t.emit(Event{Kind: "notice", Text: "OMP cost limit active. Skipped billed auto thinking and selected " + level}); err != nil {
			return err
		}
	}
	next := projectState(s)
	if len(t.allowedModels) > 0 && !slices.Contains(t.allowedModels, next.Model) {
		return errors.New("OMP selected a model outside the project list")
	}
	if t.result.State.SessionID != "" && t.result.State.SessionID != s.SessionID {
		return errors.New("OMP session changed during the turn")
	}
	t.result.State = next
	return t.emit(Event{Kind: kind, PID: t.pid, Model: next.Model, State: &next})
}

// Validate performs the same syntactic checks at dispatch and at runtime.
// The live OMP session owns model availability and pending dialog identities.
func (c Control) Validate() error {
	switch c.Kind {
	case "state", "compact", "cancel":
	case "answer":
		if strings.TrimSpace(c.ID) == "" {
			return errors.New("answer requires dialog ID")
		}
		if len(c.Text) > 64<<10 {
			return errors.New("dialog answer exceeds 64 KiB")
		}
	case "model":
		if !validThinking(c.Thinking) || !validModel(c.Model) {
			return errors.New("invalid model or thinking selector")
		}
		if c.Model == "" && c.Thinking == "" {
			return errors.New("missing model or thinking selector")
		}
		if c.Model != "" {
			provider, id, ok := strings.Cut(c.Model, "/")
			if !ok || provider == "" || id == "" || strings.HasPrefix(provider, "@") {
				return errors.New("live OMP model changes require provider/id")
			}
		}
	case "steer":
		if !ordinaryInput(c.Text) {
			return errors.New("invalid steering message")
		}
	default:
		return errors.New("unsupported control")
	}
	return nil
}

func (t *turn) control(ctx context.Context, c Control) error {
	if err := c.Validate(); err != nil {
		return t.emit(Event{Kind: "error", Text: "OMP control rejected: " + err.Error()})
	}
	var err error
	switch c.Kind {
	case "cancel":
		return context.Canceled
	case "answer":
		return t.respond(c)
	case "state":
		return t.snapshot(ctx, "state")
	case "model":
		err = t.setModel(ctx, c.Model, c.Thinking)
	case "steer":
		err = t.Steer(ctx, rpc.SteerCommand{Message: c.Text})
	case "compact":
		// Native OMP may choose a different model for the summary. RPC
		// currently offers no way to pin its target to the project list.
		if len(t.allowedModels) > 0 {
			return t.emit(Event{Kind: "error", Text: "OMP compaction cannot guarantee the project model list"})
		}
		if !t.compactRequested {
			t.compactRequested = true
			return t.emit(Event{Kind: "notice", Text: "OMP compact queued for end of turn"})
		}
		return nil
	}
	if err != nil {
		return t.emit(Event{Kind: "error", Text: redact.Text("OMP control rejected: " + err.Error())})
	}
	if err := t.snapshot(ctx, "state"); err != nil {
		return err
	}
	if c.Thinking == "persistent" && t.result.State.Thinking != "persistent" {
		return t.emit(Event{Kind: "notice", Text: "OMP did not activate native Persistent. Goal and verification instructions apply on the next dispatch."})
	}
	return nil
}

func (t *turn) setModel(ctx context.Context, model, thinking string) error {
	if model != "" {
		if len(t.allowedModels) > 0 && !slices.Contains(t.allowedModels, model) {
			return errors.New("model not allowed for this project")
		}
		provider, id, _ := strings.Cut(model, "/")
		cmd := rpc.SetModelCommand{Provider: provider, ModelID: id}
		if thinking != "" {
			cmd.ThinkingLevel = rpc.Ptr(rpc.ConfiguredThinkingLevel(thinking))
		}
		_, err := t.SetModel(ctx, cmd)
		return err
	}
	return t.SetThinkingLevel(ctx, rpc.SetThinkingLevelCommand{Level: rpc.ConfiguredThinkingLevel(thinking)})
}
