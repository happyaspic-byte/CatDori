package routing

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestBilingualIntent(t *testing.T) {
	for _, test := range []struct {
		prompt, kind, role string
		readonly           bool
	}{
		{"How do I migrate the database?", "question", "lead", true},
		{"Are you there?", "question", "lead", true},
		{"현재 API를 설명해 줘", "question", "lead", true},
		{"Fix the typo in README.md", "edit", "documentation", false},
		{"한 파일의 스타일 오타 수정", "edit", "worker", false},
		{"Change a comment in app.go", "edit", "worker", false},
		{"Add an endpoint to the backend API", "development", "backend", false},
		{"React 화면 추가", "development", "frontend", false},
		{"Build the preview module", "development", "worker", false},
		{"Refactor the frontend", "refactor", "frontend", false},
		{"대규모 리팩터링", "refactor", "worker", false},
		{"Investigate the repository", "analysis", "researcher", true},
		{"프로젝트 구조 분석", "analysis", "researcher", true},
		{"Port the service from Python to Go", "migration", "worker", false},
		{"언어 마이그레이션 수행", "migration", "worker", false},
		{"Optimize latency in the API", "performance", "backend", false},
		{"데이터베이스 성능 최적화", "performance", "backend", false},
		{"Run the regression tests", "test", "tester", false},
		{"테스트 실행", "test", "tester", false},
		{"Review the migration", "review", "reviewer", true},
		{"코드 리뷰", "review", "reviewer", true},
		{"Autonomous development of the server", "autonomous", "lead", false},
		{"장기 자율 개발", "autonomous", "lead", false},
		{"Review only. Do not edit.", "review", "reviewer", true},
		{"분석만 하고 파일을 건드리지 마", "analysis", "researcher", true},
	} {
		t.Run(test.prompt, func(t *testing.T) {
			d := Plan(Input{Prompt: test.prompt, Agents: 1})
			if d.Error != "" || d.Kind != test.kind || len(d.Steps) != 1 || d.Steps[0].Role != test.role || d.Steps[0].ReadOnly != test.readonly {
				t.Fatalf("got %+v", d)
			}
		})
	}
}

func TestPlanScopesAndStages(t *testing.T) {
	for _, tc := range []struct {
		prompt string
		steps  []string
		stages []int
		writer int
	}{
		{"long running autonomous development", []string{"architect", "planner", "lead", "reviewer"}, []int{0, 0, 1, 2}, 2},
		{"analysis of the entire project", []string{"researcher", "architect", "lead"}, []int{0, 0, 1}, -1},
		{"optimize database latency", []string{"researcher", "backend", "reviewer"}, []int{0, 1, 2}, 1},
		{"fix typo in the docs", []string{"documentation"}, []int{0}, 0},
		{"What is the architecture?", []string{"lead"}, []int{0}, -1},
	} {
		d := Plan(Input{Prompt: tc.prompt})
		if d.Error != "" || len(d.Steps) != len(tc.steps) {
			t.Fatalf("%s: %+v", tc.prompt, d)
		}
		for idx, s := range d.Steps {
			if s.Role != tc.steps[idx] || s.Stage != tc.stages[idx] || s.ReadOnly == (idx == tc.writer) || s.Instruction == "" {
				t.Fatalf("%s step %d: %+v", tc.prompt, idx, s)
			}
		}
	}
	i := Input{Prompt: "ordinary development", DependencyCount: 4}
	d := Plan(i)
	if !d.Heavy || len(d.Steps) != 3 {
		t.Fatalf("expected review for wide dependencies: %+v", d)
	}
	i.DependencyCount = 0
	i.Prompt = strings.Repeat("x", 1201)
	if d := Plan(i); !d.Heavy {
		t.Fatalf("long input should raise estimate: %+v", d)
	}
}

