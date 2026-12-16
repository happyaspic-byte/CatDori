package routing

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

const heavyMB = 1536

// Plan turns a request into a small, deterministic staged graph. It does not
// call OMP or allocate a worker. Admission applies current host data later.
func Plan(in Input) Decision {
	if strings.TrimSpace(in.Prompt) == "" {
		return Decision{Error: "a task needs a non-empty prompt"}
	}
	if in.Agents < 0 || in.DependencyCount < 0 || in.BudgetUSD < 0 || in.EstimateUSD < 0 ||
		math.IsNaN(in.BudgetUSD+in.EstimateUSD) || math.IsInf(in.BudgetUSD+in.EstimateUSD, 0) {
		return Decision{Error: "invalid planning limits"}
	}
	lead, body := leadingWorkflow(in.Prompt)
	request := strings.ToLower(strings.TrimSpace(in.Workflow))
	switch request {
	case "", "auto":
		request = lead
	case "none":
		request = ""
	}
	if lead != "" && (body == "" || lead == "superstack" && body == "off") {
		return Decision{Error: "a workflow invocation needs a task"}
	}
	i := parseIntent(body)
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" || kind == "auto" {
		kind = i.kind()
		if kind != "review" && kind != "question" && !(kind == "analysis" && i.readOnly()) {
			switch request {
			case "super-plan", "super-research":
				kind = "analysis"
			case "super-graph":
				kind = "autonomous"
			}
		}
	}
	if !slices.Contains(Kinds(), kind) {
		return Decision{Error: "unsupported task kind"}
	}

	// Neither prose nor an extension selection may elevate an independent
	// review or a simple question. Explicit analytical workflows can require
	// filesystem artifacts (research ledger, graph) and broader OMP tools.
	strict := kind == "question" || kind == "review" || kind == "analysis" && i.readOnly()
	if err := checkWorkflow(request, in, strict); err != nil {
		return Decision{Error: err.Error()}
	}
	readonly := strict || kind == "analysis" && (request == "" || request == "ultrathink")
	broad := in.DependencyCount >= 3 || len([]rune(i.raw)) > 1200 || i.has("all modules", "large scale", "entire project", "codebase", "repository wide", "대규모", "전체 프로젝트", "저장소 전체")
	heavy := kind == "migration" || kind == "refactor" || kind == "performance" || kind == "autonomous" ||
		(broad && !strict && kind != "edit") || request == "super-graph" || request == "super-research"
	maxSteps := in.Agents
	if maxSteps == 0 {
		maxSteps = 4
	}
	tight := false
	if in.BudgetUSD > 0 && in.EstimateUSD > 0 {
		// Even an unaffordable task needs a plan. Leave it queued for the
		// Hub's budget gate rather than silently dropping the task.
		affordable := in.BudgetUSD / in.EstimateUSD
		// Decimal USD fractions can make a whole slot one ULP too small.
		affordable = math.Nextafter(affordable, math.Inf(1))
		if affordable < float64(maxSteps) {
			maxSteps = max(1, int(affordable))
		}
		tight = affordable < 2
	}
	if request == "" && !readonly && !strings.EqualFold(strings.TrimSpace(in.Workflow), "none") && !tight {
		switch {
		case in.Superkit && !in.SuperkitUnavailable && heavy:
			request = "superstack"
		case heavy && maxSteps > 1 && slices.Contains(in.Tools, "task"):
			request = "orchestrate"
		}
	}

	d := Decision{Kind: kind, Workflow: request, Heavy: heavy, MemoryMB: 768, DiskMB: 512}
	switch {
	case heavy:
		d.MemoryMB, d.DiskMB = heavyMB, heavyDiskMB
	case readonly:
		d.MemoryMB, d.DiskMB = 384, 128
	case kind == "test":
		d.MemoryMB, d.DiskMB = 1024, 768
	case kind == "edit":
		d.MemoryMB, d.DiskMB = 512, 256
	}

	// Auxiliary work always precedes the principal step, except the
	// independent reviewer. A single principal owns any writable checkout.
	main := i.developer()
	var advisors []string
	switch kind {
	case "question":
		main = "lead"
	case "analysis":
		main = "researcher"
		if broad || in.Agents > 1 {
			advisors = []string{"researcher", "architect"}
			main = "lead"
		}
	case "test":
		main = "tester"
	case "review":
		main = "reviewer"
	case "migration", "refactor":
		advisors = []string{"architect", "planner"}
	case "performance":
		advisors = []string{"researcher"}
	case "autonomous":
		main = "lead"
		advisors = []string{"architect", "planner"}
	case "development":
		if broad || in.Agents > 1 {
			advisors = []string{"planner"}
		}
	}
	switch request {
	case "super-plan":
		main = "planner"
	case "super-research":
		main = "researcher"
	case "super-graph":
		main = "lead"
	}
	if slices.Contains(Requirements(request), "task") {
		// Native delegation already has a coordinator. Avoid multiplying
		// planning fan-out in both OMP and the Hub.
		advisors = nil
	}
	review := !readonly && heavy && maxSteps > 1 && request != "super-plan"
	slots := maxSteps - 1
	if review {
		slots--
	}
	stage := 0
	for _, role := range advisors[:min(slots, len(advisors))] {
		d.Steps = append(d.Steps, step(in, role, stage, true, "", "medium"))
	}
	if len(d.Steps) > 0 {
		stage++
	}
	effort := "medium"
	switch {
	case request == "ultrathink" || request == "super-plan":
		effort = "auto"
	case kind == "question" || kind == "edit" || tight:
		effort = "low"
	case heavy || kind == "review":
		effort = "high"
	}
	d.Steps = append(d.Steps, step(in, main, stage, readonly, request, effort))
	if review || in.RequireReview && !readonly {
		d.Steps = append(d.Steps, step(in, "reviewer", stage+1, true, "", "high"))
	}
	d.Reason = fmt.Sprintf("%s · %s · %d agents · %d MiB per slot · %d dependencies", kind, cmp.Or(request, "OMP"), len(d.Steps), d.MemoryMB, in.DependencyCount)
	if tight {
		d.Reason += " · cost constrained"
	}
	return d
}

