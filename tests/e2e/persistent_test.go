package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

func TestCompiledPersistentProject(t *testing.T) {
	bin := binary(t)
	provider := omptest.Start(t, func(q omptest.Request) omptest.Reply {
		if q.Number == 1 {
			found := false
			for _, m := range q.Messages {
				if m.Role == "user" && strings.Contains(string(m.Content), "check the result") {
					found = true
				}
			}
			if !found {
				t.Error("verification goal missing for non-native model")
			}
			return omptest.Reply{Tool: "write", Args: map[string]any{"path": "proof.txt", "content": "verified"}}
		}
		return omptest.Reply{Text: "done"}
	})
	s := launch(t, bin)
	path := temp(t)
	var p hub.Project
	must(t, json.Unmarshal(s.cli("project", "add", "trusted", path, "--allow-model", omptest.Model, "--persistent", "--auto-approve"), &p))
	s.call("PATCH", "settings", map[string]any{"approval_mode": "always-ask"}, nil, "")
	s.shutdown()
	s.start()
	var saved hub.Project
	s.call("GET", "projects/"+p.ID, nil, &saved, "")
	if !saved.Persistent || !saved.AutoApprove {
		t.Fatal("saved project settings lost")
	}
	job := request(p.ID, "edit", "Create proof.txt.")
	job.Model, job.Thinking = "", ""
	var created hub.Task
	s.call("POST", "tasks", job, &created, "")
	final := s.await("persistent edit", func(state hub.Snapshot) bool {
		if len(state.Approvals) > 0 {
			t.Fatal("unexpected approval", state.Approvals)
		}
		return state.Tasks[0].ID == created.ID && state.Tasks[0].Status == hub.Completed
	})
	b, err := os.ReadFile(filepath.Join(path, "proof.txt"))
	if err != nil || strings.TrimSpace(string(b)) != "verified" || provider.Count() != 2 || created.Thinking != "persistent" || final.Sessions[0].Thinking == "persistent" || final.Settings.ApprovalMode != "always-ask" {
		t.Fatalf("unexpected result err=%v calls=%d task=%s effective=%s", err, provider.Count(), created.Thinking, final.Sessions[0].Thinking)
	}
	s.shutdown()
}
