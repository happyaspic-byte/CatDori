package omp

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
)

func TestProofIsolation(t *testing.T) {
	tr, events := collectingTurn()
	message := func(role rpc.AgentMessageVariant, agent string) {
		t.Helper()
		if err := tr.message(rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: role}}, agent); err != nil {
			t.Fatal(err)
		}
	}
	marker := rpc.CustomMessage{CustomType: "workflow-notice"}
	message(marker, "child")
	message(rpc.CustomMessage{CustomType: "workflow-notice", Display: true}, "")
	message(rpc.CustomMessage{CustomType: "workflow-notice", ExcludeFromContext: rpc.Ptr(true)}, "")
	message(rpc.CustomMessage{CustomType: "omp-super:directive", Content: rpc.MessageContent{String: rpc.Ptr("unsupported")}}, "")
	const body = `{"key":"super","value":true}`
	for _, spoof := range []string{body, "catdori:other:" + body, "catdori:fixture:" + `{"key":"super","value":false}`, "catdori:fixture:bad"} {
		if err := tr.dialog(rpc.NotifyUiRequest{Message: spoof}); err != nil {
			t.Fatal(err)
		}
	}
	if len(*events) != 0 {
		t.Fatal("unexpected evidence from a different agent or malformed marker")
	}
	message(marker, "")
	message(marker, "")
	message(rpc.CustomMessage{CustomType: "omp-super:directive",
		Content: rpc.MessageContent{String: rpc.Ptr("<omp-super-plan-pointer>ok</omp-super-plan-pointer>")},
	}, "")
	if err := tr.dialog(rpc.NotifyUiRequest{Message: tr.prefix + body}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tr.result.Workflows, []string{"workflowz", "super-plan", "super"}) || len(*events) != 3 {
		t.Fatalf("proofs %#v", tr.result.Workflows)
	}
}

func TestAssistantProjection(t *testing.T) {
	tr, events := collectingTurn()
	m := rpc.AssistantMessage{Provider: "p", Model: "m", Content: []rpc.AssistantContent{
		{Value: rpc.ThinkingContent{Thinking: "hidden trace"}},
		{Value: rpc.TextContent{Text: "visible workflowz"}},
		{Value: rpc.TextContent{Text: " api_key=sensitive"}},
	}, Usage: rpc.Usage{Input: 10, Output: 5, TotalTokens: 15, ReasoningTokens: rpc.Ptr(int64(4)), Cost: rpc.UsageCost{Total: 0.002}}}
	f := rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: m}, MessageID: rpc.Ptr("a")}
	for _, agent := range []string{"", "", "child"} {
		if err := tr.message(f, agent); err != nil {
			t.Fatal(err)
		}
	}
	if len(*events) != 4 || len(tr.result.Workflows) != 0 ||
		tr.result.Text != "visible workflowz api_key=[redacted]" || tr.result.Usage.Total != 30 ||
		tr.result.Usage.Reasoning != 8 || !tr.result.Usage.CostKnown {
		t.Fatalf("unexpected accepted events %#v", tr.result)
	}
	data, err := json.Marshal(*events)
	if err != nil || strings.Contains(string(data), "hidden trace") || strings.Contains(string(data), "sensitive") {
		t.Fatal("leaked message internals")
	}
	tr.emit = func(Event) error { return errors.New("storage stopped") }
	if err := tr.receive(rpc.ToolExecutionStartEvent{}); err == nil {
		t.Fatal("lost callback error")
	}
}

