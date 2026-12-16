package omp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
)

func journalBatch(t *testing.T, records ...map[string]any) rpc.SessionEntries {
	t.Helper()
	out := rpc.SessionEntries{LeafID: rpc.Ptr("branch"), Entries: make([]map[string]json.RawMessage, len(records))}
	for i, record := range records {
		b, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &out.Entries[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func compactCharge(id, model string) map[string]any {
	return map[string]any{
		"id": id, "type": "model_usage", "purpose": "compaction:soft", "provider": "p", "model": model,
		"usage": rpc.Usage{Input: 2, Output: 1, TotalTokens: 3, Cost: rpc.UsageCost{Total: 0.02}},
	}
}

// Cancel after the SDK has written get_entries but before the reply.
// The last confirmed position is still useful when OMP exits.
func TestCompactionLookupCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	peer := make(chan struct{})
	go func() {
		defer close(peer)
		defer out.Close()
		defer in.Close()
		enc, dec := json.NewEncoder(out), json.NewDecoder(in)
		var cmd struct{ ID, Type, Since string }
		if readyV2(enc) != nil || dec.Decode(&cmd) != nil || cmd.Type != "negotiate_protocol" {
			t.Error("failed to negotiate")
			return
		}
		if err := enc.Encode(map[string]any{
			"type": "response", "id": cmd.ID, "command": cmd.Type,
			"success": true, "data": map[string]int{"protocolVersion": 2},
		}); err != nil {
			t.Error(err)
			return
		}
		if dec.Decode(&cmd) != nil || cmd.Type != "get_entries" || cmd.Since != "anchor" {
			t.Error("expected lookup from the confirmed cursor")
			return
		}
		cancel()
		_, _ = io.Copy(io.Discard, in)
	}()
	tr, events := collectingTurn()
	client, err := rpc.NewClient(ctx, stdout, stdin)
	if err != nil {
		t.Fatal(err)
	}
	tr.Client = client
	tr.journal = &compactionCursor{since: rpc.Ptr("anchor"), valid: true}
	err = tr.trackCompaction(ctx, rpc.ManualCompactionEndEvent{})
	_ = client.Close()
	<-peer
	c := tr.journal
	if !errors.Is(err, context.Canceled) || !c.pending || !c.valid || value(c.since) != "anchor" || len(*events) != 0 {
		t.Fatalf("canceled lookup lost its cursor or accepted more events: %+v %v", c, err)
	}
}

// The observer, an RPC batch and the shutdown drain may represent the
// same journal entry. Equal prices on distinct entries must remain distinct.
func TestCompactionChargeIdentity(t *testing.T) {
	tr, events := collectingTurn()
	tr.journal = journalTail(journalBatch(t), nil)
	observed := func(id string) rpc.ExtensionUiRequest {
		b, err := json.Marshal(map[string]any{"key": "usage", "value": map[string]any{
			"id": id, "model": "p/summary", "usage": compactCharge(id, "summary")["usage"],
		}})
		if err != nil {
			t.Fatal(err)
		}
		return rpc.ExtensionUiRequest{Value: rpc.NotifyUiRequest{Message: tr.prefix + string(b)}}
	}
	if err := tr.receive(observed("one")); err != nil {
		t.Fatal(err)
	}
	batch := journalBatch(t, compactCharge("one", "summary"), compactCharge("two", "summary"))
	if err := tr.compactionUsage(batch, nil); err != nil {
		t.Fatal(err)
	}
	tr.emit = nil
	for _, id := range []string{"two", "three", "three"} {
		if err := tr.collectPending(observed(id)); err != nil {
			t.Fatal(err)
		}
	}
	if len(*events) != 2 || len(tr.result.Unstreamed) != 1 || tr.result.Usage.Total != 9 || tr.result.Usage.CostUSD != .06 {
		t.Fatalf("expected three separate charges, got %+v", tr.result.Usage)
	}
}

func TestCompactionCursor(t *testing.T) {
	tr, events := collectingTurn()
	prev := journalBatch(t, map[string]any{"type": "message", "id": "branch"}, compactCharge("last", "old"))
	tr.journal = journalTail(prev, nil)
	if !tr.journal.valid || value(tr.journal.since) != "last" {
		t.Fatal("chose active leaf over physical tail")
	}
	tr.journal.pending = true
	if err := tr.compactionUsage(rpc.SessionEntries{}, context.DeadlineExceeded); err != nil ||
		!tr.journal.pending || !tr.journal.valid || value(tr.journal.since) != "last" {
		t.Fatal("SDK timeout advanced or invalidated a confirmed position")
	}
	moved := compactCharge("b", "old")
	moved["purpose"] = "discarded-turn"
	entries := journalBatch(t,
		map[string]any{"type": "message", "id": "a", "message": "private text"}, moved,
		compactCharge("c", "first"), compactCharge("d", "second"),
		map[string]any{"id": "e", "type": "compaction", "summary": "private summary"},
	)
	if err := tr.compactionUsage(entries, nil); err != nil {
		t.Fatal(err)
	}
	if err := tr.compactionUsage(journalBatch(t), nil); err != nil {
		t.Fatal(err)
	}
	if value(tr.journal.since) != "e" || tr.journal.pending || !tr.journal.valid || len(*events) != 2 {
		t.Fatal("wrong cursor or number of charges")
	}
	for i, model := range []string{"p/first", "p/second"} {
		e := (*events)[i]
		if e.Kind != "usage" || e.Model != model || e.Text != "" || e.Usage == nil || e.Usage.Total != 3 {
			t.Fatal("unexpected usage event")
		}
	}
	tr.emit = nil
	var stats rpc.SessionStats
	stats.Tokens.Total = 6
	stats.Cost = .04
	tr.window = &usageWindow{after: stats}
	r, err := tr.outcome(nil, nil)
	if err != nil || r.Usage.Total != 6 || r.Usage.CostUSD != .04 || !r.Usage.CostKnown || len(r.Unstreamed) != 0 {
		t.Fatal("window double counted charges")
	}
}

func TestCompactionInterruptedBatch(t *testing.T) {
	tr, _ := collectingTurn()
	tr.journal = journalTail(journalBatch(t), nil)
	if !tr.journal.valid || tr.journal.since != nil {
		t.Fatal("empty journal must start before first entry")
	}
	lost := errors.New("journal stopped")
	var calls int
	tr.emit = func(Event) error { calls++; return lost }
	err := tr.compactionUsage(journalBatch(t, compactCharge("a", "first"), compactCharge("b", "second")), nil)
	r, err := tr.outcome(err, nil)
	if !errors.Is(err, lost) || calls != 1 || r.Usage.Total != 6 || !r.Usage.CostKnown || len(r.Unstreamed) != 2 ||
		r.Unstreamed[0].Model != "p/first" || r.Unstreamed[1].Model != "p/second" {
		t.Fatal("lost the remainder of a failed batch or retried the callback")
	}
}

func TestCompactionIncomplete(t *testing.T) {
	for _, mode := range []string{"no-baseline", "unknown-since", "bad-usage", "interrupted", "late", "ordinary"} {
		t.Run(mode, func(t *testing.T) {
			tr, _ := collectingTurn()
			tr.journal = journalTail(journalBatch(t), nil)
			if err := tr.addUsage("p/seen", "", Usage{Total: 1, CostUSD: .01, CostKnown: true}); err != nil {
				t.Fatal(err)
			}
			want := int64(1)
			switch mode {
			case "no-baseline":
				tr.journal = journalTail(journalBatch(t, map[string]any{"type": "message"}), nil)
				if err := tr.trackCompaction(t.Context(), rpc.AutoCompactionEndEvent{}); err != nil {
					t.Fatal(err)
				}
			case "unknown-since":
				tr.journal.pending = true
				if err := tr.compactionUsage(journalBatch(t, compactCharge("past", "old")), errors.New("unknown_since")); err != nil {
					t.Fatal(err)
				}
			case "bad-usage":
				bad := compactCharge("a", "broken")
				delete(bad, "usage")
				if err := tr.compactionUsage(journalBatch(t, bad, compactCharge("b", "valid")), nil); err != nil {
					t.Fatal(err)
				}
				want = 4
			case "interrupted":
				if err := tr.trackCompaction(t.Context(), rpc.ManualCompactionStartEvent{}); err != nil {
					t.Fatal(err)
				}
			case "late":
				tr.emit = nil
				if err := tr.collectPending(rpc.ManualCompactionEndEvent{}); err != nil {
					t.Fatal(err)
				}
			case "ordinary":
				tr.journal = journalTail(rpc.SessionEntries{}, errors.New("response exceeded the transport limit"))
				// An ordinary turn can incur charges without compaction events.
				if err := tr.finishJournal(Request{}, false); err != nil {
					t.Fatal(err)
				}
			}
			tr.emit = nil
			r, err := tr.outcome(nil, nil)
			if err != nil || r.Usage.Total != want || r.Usage.CostKnown || !r.Usage.TokensMissing {
				t.Fatalf("incorrect uncertainty: %+v err=%v", r.Usage, err)
			}
		})
	}
}

// An unused speculative summary has no start/end events. Its two calls
// can appear in the file but not in the active statistics window.
func TestBackgroundSummarySettlement(t *testing.T) {
	r := Request{SessionDir: t.TempDir(), SessionID: "background"}
	sid := sessionID(r.SessionID)
	state := State{SessionID: sid, SessionFile: filepath.Join(r.SessionDir, "time_"+sid+".jsonl")}
	stored := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	header := stored(map[string]string{"type": "session", "id": sid})
	base := header + stored(compactCharge("past", "old")) + stored(map[string]string{"type": "message", "id": "anchor"})
	for _, tc := range []struct {
		name       string
		want       int64
		incomplete bool
	}{
		{"finished", 9, false}, {"large", 9, false}, {"overlap", 9, false},
		{"interrupted", 6, true}, {"observed-only", 6, true}, {"missing-anchor", 3, true},
		{"malformed", 9, true}, {"not-submitted", 0, false}, {"fresh", 9, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, events := collectingTurn()
			tr.journal = &compactionCursor{valid: true, since: rpc.Ptr("anchor")}
			tr.result.State = state
			data := base
			if tc.name == "large" {
				data += stored(map[string]string{"type": "message", "id": "long", "text": strings.Repeat("x", 70<<10)})
			}
			interrupted := tc.name == "interrupted" || tc.name == "observed-only"
			u := rpc.Usage{Input: 2, Output: 1, TotalTokens: 3, Cost: rpc.UsageCost{Total: .02}}
			switch tc.name {
			case "not-submitted":
				tr.requestID = ""
			case "fresh":
				data = header
				tr.journal = journalTail(journalBatch(t), nil)
			case "missing-anchor":
				tr.journal.since = rpc.Ptr("lost")
			}
			if !interrupted && tr.requestID != "" {
				m := rpc.AssistantMessage{Provider: "p", Model: "answer", Usage: u}
				if _, err := tr.meterMessage(rpc.MessageEndEvent{Message: rpc.AgentMessage{Value: m}}, ""); err != nil {
					t.Fatal(err)
				}
				if tc.name != "missing-anchor" {
					tr.window = &usageWindow{after: rpc.SessionStats{Tokens: rpc.TokenUsage{Total: 6}, Cost: .04}}
				}
			}
			for _, id := range []string{"one", "two"} {
				data += stored(compactCharge(id, "summary"))
				if tc.name == "observed-only" || (tc.name == "overlap" && id == "one") {
					if err := tr.addJournalCharge(id, ModelUsage{Model: "p/summary", Usage: usage(u)}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.name == "malformed" {
				data += stored(map[string]string{"type": "model_usage", "id": "bad"})
			}
			if err := os.WriteFile(state.SessionFile, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			before := len(*events)
			tr.emit = nil
			if err := tr.finishJournal(r, interrupted); err != nil {
				t.Fatal(err)
			}
			result, err := tr.outcome(nil, nil)
			got := result.Usage
			if err != nil || len(*events) != before || got.Total != tc.want || got.CostUSD != float64(tc.want/3)*.02 ||
				got.TokensMissing != tc.incomplete || got.CostKnown != (tc.want > 0 && !tc.incomplete) {
				t.Fatalf("unexpected background totals %+v, err=%v", got, err)
			}
		})
	}
}

// A stopped process may leave a partial final record. Only complete rows
// after the RPC cursor in the worker's own file count toward this attempt.
func TestInterruptedCompactionJournal(t *testing.T) {
	r := Request{SessionDir: t.TempDir(), SessionID: "journal"}
	sid := sessionID(r.SessionID)
	state := State{SessionID: sid, SessionFile: filepath.Join(r.SessionDir, "time_"+sid+".jsonl")}
	row := func(m any) string {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	header := row(map[string]string{"type": "session", "id": sid})
	anchor := "cursor"
	charge := row(compactCharge("current", "summary"))
	previous := row(compactCharge("past", "prior"))
	discarded := compactCharge("copy", "duplicate")
	discarded["purpose"] = "discarded-turn"
	base := previous + row(map[string]string{"type": "message", "id": anchor, "message": "private"}) + row(discarded) + charge
	for _, mode := range []string{"saved", "missing-cursor", "wrong-header", "outside", "wrong-session", "other-name", "symlink", "old-cursor"} {
		t.Run(mode, func(t *testing.T) {
			tr, events := collectingTurn()
			tr.journal = &compactionCursor{since: &anchor, valid: true, pending: true}
			tr.emit = nil
			s := state
			data := row(map[string]string{"type": "title", "title": "private"}) + header + base + `{"type":"model_usage"`
			switch mode {
			case "missing-cursor":
				data = header + previous + charge
			case "wrong-header":
				data = row(map[string]string{"type": "session", "id": sessionID("different")}) + base
			case "outside":
				s.SessionFile = filepath.Join(t.TempDir(), filepath.Base(s.SessionFile))
			case "wrong-session":
				s.SessionID = sessionID("different")
				s.SessionFile = filepath.Join(r.SessionDir, "time_"+s.SessionID+".jsonl")
			case "other-name":
				s.SessionFile = filepath.Join(r.SessionDir, "other.jsonl")
			case "symlink":
				s.SessionFile = filepath.Join(r.SessionDir, "link_"+sid+".jsonl")
				dst := filepath.Join(t.TempDir(), "copy")
				if err := os.WriteFile(dst, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(dst, s.SessionFile); err != nil {
					if goruntime.GOOS == "windows" {
						t.Skip("creating symlinks unavailable")
					}
					t.Fatal(err)
				}
			case "old-cursor":
				data = header + base + strings.Repeat(" ", 8<<20) + "\n" + row(compactCharge("trailing", "late"))
			}
			if mode != "symlink" {
				if err := os.WriteFile(s.SessionFile, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			tr.result.State = s
			if err := tr.recoverCompaction(r); err != nil {
				t.Fatal(err)
			}
			if mode == "saved" {
				if tr.result.Usage.Total != 3 {
					t.Fatal("missing summary after the first scan")
				}
				// Recovery can encounter a charge already delivered by the observer.
				if err := tr.recoverCompaction(r); err != nil {
					t.Fatal(err)
				}
			}
			result, err := tr.outcome(nil, nil)
			if err != nil || len(*events) > 0 || !result.Usage.TokensMissing || result.Usage.CostKnown {
				t.Fatal("unconfirmed charges reported as final")
			}
			if mode == "saved" {
				if result.Usage.Total != 3 || result.Usage.CostUSD != .02 || len(result.Unstreamed) != 2 || result.Unstreamed[0].Model != "p/summary" {
					t.Fatal("lost or repeated a recorded charge")
				}
				if value(journalHint(r, s)) != "current" {
					t.Fatal("did not select last complete entry")
				}
			} else if result.Usage.Total != 0 || result.Usage.CostUSD != 0 {
				t.Fatal("unrelated charge accepted")
			}
		})
	}
}
