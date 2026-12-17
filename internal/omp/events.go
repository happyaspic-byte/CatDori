package omp

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

var errPromptAborted = errors.New("OMP turn aborted")

func (t *turn) receive(frame rpc.RpcServerFrameVariant) error {
	switch failureSource(frame) {
	case "session-persistence":
		return errSessionPersistence
	case "cost-gate":
		t.costRefused = true
	}
	switch f := frame.(type) {
	case rpc.PromptResultEvent:
		if value(f.ID) != t.requestID {
			return nil
		}
		switch f.Status {
		case rpc.PromptStatusCompleted:
			if !f.AgentInvoked {
				return errors.New("no OMP agent invoked")
			}
			t.yielded, t.settled = true, f.SessionSettled
		case rpc.PromptStatusAborted:
			t.result.Code = "aborted"
			return errPromptAborted
		case rpc.PromptStatusError:
			t.result.Code = "provider"
			if f.Error == nil {
				return errors.New("OMP turn failed")
			}
			t.result.Retryable = f.Error.Retryable
			if f.Error.Code != nil {
				t.result.Code = string(*f.Error.Code)
			} else if f.Error.HTTPStatus != nil {
				t.result.Code = fmt.Sprintf("http_%d", *f.Error.HTTPStatus)
			}
			return fmt.Errorf("OMP %s: %s", t.result.Code, redact.Text(f.Error.Message))
		}
	case rpc.SessionSettledEvent:
		if t.yielded {
			t.settled = true
		}
	case rpc.RpcResponse:
		if !f.Success && value(f.ID) == t.requestID {
			return fmt.Errorf("OMP prompt failed: %s", redact.Text(value(f.Error)))
		}
	case rpc.UnknownNotification:
		if f.Type == "auto_retry_start" && f.Err != nil {
			if retry, ok := decodeRetryStart(f.Raw); ok {
				return t.retryNotice(retry)
			}
		}
		if f.Err != nil || f.Type == "rpc_frame_error" {
			return fmt.Errorf("unsupported OMP RPC frame %q", f.Type)
		}
	case rpc.ExtensionError:
		return fmt.Errorf("OMP extension failed during %s", f.Event)
	case rpc.ExtensionUiRequest:
		return t.dialog(f.Value)
	case rpc.NoticeEvent:
		if f.Level == "error" {
			return t.emit(Event{Kind: "error", Text: redact.Text(f.Message)})
		}
	case rpc.MessageEndEvent:
		return t.message(f, "")
	case rpc.ToolExecutionStartEvent:
		return t.emit(Event{Kind: "tool_start", ID: f.ToolCallID, Tool: f.ToolName})
	case rpc.ToolExecutionUpdateEvent:
		return t.progress(f.ToolCallID, f.ToolName)
	case rpc.ToolStreamUpdateEvent:
		return t.progress(f.ToolCallID, f.ToolName)
	case rpc.ToolExecutionEndEvent:
		status := "completed"
		if value(f.IsError) {
			status = "failed"
		}
		return t.emit(Event{Kind: "tool_end", ID: f.ToolCallID, Tool: f.ToolName, Text: status})
	case rpc.SubagentLifecycleEvent:
		t.followChild(f.Payload)
		return t.emit(Event{Kind: "agent", ID: f.Payload.ID, Agent: f.Payload.Agent, Text: string(f.Payload.Status)})
	case rpc.SubagentEvent:
		if m, ok := f.Payload.Event.Value.(rpc.MessageEndEvent); ok {
			return t.message(m, f.Payload.ID)
		}
	case rpc.AutoRetryEndEvent:
		t.retryFailed = !f.Success
	case rpc.AutoRetryStartEvent:
		return t.retryNotice(f)
	case rpc.RetryFallbackAppliedEvent:
		return t.emit(Event{Kind: "notice", Model: f.To, Text: "OMP fallback from " + f.From})
	case rpc.ThinkingLevelChangedEvent:
		level := value(f.ThinkingLevel)
		if f.Resolved != nil {
			level = rpc.ThinkingLevel(*f.Resolved)
		}
		if level == "" {
			level = "default"
		}
		return t.emit(Event{Kind: "notice", Text: "OMP thinking " + string(level)})
	case rpc.ManualCompactionStartEvent, rpc.AutoCompactionStartEvent:
		return t.emit(Event{Kind: "notice", Text: "OMP context compaction started"})
	case rpc.ManualCompactionEndEvent, rpc.AutoCompactionEndEvent:
		return t.emit(Event{Kind: "notice", Text: "OMP context compaction ended"})
	}
	return nil
}

// OMP 19.7.0 applies jitter to the delay but its Go SDK expects integer
// milliseconds. Round up for display only. OMP owns the retry and its timer.
// Decode the corrected frame with the SDK so all other fields stay checked.
func decodeRetryStart(raw json.RawMessage) (rpc.AutoRetryStartEvent, bool) {
	var event rpc.AutoRetryStartEvent
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return event, false
	}
	var delay *float64
	if json.Unmarshal(fields["delayMs"], &delay) != nil || delay == nil || *delay < 0 || *delay >= 1<<63 {
		return event, false
	}
	fields["delayMs"] = strconv.AppendInt(nil, int64(math.Ceil(*delay)), 10)
	data, err := json.Marshal(fields)
	if err != nil || json.Unmarshal(data, &event) != nil {
		return event, false
	}
	return event, true
}