func TestUsageWindow(t *testing.T) {
	tr, events := collectingTurn()
	u := usage(rpc.Usage{Input: 10, Output: 2, TotalTokens: 12, Cost: rpc.UsageCost{Total: 0.01}})
	if err := tr.addUsage("p/m", "", u); err != nil {
		t.Fatal(err)
	}
	before := rpc.SessionStats{SessionID: "s", Tokens: rpc.TokenUsage{Input: 200, Output: 40, Total: 240}, Cost: 0.20}
	after := rpc.SessionStats{SessionID: "s", Tokens: rpc.TokenUsage{Input: 210, Output: 42, Total: 252}, Cost: 0.21}
	if err := tr.reconcileUsage(before, after); err != nil || len(*events) != 1 {
		t.Fatalf("counted prior session again: %v", err)
	}
	if err := tr.reconcileUsage(after, before); err != nil || len(*events) != 1 {
		t.Fatalf("negative adjustment after compaction: %v", err)
	}
	after.Tokens.Total += 5
	after.Tokens.Output += 5
	after.Cost += 0.005
	if err := tr.reconcileUsage(before, after); err != nil || len(*events) != 2 ||
		tr.result.Usage.Total != 17 || tr.result.Usage.Output != 7 || math.Abs(tr.result.Usage.CostUSD-0.015) > 1e-12 {
		t.Fatalf("usage gap: %#v %v", tr.result.Usage, err)
	}
	after.SessionID = "other"
	if err := tr.reconcileUsage(before, after); err == nil {
		t.Fatal("accepted a different session")
	}
	if err := tr.addUsage("p/m", "", usage(rpc.Usage{TokensMissing: rpc.Ptr(true)})); err != nil || tr.result.Usage.CostKnown || !tr.result.Usage.TokensMissing {
		t.Fatalf("missing token handling: %#v %v", tr.result.Usage, err)
	}
	partial := usage(rpc.Usage{Input: 2, Output: 1, CacheRead: 3, CacheWrite: 2, Cost: rpc.UsageCost{Total: 0.1}})
	var aggregate Usage
	if err := aggregate.Add(partial); err != nil || aggregate.Total != 8 || !aggregate.TokensMissing || aggregate.CostKnown {
		t.Fatal("expected partial tokens to be retained with unknown cost")
	}
	if err := aggregate.Add(usage(rpc.Usage{Input: math.MaxInt64, Output: 1})); err == nil || aggregate.Total != 8 {
		t.Fatal("accepted overflowing usage without a total")
	}
	if usage(rpc.Usage{Input: 1, TotalTokens: 1}).CostKnown {
		t.Fatal("zero price treated as free")
	}
	for _, invalid := range []Usage{{Total: math.MaxInt64}, {Input: -1}, {CostUSD: math.Inf(1)}, {CostUSD: -1}} {
		if err := tr.addUsage("m", "", invalid); err == nil {
			t.Fatal("accepted invalid usage")
		}
	}
}

func TestPromptCompletion(t *testing.T) {
	tr, _ := collectingTurn()
	p := rpc.PromptResultEvent{ID: rpc.Ptr("other"), Status: rpc.PromptStatusCompleted, AgentInvoked: true, SessionSettled: true}
	if err := tr.receive(p); err != nil || tr.yielded {
		t.Fatal("accepted unrelated completion")
	}
	p.ID = &tr.requestID
	p.SessionSettled = false
	if err := tr.receive(p); err != nil || !tr.yielded || tr.settled {
		t.Fatal("accepted unfinished asynchronous tasks")
	}
	if err := tr.receive(rpc.SessionSettledEvent{}); err != nil || !tr.settled {
		t.Fatal("missed session settle")
	}
	p.Status = rpc.PromptStatusError
	p.Error = &rpc.PromptError{Retryable: true, Message: "token=private", HTTPStatus: rpc.Ptr(int64(429))}
	if err := tr.receive(p); err == nil || strings.Contains(err.Error(), "private") || !tr.result.Retryable || tr.result.Code != "http_429" {
		t.Fatalf("provider failure: %v %#v", err, tr.result)
	}
	p.Error = &rpc.PromptError{Code: rpc.Ptr(rpc.PromptErrorCode("cost_cap"))}
	if err := tr.receive(p); err == nil || tr.result.Retryable || tr.result.Code != "cost_cap" {
		t.Fatal("lost session cost cap")
	}
	notice := rpc.NoticeEvent{Source: rpc.Ptr("session-persistence"), Level: "error", Message: "private diagnostic"}
	if err := tr.receive(notice); !errors.Is(err, errSessionPersistence) || strings.Contains(err.Error(), "private") {
		t.Fatalf("persistence diagnostic: %v", err)
	}
}

