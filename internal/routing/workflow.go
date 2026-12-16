package routing

import (
	"fmt"
	"slices"
	"strings"
)

// The native names below are public words, not RPC customType values.
// In particular OMP calls the notice for workflowz "workflow-notice".
type workflow struct {
	name, description string
	tools             []string
	native            string // paired OMP keyword for a Superkit specialist
}

// Keep this list in sync with docs/analysis/superkit.md and the real RPC tests.
// The Go layer knows what must be observed. Only the OMP adapter translates
// trusted protocol messages into names. A model's prose is never proof.
var catalog = []workflow{
	{"ultrathink", "Ask OMP for deeper reasoning within the model's supported effort range.", nil, ""},
	{"orchestrate", "Delegate independent work through OMP subagents.", []string{"task"}, ""},
	{"workflowz", "Combine OMP tasks with the evaluation kernel.", []string{"task", "eval"}, ""},
	{"jevify", "Classify a batch with the OMP evaluation kernel's judge helper.", []string{"eval"}, ""},
	{"super", "Apply Superkit's goal policy to this task.", nil, ""},
	{"superstack", "Route through Superkit's session-specific skill selection.", nil, ""},
	{"super-plan", "Prepare a plan with Superkit and OMP reasoning. No implementation requested.", nil, "ultrathink"},
	{"super-run", "Execute the authorized plan using Superkit and OMP subagents.", nil, "orchestrate"},
	{"super-research", "Research with a source ledger in doc/super-research/.", nil, "workflowz"},
	{"super-graph", "Track dependencies and evidence under doc/super-graph/.", nil, "workflowz"},
}

func lookup(name string) (workflow, bool) {
	for _, w := range catalog {
		if name == w.name {
			return w, true
		}
	}
	return workflow{}, false
}

// Workflows returns canonical wire names in UI order. The empty string (auto)
// and "none" (do not add a workflow) are selection controls, not workflows.
func Workflows() []string {
	names := make([]string, 0, len(catalog))
	for _, w := range catalog {
		names = append(names, w.name)
	}
	return names
}

func Description(name string) string {
	w, _ := lookup(name)
	return w.description
}

// NeedsSuperkit is distinct from the set of active OMP tools.
func NeedsSuperkit(name string) bool {
	w, ok := lookup(name)
	return ok && strings.HasPrefix(w.name, "super")
}

// Requirements returns all native tools necessary for activation, including
// those of a specialist's paired keyword. Always returns a non-nil slice.
func Requirements(name string) []string {
	w, _ := lookup(name)
	if w.native != "" {
		w, _ = lookup(w.native)
	}
	return append([]string{}, w.tools...)
}

// leadingWorkflow accepts an explicit invocation at the start of the request.
// Do not promote a mention inside a quote, tool result or path into a command.
func leadingWorkflow(text string) (name, rest string) {
	input := strings.TrimSpace(text)
	idx := strings.IndexAny(input, " \r\n\t")
	if idx == -1 {
		idx = len(input)
	}
	token := strings.TrimPrefix(input[:idx], "/")
	if _, ok := lookup(token); !ok {
		return "", text
	}
	return token, strings.TrimSpace(input[idx:])
}

// ApplyWorkflow puts the invocation at the RPC input boundary, ahead of even
// the role instructions. It is safe to call again while resuming a saved job.
// The Hub does not alter the original request stored in the task registry.
func ApplyWorkflow(name, prompt string) string {
	w, ok := lookup(name)
	if !ok {
		return prompt
	}
	if lead, rest := leadingWorkflow(prompt); lead == name {
		prompt = rest
	}
	prefix := name
	if w.native != "" {
		if lead, rest := leadingWorkflow(prompt); lead == w.native {
			prompt = rest
		}
		prefix += " " + w.native
	}
	return prefix + " " + strings.TrimSpace(prompt)
}

// ValidateProof enforces current-turn evidence before reporting activation.
// The caller must supply only the adapter's observations from this attempt.
// Activation proves neither a tool invocation nor successful completion.
func ValidateProof(name string, observed []string) error {
	if name == "" || name == "none" {
		return nil
	}
	w, ok := lookup(name)
	if !ok {
		return fmt.Errorf("unsupported workflow %q", name)
	}
	requiredProof := []string{name, w.native}
	// super-graph is independent. The other specialist commands also arm
	// SUPER and are only fully active when that policy was observed.
	if w.native != "" && name != "super-graph" {
		requiredProof = append(requiredProof, "super")
	}
	for _, required := range requiredProof {
		if required != "" && !slices.Contains(observed, required) {
			return fmt.Errorf("workflow %s missing OMP activation evidence for %s", name, required)
		}
	}
	return nil
}

func checkWorkflow(name string, in Input, readOnly bool) error {
	if name == "" {
		return nil
	}
	if _, ok := lookup(name); !ok {
		return fmt.Errorf("unsupported workflow %q", name)
	}
	if readOnly && name != "ultrathink" {
		return fmt.Errorf("workflow %s requires tools or extensions excluded from read-only sessions", name)
	}
	if NeedsSuperkit(name) && !in.Superkit {
		return fmt.Errorf("workflow %s requires enabled Superkit", name)
	}
	if in.Tools != nil {
		for _, t := range Requirements(name) {
			if !slices.Contains(in.Tools, t) {
				return fmt.Errorf("workflow %s requires OMP tool %s", name, t)
			}
		}
	}
	return nil
}
