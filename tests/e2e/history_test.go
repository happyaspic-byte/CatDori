package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// Displace only the native transcript in an isolated worker. A usable hub DB
// and a stable session ID alone cannot prove continuity of the model context.
func TestCompiledConversationRecovery(t *testing.T) {
	bin := binary(t)
	var recognized atomic.Bool
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		if r.Number == 1 {
			return omptest.Reply{Text: "Retain my reply code pastel-river."}
		}
		b, _ := json.Marshal(r.Messages)
		recognized.Store(bytes.Contains(b, []byte("pastel-river")))
		return omptest.Reply{Text: "Recovered."}
	})
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "history", "path": temp(t)}, &p, "")
	var task hub.Task
	s.call("POST", "tasks", request(p.ID, "question", "Please choose a code."), &task, "")
	first := s.await("first response", func(state hub.Snapshot) bool { return len(state.Tasks) == 1 && state.Tasks[0].Status == hub.Completed })
	if len(first.Sessions) != 1 || provider.Count() != 1 {
		t.Fatal("expected one saved session")
	}
	sid := first.Sessions[0].ID
	s.shutdown()
	path := filepath.Join(s.home, "worker", "sessions")
	must(t, os.Rename(path, path+"-saved"))
	s.start()
	s.cli("session", "send", sid, "Which code was it?")
	failed := s.await("missing history hold", func(state hub.Snapshot) bool { return state.Tasks[0].Status == hub.Failed || provider.Count() > 1 })
	if provider.Count() != 1 || !strings.Contains(failed.Tasks[0].Reason, "history") {
		t.Fatalf("did not stop on history loss, calls=%d reason=%s", provider.Count(), failed.Tasks[0].Reason)
	}
	var reports []hub.AttemptReport
	must(t, json.Unmarshal(s.cli("task", "attempts", task.ID), &reports))
	if len(reports) != 2 || reports[0].State != "succeeded" || reports[1].State != "failed" || reports[1].FinishedAt == "" || reports[0].SessionID != sid || reports[1].SessionID != sid {
		t.Fatal("CLI history did not preserve both receipts")
	}
	s.shutdown()
	// Worker initialization can create a fresh, empty sessions directory.
	if _, err := os.Stat(path); err == nil {
		must(t, os.Rename(path, path+"-empty"))
	}
	must(t, os.Rename(path+"-saved", path))
	s.start()
	s.cli("task", "retry", task.ID)
	done := s.await("restored conversation", func(state hub.Snapshot) bool { return state.Tasks[0].Status == hub.Completed })
	if provider.Count() != 2 || !recognized.Load() || len(done.Sessions) != 1 || done.Sessions[0].ID != sid || done.Tasks[0].Attempts != 3 || len(done.Usage) != 2 {
		t.Fatalf("unexpected recovery calls=%d recognized=%t sessions=%d attempts=%d usage=%d", provider.Count(), recognized.Load(), len(done.Sessions), done.Tasks[0].Attempts, len(done.Usage))
	}
	s.shutdown()
}