func step(in Input, role string, stage int, readonly bool, workflow, effort string) Step {
	policy := in.Roles[role]
	s := Step{Stage: stage, Role: role, ReadOnly: readonly, Workflow: workflow,
		Model: cmp.Or(in.Model, policy.Model), Thinking: cmp.Or(in.Thinking, policy.Thinking, effort),
		Instruction: instructions[role]}
	for _, m := range policy.Failover {
		if m != "" && m != s.Model && !slices.Contains(s.Failover, m) {
			s.Failover = append(s.Failover, m)
		}
	}
	if role == "lead" && !readonly {
		s.Instruction += " Execute the authorized work and verify the result within the requested scope."
	}
	if readonly {
		s.Instruction += " Read only. Do not change files or run commands."
	}
	if workflow == "super-plan" {
		s.Instruction += " Deliver the plan only. Do not implement product changes."
	}
	return s
}

var instructions = map[string]string{
	"lead":          "Synthesize the available evidence and answer the request. Respect dependency order and identify checks still needed.",
	"architect":     "Map affected interfaces, invariants and dependencies. Identify conflicting writes and compatibility risks.",
	"planner":       "Prepare the smallest ordered implementation and verification plan that meets the request.",
	"researcher":    "Investigate the project and cite concrete file or source evidence. State uncertainties.",
	"backend":       "Implement the requested backend changes within scope. Verify data integrity and contracts.",
	"frontend":      "Implement the requested interface changes within scope. Verify behavior, accessibility and responsive layouts.",
	"worker":        "Complete the requested work within scope. Verify results and report evidence and remaining limitations.",
	"reviewer":      "Review independently. Check the actual files against the request and identify actionable defects with evidence.",
	"tester":        "Exercise the requested behavior and report commands, results and any untested cases. Change tests only when requested.",
	"documentation": "Update the requested documentation and check instructions and examples against the project.",
}