// Live and pending frames share a per-agent identity. Late content cannot
// change the transcript, dialogs, or evidence for a requested workflow.
func TestCollectUsageOnShutdown(t *testing.T) {
	tr, events := collectingTurn()
	m := rpc.AssistantMessage{Provider: "p", Model: "m", Usage: rpc.Usage{
		Input: 10, Output: 5, TotalTokens: 15, Cost: rpc.UsageCost{Total: 0.01},
	}}
	first := rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: m}, MessageID: rpc.Ptr("same")}
	tr.requestID = ""
	if err := tr.collectPending(first); err != nil || len(*events) != 0 || tr.result.Usage.Total != 0 {
		t.Fatal("charged an event before the prompt")
	}
	tr.requestID = "request"
	if err := tr.receive(first); err != nil {
		t.Fatal(err)
	}
	tr.emit = nil
	child := rpc.SubagentEvent{Payload: rpc.SubagentEventPayload{ID: "sub", Event: rpc.RpcAgentEvent{Value: first}}}
	m.Content = []rpc.AssistantContent{{Value: rpc.TextContent{Text: "ignored"}}}
	late := rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: m}, MessageID: rpc.Ptr("late")}
	anonymous := rpc.MessageEndEvent{Message: late.Message}
	notify := func(body string) rpc.ExtensionUiRequest {
		return rpc.ExtensionUiRequest{Value: rpc.NotifyUiRequest{Message: body}}
	}
	const compact = `{"key":"usage","value":{"id":"summary","model":"p/compact","usage":{"input":2,"output":1,"totalTokens":3,"cost":{"total":0.005}}}}`
	for _, frame := range []rpc.RpcServerFrameVariant{
		first, child, child, late, late, anonymous, anonymous, notify("catdori:other:" + compact), notify(tr.prefix + compact),
		notify(tr.prefix + `{"key":"super","value":true}`), rpc.ToolExecutionEndEvent{},
		rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: rpc.CustomMessage{CustomType: "workflow-notice"}}},
		rpc.ExtensionUiRequest{Value: rpc.ConfirmUiRequest{}},
	} {
		if err := tr.collectPending(frame); err != nil {
			t.Fatal(err)
		}
	}
	if len(*events) != 1 || len(tr.dialogs) != 0 || tr.result.Text != "" || len(tr.result.Workflows) != 0 {
		t.Fatalf("accepted non-metering input during shutdown %#v", tr.result)
	}
	u, tail := tr.result.Usage, tr.result.Unstreamed
	if u.Total != 78 || math.Abs(u.CostUSD-0.055) > 1e-12 || !u.CostKnown || len(tail) != 5 ||
		tail[0].Model != "p/m" || tail[4].Model != "p/compact" || tail[4].Usage.Total != 3 {
		t.Fatalf("incorrect pending usage %#v", tr.result)
	}
}

