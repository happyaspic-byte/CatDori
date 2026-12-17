package e2e

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// Exercise the CLI, persistence, worker catalog and read-only OMP process
// together. A restart and a different project must not reset the rotation.
func TestCompiledProjectModels(t *testing.T) {
	bin := binary(t)
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		return omptest.Reply{Text: r.Model}
	})
	s := launch(t, bin)
	create := func(name string, ids ...string) hub.Project {
		args := []string{"project", "add", name, temp(t)}
		for _, id := range ids {
			args = append(args, "--allow-model", id)
		}
		var p hub.Project
		must(t, json.Unmarshal(s.cli(args...), &p))
		if !slices.Equal(p.AllowedModels, ids) {
			t.Fatal("CLI lost project models")
		}
		return p
	}
	first := create("first", omptest.ReasoningModel, omptest.Model)
	second := create("second", omptest.ReasoningModel)
	ask := func(p hub.Project, want string) {
		t.Helper()
		job := request(p.ID, "question", "Name this model")
		job.Model = ""
		var task hub.Task
		s.call("POST", "tasks", job, &task, "")
		final := s.await("project model selection", func(state hub.Snapshot) bool {
			return state.Tasks[0].ID == task.ID && state.Tasks[0].Status == hub.Completed
		})
		got := final.Tasks[0].Result
		if "catdori-test/"+got != want || final.Sessions[0].Model != want || final.Usage[0].Model != want {
			t.Fatalf("project %s model=%q session=%q usage=%q, want %q", p.Name, got, final.Sessions[0].Model, final.Usage[0].Model, want)
		}
	}
	ask(first, omptest.ReasoningModel)
	s.shutdown()
	s.start()
	ask(second, omptest.ReasoningModel)
	ask(first, omptest.Model)
	if provider.Count() != 3 {
		t.Fatal("unexpected provider request count", provider.Count())
	}
	s.shutdown()
}
