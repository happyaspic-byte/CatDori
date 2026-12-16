package omp

import (
	"encoding/json"
	"errors"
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

func TestCompactionCursor(t *testing.T) {
	tr, events := collectingTurn()
	prev := journalBatch(t, map[string]any{"type": "message", "id": "branch"}, compactCharge("last", "old"))
	tr.journal = journalTail(prev, nil)
	if !tr.journal.valid || value(tr.journal.since) != "last" {
		t.Fatal("chose active leaf over physical tail")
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
			}
			tr.emit = nil
			r, err := tr.outcome(nil, nil)
			known := mode == "ordinary"
			if err != nil || r.Usage.Total != want || r.Usage.CostKnown != known || r.Usage.TokensMissing == known {
				t.Fatalf("incorrect uncertainty: %+v err=%v", r.Usage, err)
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