func TestCollectUsageAfterJournalError(t *testing.T) {
	tr, _ := collectingTurn()
	unavailable := errors.New("journal stopped")
	tr.emit = func(e Event) error {
		e.Usage.Total = 999
		return unavailable
	}
	known := Usage{Input: 1, Total: 1, CostUSD: 0.25, CostKnown: true}
	if err := tr.addUsage("p/m", "", known); !errors.Is(err, unavailable) {
		t.Fatalf("lost callback error %v", err)
	}
	tr.emit = nil
	if err := tr.collectPending(rpc.ExtensionUiRequest{Value: rpc.NotifyUiRequest{
		Message: tr.prefix + `{"key":"usage","value":{"id":"bad","model":"p/bad","usage":{"input":-1}}}`,
	}}); err == nil {
		t.Fatal("accepted invalid late usage")
	}
	unpriced := rpc.AssistantMessage{Provider: "p", Model: "unknown", Usage: rpc.Usage{TokensMissing: rpc.Ptr(true)}}
	if err := tr.collectPending(rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: unpriced}}); err != nil {
		t.Fatal(err)
	}
	// The session window covers the failed event and one additional token.
	before := rpc.SessionStats{SessionID: "s"}
	after := rpc.SessionStats{SessionID: "s", Tokens: rpc.TokenUsage{Input: 2, Total: 2}, Cost: 0.50}
	if err := tr.reconcileUsage(before, after); err != nil {
		t.Fatal(err)
	}
	u, tail := tr.result.Usage, tr.result.Unstreamed
	if u.Total != 2 || u.CostUSD != 0.50 || u.CostKnown || !u.TokensMissing || len(tail) != 3 ||
		tail[0].Usage != known || tail[1].Model != "p/unknown" || tail[2].Usage != known {
		t.Fatalf("invalid receipt after journal error %#v", tr.result)
	}
}

func TestPendingUsageBound(t *testing.T) {
	tr, _ := collectingTurn()
	tr.emit = nil
	u := Usage{Total: 1, CostUSD: 0.25, CostKnown: true}
	if err := tr.addUsage(strings.Repeat("m", 513), "", u); err != nil {
		t.Fatal(err)
	}
	for range 300 {
		if err := tr.addUsage("p/m", "", u); err != nil {
			t.Fatal(err)
		}
	}
	if len(tr.result.Unstreamed) != 256 || tr.result.Unstreamed[0].Model != "p/m" ||
		tr.result.Usage.Total != 301 || tr.result.Usage.CostUSD != 75.25 {
		t.Fatal("receipt bound affected usage totals")
	}
}

func TestUncertainHistoryUsage(t *testing.T) {
	for _, mode := range []string{"root", "child", "late", "exit", "partial", "no-measurements", "warning", "success"} {
		t.Run(mode, func(t *testing.T) {
			tr, events := collectingTurn()
			seen := Usage{Total: 15, CostUSD: 0.00002, CostKnown: true}
			if mode != "no-measurements" {
				if err := tr.addUsage("p/m", "", seen); err != nil {
					t.Fatal(err)
				}
			}
			n := rpc.NoticeEvent{Level: "error", Source: rpc.Ptr("session-persistence"), Message: "private diagnostic"}
			var initial, shutdown error
			switch mode {
			case "root", "no-measurements":
				initial = tr.receive(n)
			case "child":
				initial = tr.receive(rpc.SubagentEvent{Payload: rpc.SubagentEventPayload{ID: "child", Event: rpc.RpcAgentEvent{Value: n}}})
			case "late", "partial":
				shutdown = errSessionPersistence
			case "exit":
				shutdown = errors.New("exit status 1")
			case "warning":
				n.Level = "warning"
				initial = tr.receive(n)
			}
			tr.emit = nil
			if mode == "partial" {
				if err := tr.addUsage("p/child", "child", Usage{TokensMissing: true}); err != nil {
					t.Fatal(err)
				}
			}
			result, err := tr.outcome(initial, shutdown)
			if mode == "warning" || mode == "success" {
				if err != nil || result.Usage != seen {
					t.Fatalf("clean receipt changed: %v", err)
				}
				return
			}
			if err == nil || !result.HistoryUncertain() || result.Retryable || strings.Contains(err.Error(), "private") {
				t.Fatalf("missing storage failure or leaked diagnostic: %v", err)
			}
			if mode == "no-measurements" {
				if result.Usage != (Usage{}) || len(result.Unstreamed) != 0 {
					t.Fatal("fabricated a measurement without evidence of a call")
				}
				return
			}
			if len(*events) != 1 || len(result.Unstreamed) != 1 || *(*events)[0].Usage != seen {
				t.Fatal("lost measured charge or duplicated the unknown marker")
			}
			if e := seen.Add(result.Unstreamed[0].Usage); e != nil || seen != result.Usage || seen.Total != 15 || seen.CostUSD != 0.00002 || !seen.TokensMissing || seen.CostKnown {
				t.Fatalf("partial receipt: %#v", result.Usage)
			}
		})
	}
}