func TestEffortAndBudget(t *testing.T) {
	i := Input{Prompt: "Refactor backend across entire project", Roles: map[string]Role{
		"backend":  {Model: "custom/route-A", Thinking: "medium", Failover: []string{"", "custom/route-B", "custom/route-A", "custom/route-B", "local/custom"}},
		"reviewer": {Model: "custom/auditor", Thinking: "high"},
	}}
	d := Plan(i)
	if d.Error != "" || len(d.Steps) != 4 {
		t.Fatal(d)
	}
	writer := d.Steps[2]
	if writer.Model != "custom/route-A" || writer.Thinking != "medium" || !slices.Equal(writer.Failover, []string{"custom/route-B", "local/custom"}) ||
		d.Steps[3].Model != "custom/auditor" {
		t.Fatalf("role policies: %+v", d)
	}
	writer.Failover[0] = "changed"
	if i.Roles["backend"].Failover[1] != "custom/route-B" {
		t.Fatal("shared failover state")
	}
	i.Model = "mine/now"
	i.Thinking = "off"
	if step := Plan(i).Steps[2]; step.Model != "mine/now" || step.Thinking != "off" {
		t.Fatalf("explicit override ignored: %+v", step)
	}
	i.Roles = nil
	i.Model = ""
	i.Thinking = ""
	i.EstimateUSD = 2
	i.BudgetUSD = 3
	i.Tools = []string{"task", "eval"}
	d = Plan(i)
	if len(d.Steps) != 1 || d.Steps[0].ReadOnly || !d.Heavy || d.Workflow != "" || d.Steps[0].Thinking != "low" || !strings.Contains(d.Reason, "cost") {
		t.Fatalf("cost pressure: %+v", d)
	}
	i.BudgetUSD = 0.1
	if d := Plan(i); d.Error != "" || len(d.Steps) != 1 {
		t.Fatal("plan should survive until budget gate", d)
	}
	i.BudgetUSD = 10
	if d := Plan(i); d.Workflow != "orchestrate" || len(d.Steps) != 2 || !d.Steps[1].ReadOnly {
		t.Fatal(d)
	}
	i.Superkit = true
	if d := Plan(i); d.Workflow != "superstack" || len(d.Steps) != 4 {
		t.Fatal(d)
	}
	i.SuperkitUnavailable = true
	if d := Plan(i); d.Workflow != "orchestrate" {
		t.Fatal("automatic workflow must fall back to native OMP", d)
	}
	i.Workflow = "superstack"
	if d := Plan(i); d.Workflow != "superstack" {
		t.Fatal("explicit request must wait for Superkit", d)
	}
	i.Workflow = "none"
	if d := Plan(i); d.Workflow != "" || d.Steps[2].Workflow != "" {
		t.Fatal(d)
	}
	i.Workflow = "ultrathink"
	if d := Plan(i); d.Steps[2].Thinking != "auto" {
		t.Fatal(d)
	}
}

func TestDecisionsRejectInvalidInputs(t *testing.T) {
	for _, in := range []Input{
		{}, {Prompt: " \t "}, {Prompt: "x", Kind: "other"}, {Prompt: "x", Agents: -1}, {Prompt: "x", DependencyCount: -1},
		{Prompt: "x", BudgetUSD: math.NaN()}, {Prompt: "x", EstimateUSD: math.Inf(1)}, {Prompt: "x", EstimateUSD: -1},
		{Prompt: "x", Workflow: "other"}, {Prompt: "/superstack off", Superkit: true}, {Prompt: "/super"},
		{Prompt: "x", Kind: "question", Workflow: "orchestrate"}, {Prompt: "x", Kind: "review", Workflow: "super", Superkit: true},
		{Prompt: "x", Workflow: "super-run"}, {Prompt: "x", Workflow: "workflowz", Tools: []string{"task"}},
		{Prompt: "x", Workflow: "jevify", Tools: []string{}},
		{Prompt: "super-research investigate in read-only mode", Superkit: true},
		{Prompt: "super-graph investigate in read-only mode", Superkit: true},
		{Prompt: "수정 없이 분석만", Workflow: "super-run", Superkit: true},
	} {
		if d := Plan(in); d.Error == "" || len(d.Steps) > 0 {
			t.Fatalf("accepted %+v as %+v", in, d)
		}
	}
}

func TestPlanGraphInvariants(t *testing.T) {
	for _, kind := range Kinds() {
		for _, w := range append(Workflows(), "", "none") {
			for n := 0; n <= 5; n++ {
				in := Input{Prompt: "Implement the requested work", Kind: kind, Workflow: w, Agents: n, Superkit: true, Tools: []string{"task", "eval"}, DependencyCount: 5}
				d := Plan(in)
				strict := kind == "question" || kind == "review"
				if strict && w != "" && w != "none" && w != "ultrathink" {
					if d.Error == "" {
						t.Fatalf("expected restriction for %+v", in)
					}
					continue
				}
				if d.Error != "" || len(d.Steps) == 0 || n > 0 && len(d.Steps) > n || d.MemoryMB <= 0 || d.DiskMB <= 0 ||
					d.Kind != kind || d.Steps[0].Stage != 0 || d.Reason == "" {
					t.Fatalf("%+v: %+v", in, d)
				}
				writers, invocations, stage := 0, 0, 0
				for idx, s := range d.Steps {
					if s.Stage < stage || s.Stage > stage+1 || !slices.Contains(Roles(), s.Role) || s.Thinking == "" {
						t.Fatal(d)
					}
					stage = s.Stage
					if !s.ReadOnly {
						writers++
						if idx > 0 && d.Steps[idx-1].Stage == stage || idx+1 < len(d.Steps) && d.Steps[idx+1].Stage == stage {
							t.Fatal("writer overlaps", d)
						}
					}
					if s.Workflow != "" {
						invocations++
						if d.Workflow != s.Workflow {
							t.Fatal(d)
						}
					}
				}
				if writers > 1 || strict && writers > 0 || d.Workflow != "" && invocations != 1 {
					t.Fatal(d)
				}
				if !reflect.DeepEqual(d, Plan(in)) {
					t.Fatal("plan is not reproducible")
				}
				if _, err := json.Marshal(d); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func BenchmarkPlan(b *testing.B) {
	i := Input{Prompt: "Refactor backend across the entire project and preserve regressions.", Superkit: true, Agents: 4}
	b.ReportAllocs()
	for b.Loop() {
		if d := Plan(i); d.Error != "" {
			b.Fatal(d)
		}
	}
}