func (t *turn) retryNotice(f rpc.AutoRetryStartEvent) error {
	return t.emit(Event{Kind: "notice", Text: fmt.Sprintf("OMP retry %d/%d in %d ms", f.Attempt, f.MaxAttempts, f.DelayMs)})
}

func (t *turn) progress(id, tool string) error {
	if time.Since(t.lastUpdate) < time.Second {
		return nil
	}
	t.lastUpdate = time.Now()
	return t.emit(Event{Kind: "tool_update", ID: id, Tool: tool})
}

type messageKey struct{ agent, id string }

// Only message_end is authoritative. get_messages would include the previous
// turn's workflow markers. Scanning text for activation could admit user input.
func (t *turn) message(f rpc.MessageEndEvent, agent string) error {
	switch m := f.Message.Value.(type) {
	case rpc.CustomMessage:
		if agent != "" || m.Display || value(m.ExcludeFromContext) {
			return nil
		}
		switch m.CustomType {
		case "ultrathink-notice", "orchestrate-notice", "jevify-notice":
			return t.proof(strings.TrimSuffix(m.CustomType, "-notice"))
		case "workflow-notice":
			return t.proof("workflowz")
		case "omp-super:directive":
			text := value(m.Content.String)
			for _, name := range []string{"super-plan", "super-run", "super-research", "super-graph"} {
				tag := "omp-" + name + "-pointer"
				if strings.HasPrefix(text, "<"+tag+">") && strings.Contains(text, "</"+tag+">") {
					return t.proof(name)
				}
			}
		}
	case rpc.AssistantMessage:
		if fresh, err := t.meterMessage(f, agent); !fresh || err != nil {
			return err
		}
		model := m.Provider + "/" + m.Model
		var visible strings.Builder
		for _, b := range m.Content {
			if c, ok := b.Value.(rpc.TextContent); ok {
				visible.WriteString(c.Text)
			}
		}
		text := redact.Text(visible.String())
		if agent == "" {
			t.result.Text = text
			if m.StopReason == rpc.StopReasonStop && strings.TrimSpace(text) != "" {
				t.retryFailed = false
			}
		}
		if text != "" {
			return t.emit(Event{Kind: "assistant", ID: value(f.MessageID), Agent: agent, Model: model, Text: text})
		}
	}
	return nil
}

// OMP may already have sent a successful, unsettled prompt_result
// before a background task needs another request. A typed refusal
// can then be the only failure notice for the entire turn.
func failureSource(frame rpc.RpcServerFrameVariant) string {
	var event any = frame
	if sub, child := frame.(rpc.SubagentEvent); child {
		event = sub.Payload.Event.Value
	}
	switch e := event.(type) {
	case rpc.NoticeEvent:
		if e.Level == "error" {
			return value(e.Source)
		}
	case rpc.ManualCompactionEndEvent:
		if !e.Aborted && !value(e.Skipped) && e.Result == nil && compactCostError.MatchString(value(e.ErrorMessage)) {
			return "cost-gate"
		}
	case rpc.AutoCompactionEndEvent:
		if autoCompactRefused(e) {
			return "cost-gate"
		}
	}
	return ""
}

// During shutdown only collect measurements and final failure signals.
// Never project text or respond to a late dialog, workflow or tool event.
func (t *turn) collectPending(frame rpc.RpcServerFrameVariant) error {
	if t.requestID == "" {
		return nil // Startup failed before CatDori submitted this turn.
	}
	if failureSource(frame) == "cost-gate" {
		t.costRefused = true
	}
	switch f := frame.(type) {
	case rpc.ManualCompactionStartEvent, rpc.AutoCompactionStartEvent, rpc.ManualCompactionEndEvent, rpc.AutoCompactionEndEvent:
		if t.journal != nil {
			t.journal.pending = true
		}
	case rpc.AutoRetryEndEvent:
		// A late failure can stop a commit, but a late success cannot
		// reverse a failure without an accepted response.
		t.retryFailed = t.retryFailed || !f.Success
	case rpc.MessageEndEvent:
		_, err := t.meterMessage(f, "")
		return err
	case rpc.SubagentLifecycleEvent:
		t.followChild(f.Payload)
	case rpc.SubagentEvent:
		if m, ok := f.Payload.Event.Value.(rpc.MessageEndEvent); ok {
			_, err := t.meterMessage(m, f.Payload.ID)
			return err
		}
	case rpc.ExtensionUiRequest:
		if n, ok := f.Value.(rpc.NotifyUiRequest); ok {
			o := t.observe(n.Message)
			t.costNotice(o)
			if o.Key == "usage" {
				return t.observedUsage(o)
			}
		}
	}
	return nil
}

