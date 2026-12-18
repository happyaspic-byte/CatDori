package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// A real writer removes two large text fixtures. A short model response
// generates a diff too large for a single independent review. The second
// part initially fails and must resume without replaying the first or writer.
func TestCompiledLargeReview(t *testing.T) {
	bin := binary(t)
	part := regexp.MustCompile("CATDORI_PART_APPROVE [a-f0-9]{40} ([12])/2 [a-f0-9]{64}")
	final := regexp.MustCompile("CATDORI_APPROVE [a-f0-9]{40}")
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		switch r.Number {
		case 1, 2:
			return omptest.Reply{Tool: "write", Args: map[string]any{"path": []string{"alpha.txt", "beta.txt"}[r.Number-1], "content": "updated\n"}}
		case 3:
			return omptest.Reply{Text: "writer-private-handoff"}
		}
		var body string
		for _, m := range r.Messages {
			if m.Role == "user" {
				body += string(m.Content)
			}
		}
		if strings.Contains(body, "writer-private-handoff") {
			t.Error("independent reviewer received writer output")
		}
		if match := part.FindStringSubmatch(body); match != nil {
			first := match[1] == "1"
			if first != strings.Contains(body, "-alpha line") || first == strings.Contains(body, "-beta line") {
				t.Error("review contexts mixed or missing")
			}
			if r.Number == 5 {
				return omptest.Reply{Text: "please double-check\nCATDORI_REJECT"}
			}
			return omptest.Reply{Text: "checked-section-" + match[1] + "\n" + match[0]}
		}
		if verdict := final.FindString(body); verdict != "" && strings.Contains(body, "checked-section-1") && strings.Contains(body, "checked-section-2") && strings.Contains(body, "alpha.txt") && strings.Contains(body, "beta.txt") {
			return omptest.Reply{Text: "cross-file analysis\n" + verdict}
		}
		t.Errorf("unexpected review request %d", r.Number)
		return omptest.Reply{Text: "CATDORI_REJECT"}
	})
	dir := temp(t)
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "CatDori tests")
	git(t, dir, "config", "user.email", "tests@example.invalid")
	for _, name := range []string{"alpha", "beta"} {
		must(t, os.WriteFile(filepath.Join(dir, name+".txt"), []byte(strings.Repeat(name+" line with original text\n", 2100)), 0600))
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "--no-gpg-sign", "-qm", "seed")
	base := git(t, dir, "rev-parse", "HEAD")
	// The optional v1.1.1 fixture exercises an in-place upgrade from the
	// historic hard stop. Regular integration runs start on the new binary.
	first := bin
	if previous := os.Getenv("CATDORI_PREVIOUS_BINARY"); previous != "" {
		var err error
		first, err = filepath.Abs(previous)
		must(t, err)
	}
	s := launch(t, first)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "review", "path": dir, "worktree": true, "auto_approve": true, "allowed_models": []string{omptest.Model}, "base": "main", "test": []string{"git", "grep", "-q", "^updated$", "--", "alpha.txt"}}, &p, "")
	job := request(p.ID, "edit", "Simplify both alpha and beta fixtures.")
	job.AgentCount = 1
	var task hub.Task
	s.call("POST", "tasks", job, &task, "")
	if first != bin {
		legacy := s.await("v1.1.1 review limit", func(state hub.Snapshot) bool {
			return state.Tasks[0].Status == hub.Failed || state.Tasks[0].Status == hub.Completed
		}).Tasks[0]
		if legacy.Commit == "" || !strings.Contains(legacy.Reason, "review diff exceeds 96 KiB") || provider.Count() != 3 {
			t.Fatalf("expected legacy review limit: %s (%d calls)", legacy.Reason, provider.Count())
		}
		s.shutdown()
		s.bin = bin
		s.start()
		s.call("POST", "tasks/"+task.ID+"/retry", nil, nil, "")
		task.Commit = legacy.Commit
	}
	failed := s.await("second part rejection", func(state hub.Snapshot) bool {
		return state.Tasks[0].Status == hub.Failed || state.Tasks[0].Status == hub.Completed
	}).Tasks[0]
	if failed.Status != hub.Failed || failed.Commit == "" || provider.Count() != 5 || !strings.Contains(failed.Reason, "2/2") {
		t.Fatalf("expected second-part rejection after a committed edit, got %s %s (%d calls)", failed.Status, failed.Reason, provider.Count())
	}
	if task.Commit != "" && task.Commit != failed.Commit {
		t.Fatal("upgrade replaced the original writer commit")
	}
	inspect := func(approved int, complete bool) {
		t.Helper()
		var info struct {
			Writer bool                `json:"writer_committed"`
			Test   bool                `json:"test_matches_commit"`
			Review bool                `json:"review_matches_commit"`
			Plan   *hub.ReviewProgress `json:"review_progress"`
			Tree   *gitops.Inspection  `json:"worktree"`
		}
		must(t, json.Unmarshal(s.cli("task", "inspect", task.ID), &info))
		if !info.Writer || !info.Test || info.Review != complete || info.Plan == nil || info.Plan.Parts != 2 ||
			info.Plan.Approved != approved || info.Plan.Complete != complete || info.Tree == nil ||
			info.Tree.Head != failed.Commit || info.Tree.Base != base || info.Tree.ChangedFiles != 2 {
			t.Fatalf("inspection disagrees with review: %+v plan=%+v tree=%+v", info, info.Plan, info.Tree)
		}
		var path string
		must(t, json.Unmarshal(s.cli("task", "inspect", task.ID, "--path"), &path))
		if path != info.Tree.Path || git(t, path, "rev-parse", "HEAD") != failed.Commit {
			t.Fatal("inspect --path did not identify the task checkout")
		}
	}
	inspect(1, false)
	var evidence struct {
		Review string `json:"review_sha"`
		Test   string `json:"test_sha"`
	}
	s.call("GET", "tasks/"+task.ID+"/evidence", nil, &evidence, "")
	if evidence.Review != "" || evidence.Test != failed.Commit {
		t.Fatalf("premature approval or missing tests: %+v", evidence)
	}
	s.shutdown()
	s.start()
	s.call("POST", "tasks/"+task.ID+"/retry", nil, nil, "")
	done := s.await("remaining review and final cross-file check", func(state hub.Snapshot) bool {
		return state.Tasks[0].Status == hub.Completed
	}).Tasks[0]
	s.call("GET", "tasks/"+task.ID+"/evidence", nil, &evidence, "")
	if provider.Count() != 7 || done.Commit != failed.Commit || done.Result != "writer-private-handoff" || evidence.Review != done.Commit || evidence.Test != done.Commit || git(t, dir, "rev-parse", "HEAD") != base {
		t.Fatalf("unexpected recovery: calls=%d commit=%s evidence=%+v", provider.Count(), done.Commit, evidence)
	}
	inspect(2, true)
	s.shutdown()
}
