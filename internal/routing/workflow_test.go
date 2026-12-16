package routing

import (
	"slices"
	"strings"
	"testing"
)

func TestWorkflowContract(t *testing.T) {
	tests := []struct {
		name, native string
		tools        []string
	}{
		{"ultrathink", "", nil}, {"orchestrate", "", []string{"task"}}, {"workflowz", "", []string{"task", "eval"}}, {"jevify", "", []string{"eval"}},
		{"super", "", nil}, {"superstack", "", nil}, {"super-plan", "ultrathink", nil},
		{"super-run", "orchestrate", []string{"task"}}, {"super-research", "workflowz", []string{"task", "eval"}}, {"super-graph", "workflowz", []string{"task", "eval"}},
	}
	if len(Workflows()) != len(tests) {
		t.Fatalf("unexpected workflows: %v", Workflows())
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			n := tc.name
			needsExtension := strings.HasPrefix(n, "super")
			if !slices.Contains(Workflows(), n) || Description(n) == "" || NeedsSuperkit(n) != needsExtension || !slices.Equal(Requirements(n), tc.tools) || Requirements(n) == nil {
				t.Fatal("incorrect metadata", n)
			}
			in := Input{Prompt: "/" + n + " inspect the repository", Superkit: true, Tools: []string{"task", "eval"}}
			d := Plan(in)
			if d.Error != "" || d.Workflow != n {
				t.Fatalf("invocation not recognized: %+v", d)
			}
			if needsExtension {
				noKit := in
				noKit.Superkit = false
				if d := Plan(noKit); d.Error == "" {
					t.Fatal("accepted missing Superkit")
				}
			}
			for i := range tc.tools {
				missing := in
				missing.Tools = slices.Delete(Requirements(n), i, i+1)
				if d := Plan(missing); d.Error == "" || !strings.Contains(d.Error, tc.tools[i]) {
					t.Fatal("accepted missing tool", tc.tools[i])
				}
			}
			prefix := n
			proof := []string{n}
			if tc.native != "" {
				prefix += " " + tc.native
				proof = append(proof, tc.native)
				if n != "super-graph" {
					if ValidateProof(n, proof) == nil {
						t.Fatal("missing policy accepted")
					}
					proof = append(proof, "super")
				}
				if ValidateProof(n, []string{n}) == nil || ValidateProof(n, []string{tc.native}) == nil {
					t.Fatal("partial proof accepted")
				}
			}
			for _, prompt := range []string{in.Prompt, "inspect the repository", "\n  inspect the repository  ", prefix + " inspect the repository"} {
				applied := ApplyWorkflow(n, prompt)
				if applied != prefix+" inspect the repository" || ApplyWorkflow(n, applied) != applied {
					t.Errorf("unexpected prompt %q", applied)
				}
			}
			if err := ValidateProof(n, proof); err != nil {
				t.Fatal(err)
			}
			for _, fake := range [][]string{nil, {"message: " + n}, {" " + n}, {"<omp-" + n + "-pointer>"}, {n + "-notice"}} {
				if ValidateProof(n, fake) == nil {
					t.Fatalf("accepted non-evidence %v", fake)
				}
			}
		})
	}
}

func TestWorkflowNoAccidentalPromotion(t *testing.T) {
	for _, s := range []string{
		"please describe super", "`workflowz`", "super-graph.md", "path/to/ultrathink", "orchestrate()",
		"\n> super-plan x", "\"super-run\" x", "/skill:super x", "superficial explanation", "super-run:example", "superstack/off",
	} {
		if d := Plan(Input{Prompt: s}); d.Error != "" || d.Workflow != "" {
			t.Fatalf("promoted %q into %+v", s, d)
		}
	}
	if ValidateProof("other", []string{"other"}) == nil {
		t.Fatal("unrecognized proof")
	}
	for _, w := range []string{"", "none"} {
		if ValidateProof(w, nil) != nil || ApplyWorkflow(w, "abc") != "abc" {
			t.Fatal("ordinary input changed")
		}
	}
	list := Workflows()
	list[0] = "modified"
	reqs := Requirements("orchestrate")
	reqs[0] = "modified"
	if Workflows()[0] == "modified" || Requirements("orchestrate")[0] == "modified" {
		t.Fatal("shared catalog mutated")
	}
}
