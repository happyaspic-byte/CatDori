package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
	"github.com/happyaspic-byte/CatDori/internal/worker/workertest"
)

func TestCompiledHubSSHReconnection(t *testing.T) {
	bin := binary(t)
	if os.Getenv("CATDORI_SSH_TEST") != "1" {
		t.Skip("set CATDORI_SSH_TEST=1 with an unprivileged account for loopback OpenSSH")
	}
	release := make(chan struct{})
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		select {
		case <-release:
		case <-t.Context().Done():
		case <-time.After(75 * time.Second):
		}
		return omptest.Reply{Text: "completed while disconnected"}
	})
	root := temp(t)
	must(t, os.Mkdir(filepath.Join(root, "project"), 0700))
	ssh := workertest.NewSSH(t, bin, root, filepath.Join(temp(t), "state"), provider.AgentDir)
	ssh.Stop()
	s := launch(t, bin)
	var project hub.Project
	// A relative path makes the project ineligible on the local worker.
	s.call("POST", "projects", map[string]string{"name": "Remote checkout", "path": "project"}, &project, "")
	var remote hub.Worker
	s.call("POST", "workers", map[string]any{
		"name": "loopback", "host": workertest.Host, "root": root, "slots": 1, "weight": 1, "projects": []string{project.ID},
	}, &remote, "")
	var task hub.Task
	s.call("POST", "tasks", request(project.ID, "question", "Return one short answer."), &task, "")
	s.await("offline queue", func(state hub.Snapshot) bool {
		for _, w := range state.Workers {
			if w.ID == remote.ID && w.Status == "offline" && len(state.Tasks) == 1 && state.Tasks[0].Status == hub.Blocked && state.Tasks[0].Attempts == 0 {
				return true
			}
		}
		return false
	})
	if provider.Count() != 0 {
		t.Fatal("an offline worker or idle probe issued a prompt")
	}
	ssh.Start()
	s.call("POST", "workers/"+remote.ID+"/probe", nil, nil, "")
	s.await("the remote model request", func(state hub.Snapshot) bool {
		return provider.Count() == 1 && len(state.Tasks) == 1 && state.Tasks[0].WorkerID == remote.ID
	})
	ssh.Stop()
	s.await("lost worker transport", func(state hub.Snapshot) bool {
		return hasEvent(state, task.ID, "worker.reconcile")
	})
	close(release)
	// Let the worker record its final receipt without a connection. A
	// subsequent hub reconciliation must collect it without replaying work.
	offline := s.await("offline task ownership", func(state hub.Snapshot) bool {
		for _, w := range state.Workers {
			if w.ID == remote.ID && w.Status == "offline" {
				return true
			}
		}
		return false
	})
	if offline.Tasks[0].WorkerID != remote.ID || offline.Tasks[0].Attempts != 1 || offline.Tasks[0].Status != hub.Running {
		t.Fatal("lost attempt ownership while disconnected")
	}
	ssh.Start()
	s.call("POST", "workers/"+remote.ID+"/probe", nil, nil, "")
	// Reconciliation and OMP discovery run independently. Wait for both,
	// including the fresh capability probe, before tearing down SSH.
	final := s.await("reconnected worker and remote result", func(state hub.Snapshot) bool {
		for _, w := range state.Workers {
			if w.ID == remote.ID && w.Status == "online" && w.Error == "" && w.OMPVersion != "" {
				return len(state.Tasks) == 1 && state.Tasks[0].Status == hub.Completed
			}
		}
		return false
	})
	done := final.Tasks[0]
	if done.WorkerID != remote.ID || done.Attempts != 1 || done.Result != "completed while disconnected" ||
		provider.Count() != 1 || !hasEvent(final, task.ID, "worker.recovered") || len(final.Usage) != 1 || final.Usage[0].WorkerID != remote.ID {
		t.Fatalf("unreconciled remote result: worker=%s attempts=%d calls=%d usage entries=%d", done.WorkerID, done.Attempts, provider.Count(), len(final.Usage))
	}
	s.shutdown()
	t.Log("SSH-only project waited offline, executed once, retained ownership during disconnection and returned one usage receipt")
}