func TestDelegatedCostRefusal(t *testing.T) {
	for _, mode := range []string{"live", "late", "aborted", "cancel", "wrong-scope", "false", "message"} {
		t.Run(mode, func(t *testing.T) {
			tr, _ := collectingTurn()
			body := tr.prefix + `{"key":"cost_refused","value":true}`
			denied := true
			var cause error
			switch mode {
			case "aborted":
				cause = tr.receive(rpc.PromptResultEvent{ID: &tr.requestID, Status: rpc.PromptStatusAborted})
			case "cancel":
				cause = context.Canceled
			case "wrong-scope":
				body, denied = "another:"+body, false
			case "false":
				body, denied = tr.prefix+`{"key":"cost_refused","value":false}`, false
			case "message":
				body, denied = "OMP cost limit reached during delegation", false
			}
			handle := tr.receive
			if mode == "late" {
				tr.emit = nil
				handle = tr.collectPending
			}
			if err := handle(rpc.ExtensionUiRequest{Value: rpc.NotifyUiRequest{Message: body}}); err != nil {
				t.Fatal(err)
			}
			res, err := tr.outcome(cause, nil)
			if mode == "cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatal("lost caller cancellation")
				}
				return
			}
			if (err != nil) != denied || (res.Code == "cost_cap") != denied || res.Retryable {
				t.Fatalf("denied=%t code=%s err=%v", denied, res.Code, err)
			}
		})
	}
}

func TestUnconfirmedLabelCost(t *testing.T) {
	for _, mode := range []string{"live", "late", "storage", "cancel", "provider", "refused", "false", "wrong-scope", "text"} {
		t.Run(mode, func(t *testing.T) {
			tr, _ := collectingTurn()
			tr.result.Usage = Usage{Total: 45, CostUSD: .00006, CostKnown: true}
			body := tr.prefix + `{"key":"cost_unconfirmed","value":true}`
			code := "cost_unconfirmed"
			var cause error
			switch mode {
			case "late":
				tr.emit = nil
			case "storage":
				cause, code = errSessionPersistence, SessionPersistenceCode
			case "provider":
				cause = errors.New("HTTP 503 service unavailable")
				tr.result.Code, tr.result.Retryable = "http_503", true
			case "cancel":
				cause, code = context.Canceled, ""
			case "refused":
				tr.costRefused, cause = true, errPromptAborted
			case "false":
				body, code = tr.prefix+`{"key":"cost_unconfirmed","value":false}`, ""
			case "wrong-scope":
				body, code = "other:"+body, ""
			case "text":
				body, code = "OMP task label cost unconfirmed", ""
			}
			frame := rpc.ExtensionUiRequest{Value: rpc.NotifyUiRequest{Message: body}}
			if mode != "late" {
				if err := tr.receive(frame); err != nil {
					t.Fatal(err)
				}
			}
			tr.emit = nil
			if err := tr.collectPending(frame); err != nil {
				t.Fatal(err)
			}
			got, err := tr.outcome(cause, nil)
			missing := code != "" || mode == "cancel"
			if (mode == "cancel" || mode == "provider") && !errors.Is(err, cause) {
				t.Fatal("lost the original error")
			}
			u := got.Usage
			if (err != nil) != missing || got.Code != code || got.Retryable ||
				u.CostKnown == missing || u.TokensMissing != missing || u.Total != 45 || u.CostUSD != .00006 ||
				len(got.Unstreamed) > 1 {
				t.Fatalf("result=%+v err=%v", got, err)
			}
		})
	}
}

