package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// Neither advisor returns until both real OMP processes reach the local
// model. This proves concurrent execution and prevents a serial test double
// from satisfying the join merely by emitting two agent records.
func TestCompiledParallelAdvisors(t *testing.T) {
	bin := binary(t)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		if r.Number <= 2 {
			arrived <- struct{}{}
			select {
			case <-release:
			case <-time.After(100 * time.Second):
				t.Error("two advisor processes did not reach the provider concurrently")
			}
			return omptest.Reply{Text: fmt.Sprintf("advisor-evidence-%d", r.Number)}
		}
		body, _ := json.Marshal(r.Messages)
		if r.Number == 3 && bytes.Contains(body, []byte("advisor-evidence-1")) && bytes.Contains(body, []byte("advisor-evidence-2")) {
			return omptest.Reply{Text: "joined two independent findings"}
		}
		return omptest.Reply{Text: "unexpected synthesis"}
	})
	defer unblock()
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "concurrency", "path": temp(t)}, &p, "")
	job := request(p.ID, "analysis", "Inspect the project and summarize both independent findings.")
	job.AgentCount = 3
	var task hub.Task
	s.call("POST", "tasks", job, &task, "parallel")
	for range 2 {
		select {
		case <-arrived:
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(120 * time.Second):
			t.Fatal("did not observe concurrent requests")
		}
	}
	var live hub.Snapshot
	s.call("GET", "snapshot", nil, &live, "")
	running := map[string]bool{}
	for _, a := range live.Agents {
		if a.Status == hub.Running && a.TaskID == task.ID && a.Stage == 0 && a.ReadOnly {
			running[a.SessionID] = true
		}
	}
	if len(running) != 2 || len(live.Sessions) != 3 || provider.Count() != 2 {
		t.Fatal("expected two independent active readers and a pending lead")
	}
	unblock()
	final := s.await("the synthesis of both advisors", func(state hub.Snapshot) bool {
		return len(state.Tasks) == 1 && state.Tasks[0].Status == hub.Completed
	})
	if final.Tasks[0].Result != "joined two independent findings" || provider.Count() != 3 || len(final.Usage) != 3 || final.Tasks[0].Attempts != 3 {
		t.Fatal("incorrect join, metering or retry")
	}
	for _, s := range final.Sessions {
		if s.Tokens != 15 || s.Status != hub.Completed {
			t.Fatal("unexpected session or token totals", s)
		}
	}
	s.shutdown()
}
