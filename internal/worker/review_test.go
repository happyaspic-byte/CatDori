package worker

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
)

func TestReviewProtocol(t *testing.T) {
	j := Job{ID: "attempt", TaskID: "task", Dir: "repo", Mode: "review", ReadOnly: true, SHA: strings.Repeat("c", 40)}
	legacy, err := json.Marshal(j)
	if err != nil || strings.Contains(string(legacy), "review_part") {
		t.Fatal("legacy request identity changed")
	}
	plan := gitops.ReviewPlan{Parts: []string{"first diff", "second diff"}, Bytes: 130000, Digest: strings.Repeat("a", 64), Summary: "change index"}
	if _, txt, err := reviewPrompt(j, plan); err == nil || txt != "" {
		t.Fatal("sent partial diff to legacy hub")
	}
	small := gitops.ReviewPlan{Parts: []string{"single"}}
	if p, txt, err := reviewPrompt(j, small); err != nil || p != nil || txt != "single" {
		t.Fatal("legacy single review altered")
	}
	j.ReviewPart = &ReviewPart{}
	if p, txt, err := reviewPrompt(j, small); err != nil || p != nil || !strings.Contains(txt, "CATDORI_APPROVE "+j.SHA) {
		t.Fatal("missing single-turn verdict")
	}
	for n := 1; n <= 3; n++ {
		want := ReviewPart{Number: n, Parts: 2, Bytes: plan.Bytes, Digest: plan.Digest}
		if n > 1 {
			j.ReviewPart = &want
		}
		p, txt, err := reviewPrompt(j, plan)
		if err != nil || p == nil || *p != want || (strings.Contains(txt, "CATDORI_APPROVE "+j.SHA) != (n == 3)) ||
			strings.Contains(txt, "first diff") != (n == 1) || strings.Contains(txt, "second diff") != (n == 2) ||
			strings.Contains(txt, "change index") != (n == 3) || strings.Contains(txt, want.PartVerdict(j.SHA)) != (n < 3) {
			t.Fatalf("wrong content or verdict for turn %d", n)
		}
	}
	stale := plan
	stale.Digest = strings.Repeat("b", 64)
	for _, replacement := range []gitops.ReviewPlan{small, stale} {
		if p, txt, err := reviewPrompt(j, replacement); err == nil || txt != "" || p != nil {
			t.Fatal("reviewed a different plan")
		}
	}
}

func TestInvalidReviewRequest(t *testing.T) {
	j := Job{ID: "attempt", TaskID: "task", Dir: t.TempDir(), Mode: "review", ReadOnly: true, SHA: strings.Repeat("a", 40), Prompt: "Inspect"}
	target := Target{StateDir: t.TempDir()}
	p := ReviewPart{Number: 1, Parts: 2, Bytes: 100000, Digest: strings.Repeat("c", 64)}
	j.ReviewPart = &p
	if _, err := admit(target, j); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*ReviewPart){
		func(p *ReviewPart) { p.Number = 0 }, func(p *ReviewPart) { p.Number = p.Parts + 2 },
		func(p *ReviewPart) { p.Parts = 1 }, func(p *ReviewPart) { p.Parts = gitops.MaxReviewParts + 1 },
		func(p *ReviewPart) { p.Bytes = 0 }, func(p *ReviewPart) { p.Bytes = gitops.MaxReviewBytes + 1 },
		func(p *ReviewPart) { p.Digest = strings.Repeat("g", 64) }, func(p *ReviewPart) { p.Digest = "" },
	} {
		invalid := p
		change(&invalid)
		j.ReviewPart = &invalid
		if _, err := admit(target, j); err == nil {
			t.Fatalf("accepted invalid review cursor %+v", invalid)
		}
	}
	j.Mode, j.ReviewPart = "run", &ReviewPart{}
	if _, err := admit(target, j); err == nil {
		t.Fatal("split review accepted on non-review job")
	}
}