func TestCompactRefusal(t *testing.T) {
	const msg = "Cost cap reached: this session spent $0.0000 of its $0.0000 cap (--max-cost / session.maxCost), so the next model request was not sent."
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"code", &rpc.CommandError{Command: "compact", Code: "cost_cap"}, true},
		{"legacy", &rpc.CommandError{Command: "compact", Message: msg}, true},
		{"other-code", &rpc.CommandError{Command: "compact", Code: "provider", Message: msg}, false},
		{"other-command", &rpc.CommandError{Command: "prompt", Message: msg}, false},
		{"other-error", errors.New(msg), false},
		{"ordinary", &rpc.CommandError{Command: "compact", Message: "Not enough history"}, false},
		{"fragment", &rpc.CommandError{Command: "compact", Message: "Cost cap reached"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if compactRefused(tc.err) != tc.want {
				t.Fatalf("unexpected classification for %v", tc.err)
			}
		})
	}
	auto := rpc.AutoCompactionEndEvent{ErrorMessage: rpc.Ptr("Auto-compaction failed: " + msg)}
	for _, tc := range []struct {
		name  string
		frame rpc.RpcServerFrameVariant
		want  bool
	}{
		{"manual", rpc.ManualCompactionEndEvent{ErrorMessage: rpc.Ptr(msg)}, true},
		{"auto", auto, true},
		{"child", rpc.SubagentEvent{Payload: rpc.SubagentEventPayload{Event: rpc.RpcAgentEvent{Value: auto}}}, true},
		{"fallback", rpc.AutoCompactionEndEvent{ErrorMessage: rpc.Ptr("Context overflow recovery failed: " + msg + "; trying the next preferred compaction method.")}, true},
		{"aborted", rpc.ManualCompactionEndEvent{ErrorMessage: rpc.Ptr(msg), Aborted: true}, false},
		{"skipped", rpc.AutoCompactionEndEvent{ErrorMessage: auto.ErrorMessage, Skipped: rpc.Ptr(true)}, false},
		{"other-source", rpc.NoticeEvent{Level: "error", Message: msg}, false},
		{"quoted", rpc.ManualCompactionEndEvent{ErrorMessage: rpc.Ptr("Provider said " + msg)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, late := range []bool{false, true} {
				tr, _ := collectingTurn()
				handle := tr.receive
				if late {
					handle = tr.collectPending
				}
				if err := handle(tc.frame); err != nil || tr.costRefused != tc.want {
					t.Fatalf("late=%t refused=%t err=%v", late, tr.costRefused, err)
				}
			}
		})
	}
}

func TestCostRefusalSettlement(t *testing.T) {
	for _, mode := range []string{"main", "child", "late-main", "late-child", "warning", "other-source", "provider", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			tr, events := collectingTurn()
			end := rpc.PromptResultEvent{ID: &tr.requestID, Status: rpc.PromptStatusCompleted, AgentInvoked: true}
			if err := tr.receive(end); err != nil {
				t.Fatal(err)
			}
			n := rpc.NoticeEvent{Level: "error", Source: rpc.Ptr("cost-gate"), Message: "Cost cap reached"}
			if mode == "warning" {
				n.Level = "warning"
			}
			if mode == "other-source" {
				n.Source = rpc.Ptr("other")
			}
			var frame rpc.RpcServerFrameVariant = n
			if strings.HasSuffix(mode, "child") {
				frame = rpc.SubagentEvent{Payload: rpc.SubagentEventPayload{ID: "child", Event: rpc.RpcAgentEvent{Value: n}}}
			}
			if strings.HasPrefix(mode, "late-") {
				tr.emit = nil
				if err := tr.collectPending(frame); err != nil || len(*events) > 0 {
					t.Fatalf("late notice callback or error: %v", err)
				}
			} else if err := tr.receive(frame); err != nil {
				t.Fatal(err)
			}
			var initial, shutdown error
			if mode == "provider" {
				initial = errors.New("provider failure")
				tr.result.Code = "http_503"
			}
			if mode == "shutdown" {
				shutdown = errSessionPersistence
			}
			result, err := tr.outcome(initial, shutdown)
			switch mode {
			case "warning", "other-source":
				if err != nil || result.Code != "" {
					t.Fatal("false cost limit")
				}
			case "provider":
				if !errors.Is(err, initial) || result.Code != "http_503" {
					t.Fatal("provider error replaced")
				}
			case "shutdown":
				if !errors.Is(err, errSessionPersistence) || result.Code != SessionPersistenceCode {
					t.Fatal("persistence error lost")
				}
			default:
				if err == nil || result.Code != "cost_cap" || result.Retryable {
					t.Fatal("unsettled cost refusal treated as success")
				}
			}
		})
	}
}

