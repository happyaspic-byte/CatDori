package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
	"github.com/happyaspic-byte/CatDori/internal/worker/workertest"
)

// Three simultaneous remote sessions span a hub crash and an SSH outage.
// An unrelated worker can finish while a dependent task waits for the owner.
func TestCompiledConcurrentSSHRecovery(t *testing.T) {
	bin := binary(t)
	if os.Getenv("CATDORI_SSH_TEST") != "1" {
		t.Skip("set CATDORI_SSH_TEST=1 to exercise multiple loopback workers")
	}
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		select {
		case <-release:
		case <-t.Context().Done():
		case <-time.After(200 * time.Second):
		}
		return omptest.Reply{Text: "checked from a remote worker"}
	})
	defer unblock()
	var roots [3]string
	for i := range roots {
		roots[i] = temp(t)
		must(t, os.Mkdir(filepath.Join(roots[i], fmt.Sprintf("project%d", i)), 0700))
	}
	servers := workertest.NewSSHCluster(t, bin, roots[:], provider.AgentDir)
	s := launch(t, bin)
	var projects [3]hub.Project
	var workers [3]hub.Worker
	var tasks [4]hub.Task
	owner := map[string]string{}
	for i := range workers {
		host := servers[i].Alias
		subdir := fmt.Sprintf("project%d", i)
		s.call("POST", "projects", map[string]string{"name": subdir, "path": subdir}, &projects[i], "")
		s.call("POST", "workers", map[string]any{"name": host, "host": host, "root": roots[i], "slots": 1, "weight": i + 1, "projects": []string{projects[i].ID}}, &workers[i], "")
		owner[projects[i].ID] = workers[i].ID
		s.call("POST", "tasks", request(projects[i].ID, "question", "Check the project status."), &tasks[i], fmt.Sprintf("unique-%d", i))
	}
	follow := request(projects[0].ID, "question", "After the first job completes, verify the result.")
	follow.Dependencies = []string{tasks[0].ID}
	follow.Priority = 100
	s.call("POST", "tasks", follow, &tasks[3], "dependent")
	s.await("three concurrent OMP requests", func(x hub.Snapshot) bool {
		running := 0
		if len(x.Tasks) != 4 {
			return false
		}
		for _, j := range x.Tasks {
			if j.ID == tasks[3].ID && j.Attempts > 0 {
				t.Fatal("dependency not satisfied")
			}
			if j.Status == hub.Running && owner[j.ProjectID] == j.WorkerID {
				running++
			}
		}
		return running == 3 && provider.Count() == 3
	})
	t.Log("Three actual OMP processes reached the model before any response. The higher-priority dependent job had zero attempts.")
	servers[0].Stop()
	s.crash()
	s.start()
	s.await("first worker disconnected", func(x hub.Snapshot) bool { return hasEvent(x, tasks[0].ID, "worker.reconcile") })
	unblock()
	s.await("other projects finish", func(x hub.Snapshot) bool {
		done := 0
		for _, j := range x.Tasks {
			if j.ID == tasks[3].ID && j.Attempts > 0 {
				t.Fatal("dependent task bypassed disconnected owner")
			}
			if j.Status == hub.Completed {
				done++
			}
		}
		return done == 2 && provider.Count() == 3 && len(x.Usage) == 2
	})
	t.Log("Hub process killed and relaunched. Two unaffected projects completed while the first SSH server was offline.")
	servers[0].Start()
	s.call("POST", "workers/"+workers[0].ID+"/probe", nil, nil, "")
	end := s.await("restored worker and dependent result", func(x hub.Snapshot) bool {
		if len(x.Tasks) != 4 {
			return false
		}
		for _, j := range x.Tasks {
			if j.Status != hub.Completed {
				return false
			}
		}
		return true
	})
	for _, j := range end.Tasks {
		if j.WorkerID != owner[j.ProjectID] || j.Attempts != 1 || j.Result != "checked from a remote worker" {
			t.Fatal("ownership, retry or result", j.ID)
		}
	}
	for _, u := range end.Usage {
		if u.WorkerID != owner[u.ProjectID] {
			t.Fatal("usage ownership")
		}
	}
	if provider.Count() != 4 || len(end.Usage) != 4 || len(end.Sessions) != 4 || !hasEvent(end, tasks[0].ID, "worker.recovered") {
		t.Fatal("recovery or accounting mismatch")
	}
	t.Logf("After reconnect: 3 SSH workers, 3 scoped projects, 4 completed tasks, 4 attempts, %d model requests, %d usage rows.", provider.Count(), len(end.Usage))
	s.shutdown()
}