func (t *turn) meterMessage(f rpc.MessageEndEvent, agent string) (bool, error) {
	m, ok := f.Message.Value.(rpc.AssistantMessage)
	if !ok {
		return false, nil
	}
	if id := value(f.MessageID); id != "" {
		if t.messages == nil {
			t.messages = make(map[messageKey]struct{})
		}
		key := messageKey{agent, id}
		if _, exists := t.messages[key]; exists {
			return false, nil
		}
		t.messages[key] = struct{}{}
	}
	if agent == "" {
		t.mainMetered = true
	}
	return true, t.addUsage(m.Provider+"/"+m.Model, agent, usage(m.Usage))
}

func (t *turn) proof(name string) error {
	if slices.Contains(t.result.Workflows, name) {
		return nil
	}
	t.result.Workflows = append(t.result.Workflows, name)
	return t.emit(Event{Kind: "workflow", Workflow: name})
}

func usage(raw rpc.Usage) Usage {
	missing := value(raw.TokensMissing) || raw.TotalTokens <= 0
	return Usage{Input: raw.Input, Output: raw.Output, CacheRead: raw.CacheRead, CacheWrite: raw.CacheWrite,
		Total: raw.TotalTokens, Reasoning: value(raw.ReasoningTokens), TokensMissing: missing,
		CostUSD: raw.Cost.Total, CostKnown: raw.Cost.Total > 0 && !missing}
}

func (t *turn) addUsage(model, agent string, delta Usage) error {
	if err := t.result.Usage.Add(delta); err != nil {
		return err
	}
	var err error
	if t.emit != nil {
		record := delta
		err = t.emit(Event{Kind: "usage", Model: model, Agent: agent, Usage: &record})
		if err == nil {
			return nil
		}
	}
	// Keep the terminal receipt bounded. If attribution is incomplete,
	// the hub can still reconcile the full aggregate against its journal.
	if len(t.result.Unstreamed) < 256 && len(model) <= 512 {
		t.result.Unstreamed = append(t.result.Unstreamed, ModelUsage{Model: model, Usage: delta})
	}
	return err
}

// Add accumulates one attempt in stream order. The worker and hub use
// identical arithmetic to reconcile an interrupted final event.
func (u *Usage) Add(delta Usage) error {
	// Apply the same fallback on both sides of the journal. If a provider
	// omitted a total, retain its components and the uncertainty flag.
	if delta.Total == 0 {
		for _, n := range []int64{delta.Input, delta.Output, delta.CacheRead, delta.CacheWrite} {
			if n < 0 || n > math.MaxInt64-delta.Total {
				return errors.New("invalid OMP token usage")
			}
			delta.Total += n
		}
	}
	for _, pair := range [][2]int64{
		{u.Input, delta.Input}, {u.Output, delta.Output}, {u.CacheRead, delta.CacheRead},
		{u.CacheWrite, delta.CacheWrite}, {u.Total, delta.Total}, {u.Reasoning, delta.Reasoning},
	} {
		if pair[1] < 0 || pair[0] > math.MaxInt64-pair[1] {
			return errors.New("invalid OMP token usage")
		}
	}
	if delta.CostUSD < 0 || math.IsInf(u.CostUSD+delta.CostUSD, 0) || math.IsNaN(delta.CostUSD) {
		return errors.New("invalid OMP cost")
	}
	first := u.Total == 0 && !u.TokensMissing && u.CostUSD == 0
	u.Input += delta.Input
	u.Output += delta.Output
	u.CacheRead += delta.CacheRead
	u.CacheWrite += delta.CacheWrite
	u.Total += delta.Total
	u.Reasoning += delta.Reasoning
	u.TokensMissing = u.TokensMissing || delta.TokensMissing
	u.CostUSD += delta.CostUSD
	u.CostKnown = (first || u.CostKnown) && delta.CostKnown
	return nil
}

// The OMP stats window can shrink on compaction. Do not subtract streamed
// costs or re-bill a resumed session. Supplement only the active-window
// increase not already attributed to a visible main or subagent message.
func (t *turn) reconcileUsage(before, after rpc.SessionStats) error {
	if before.SessionID != after.SessionID {
		return errors.New("OMP statistics session mismatch")
	}
	b, a, u := before.Tokens, after.Tokens, t.result.Usage
	missing := value(after.TokensMissingCalls) > value(before.TokensMissingCalls) && !u.TokensMissing
	delta := Usage{
		Input: max(0, a.Input-b.Input-u.Input), Output: max(0, a.Output-b.Output-u.Output),
		CacheRead: max(0, a.CacheRead-b.CacheRead-u.CacheRead), CacheWrite: max(0, a.CacheWrite-b.CacheWrite-u.CacheWrite),
		Total: max(0, a.Total-b.Total-u.Total), Reasoning: max(0, a.Reasoning-b.Reasoning-u.Reasoning),
		CostUSD: max(0, after.Cost-before.Cost-u.CostUSD), TokensMissing: missing,
	}
	if delta.Total == 0 && delta.CostUSD < 1e-12 && !missing {
		return nil
	}
	delta.CostKnown = delta.CostUSD > 0 && !missing
	return t.addUsage("", "", delta)
}