func TestFailedNativeRetryOutcome(t *testing.T) {
	failure := rpc.AutoRetryEndEvent{Attempt: 3, FinalError: rpc.Ptr("private provider detail")}
	reply := rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: rpc.AssistantMessage{
		Provider: "p", Model: "m", StopReason: rpc.StopReasonStop,
		Content: []rpc.AssistantContent{{Value: rpc.TextContent{Text: "answer"}}},
		Usage:   rpc.Usage{Input: 1, TotalTokens: 1, Cost: rpc.UsageCost{Total: 0.01}},
	}}}
	for _, mode := range []string{"completed", "late", "child", "new-reply", "recovered", "provider", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			tr, _ := collectingTurn()
			if mode != "late" {
				if err := tr.receive(failure); err != nil {
					t.Fatal(err)
				}
			}
			var err, shutdown error
			switch mode {
			case "child":
				err = tr.message(reply, "child")
			case "new-reply":
				err = tr.receive(reply)
			case "recovered":
				err = tr.receive(rpc.AutoRetryEndEvent{Success: true, Attempt: 4})
			case "shutdown":
				shutdown = errSessionPersistence
			}
			if err != nil {
				t.Fatal(err)
			}
			end := rpc.PromptResultEvent{ID: &tr.requestID, Status: rpc.PromptStatusCompleted, AgentInvoked: true, SessionSettled: true}
			if mode == "provider" {
				end.Status = rpc.PromptStatusError
				end.Error = &rpc.PromptError{Retryable: true, HTTPStatus: rpc.Ptr(int64(503)), Message: "service unavailable"}
			}
			err = tr.receive(end)
			tr.emit = nil
			if mode == "late" {
				for _, frame := range []rpc.RpcServerFrameVariant{failure, reply, rpc.AutoRetryEndEvent{Success: true}} {
					if e := tr.collectPending(frame); e != nil {
						t.Fatal(e)
					}
				}
				if tr.result.Text != "" || tr.result.Usage.Total != 1 {
					t.Fatal("late content or lost charge")
				}
			}
			res, err := tr.outcome(err, shutdown)
			switch mode {
			case "new-reply", "recovered":
				if err != nil || res.Code != "" {
					t.Fatalf("lost recovery %v %#v", err, res)
				}
			case "provider":
				if err == nil || !res.Retryable || res.Code != "http_503" {
					t.Fatal("lost explicit provider status")
				}
			case "shutdown":
				if !errors.Is(err, errSessionPersistence) || res.Code != SessionPersistenceCode || res.Retryable {
					t.Fatal("lost persistence failure")
				}
			default:
				if err == nil || strings.Contains(err.Error(), "private") || res.Code != RetryExhaustedCode || res.Retryable {
					t.Fatalf("invalid retry verdict err=%v result=%#v", err, res)
				}
			}
		})
	}
}
