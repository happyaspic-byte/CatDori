package omp

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
)

func TestChildJournalSettlement(t *testing.T) {
	row := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	header := func(id, parent string) string {
		return row(journalHeader{Type: "session", ID: sessionID(id), ParentSession: parent, ForkTrigger: "task"})
	}
	anchor := row(map[string]string{"type": "message", "id": "anchor"})
	summary := row(compactCharge("same-id", "summary"))
	for _, tc := range []struct {
		name    string
		want    int64
		unknown bool
	}{
		{"new", 3, false}, {"late-notice", 3, false}, {"unannounced", 0, false},
		{"resumed", 3, false}, {"unchanged", 0, false}, {"second-wake", 6, false},
		{"nested-and-sibling", 12, false}, {"running", 3, true}, {"aborted", 3, true},
		{"partial", 3, true}, {"malformed", 0, true}, {"lost-anchor", 0, true},
		{"reused-name", 0, true}, {"wrong-trigger", 0, true}, {"wrong-parent", 0, true},
		{"wrong-ancestor", 0, true}, {"wrong-session", 0, true}, {"wrong-id", 0, true},
		{"no-file", 0, true}, {"outside", 0, true}, {"symlink", 0, true},
		{"unverified-inventory", 0, true}, {"unverified-start", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Request{SessionDir: t.TempDir(), SessionID: "main"}
			sid := sessionID(r.SessionID)
			dir := filepath.Join(r.SessionDir, "time_"+sid)
			main := dir + ".jsonl"
			state := State{SessionID: sid, SessionFile: main}
			tr, events := collectingTurn()
			tr.result.State = state
			tr.journal = &compactionCursor{valid: true, since: rpc.Ptr("anchor")}
			write := func(path, data string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			notify := func(path string, status rpc.SubagentLifecycleStatus) {
				t.Helper()
				name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
				if tc.name == "wrong-id" {
					name = "other"
				}
				frame := rpc.SubagentLifecycleEvent{Payload: rpc.SubagentLifecyclePayload{ID: name, SessionFile: &path, Status: status}}
				if tc.name == "late-notice" {
					if err := tr.collectPending(frame); err != nil {
						t.Fatal(err)
					}
				} else if err := tr.receive(frame); err != nil {
					t.Fatal(err)
				}
			}
			base := row(journalHeader{Type: "session", ID: sid}) + anchor
			write(main, base)
			child := filepath.Join(dir, "child.jsonl")
			start := header("child", main)
			prior := start + row(compactCharge("past", "old")) + anchor
			switch tc.name {
			case "resumed", "unchanged", "lost-anchor", "reused-name":
				write(child, prior)
			case "unverified-inventory":
				write(dir, "not a directory")
			}
			tr.children = childBaseline(r, state)
			data := start + summary
			status := rpc.SubagentLifecycleStatusCompleted
			switch tc.name {
			case "resumed":
				// Native OMP replaces the file on wake, retaining the
				// old UUID and last physical ID.
				write(child+".new", prior+summary)
				if err := os.Rename(child+".new", child); err != nil {
					t.Fatal(err)
				}
				data = ""
			case "unchanged", "no-file", "unverified-inventory":
				data = ""
			case "second-wake":
				notify(child, status)
				notify(child, rpc.SubagentLifecycleStatusStarted)
				data += summary + row(compactCharge("next", "summary"))
			case "nested-and-sibling":
				write(main, base+summary)
				sibling := filepath.Join(dir, "sibling.jsonl")
				write(sibling, header("sibling", main)+summary)
				notify(sibling, status)
				nested := filepath.Join(dir, "child", "child.leaf.jsonl")
				write(nested, header("nested", child)+summary)
				notify(nested, status)
			case "running":
				status = rpc.SubagentLifecycleStatusStarted
			case "aborted":
				status = rpc.SubagentLifecycleStatusAborted
			case "partial":
				data += `{"type":`
			case "malformed":
				data = start + row(map[string]string{"id": "bad", "type": "model_usage"})
			case "reused-name":
				data = header("other", main) + anchor + summary
			case "wrong-trigger":
				data = strings.Replace(data, `"task"`, `"fork"`, 1)
			case "wrong-parent":
				data = header("child", "some other parent") + summary
			case "wrong-ancestor":
				write(child, header("child", "other parent"))
				data = header("nested", child) + summary
				child = filepath.Join(dir, "child", "child.leaf.jsonl")
			case "wrong-session":
				data = header("main", main) + summary
			case "outside":
				child = filepath.Join(t.TempDir(), "child.jsonl")
			case "symlink":
				write(child+".data", data)
				if err := os.Symlink(child+".data", child); err != nil {
					if goruntime.GOOS == "windows" {
						t.Skip("creating symlinks unavailable")
					}
					t.Fatal(err)
				}
				data = ""
			case "unverified-start":
				data = start + strings.Repeat(" ", childTail) + summary
			}
			if data != "" {
				write(child, data)
			}
			if tc.name != "unannounced" {
				notify(child, status)
			}
			before := len(*events)
			if tc.name == "late-notice" && before != 0 {
				t.Fatal("late notification reached the callback")
			}
			tr.emit = nil
			if err := tr.finishJournal(r, false); err != nil {
				t.Fatal(err)
			}
			result, err := tr.outcome(nil, nil)
			u := result.Usage
			if err != nil || len(*events) != before || u.Total != tc.want || u.CostUSD != float64(tc.want/3)*.02 ||
				u.TokensMissing != tc.unknown || u.CostKnown != (tc.want > 0 && !tc.unknown) {
				t.Fatalf("unexpected usage %+v err=%v", u, err)
			}
		})
	}
}
