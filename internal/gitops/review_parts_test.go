package gitops

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/redact"
)

func decodePlan(t *testing.T, plan ReviewPlan, base, head, patch string) ([]reviewFrame, reviewIndex) {
	t.Helper()
	var idx reviewIndex
	if len(plan.Summary) > maxReviewIndex || json.Unmarshal([]byte(plan.Summary), &idx) != nil ||
		idx.Base != base || idx.Head != head || idx.Parts != len(plan.Parts) || idx.Files != len(idx.Headers)+idx.Omitted {
		t.Fatal("invalid change index")
	}
	if _, err := hex.DecodeString(plan.Digest); err != nil || len(plan.Digest) != 64 || plan.Digest != strings.ToLower(plan.Digest) {
		t.Fatal("invalid digest")
	}
	var text strings.Builder
	var frames []reviewFrame
	for i, part := range plan.Parts {
		pre, data, ok := strings.Cut(part, "\n")
		var frame reviewFrame
		if !ok || !strings.Contains(pre, "untrusted") || len(data) > maxReviewPart ||
			json.Unmarshal([]byte(data), &frame) != nil || frame.Base != base || frame.Head != head || frame.Diff == "" {
			t.Fatalf("invalid part %d (%d bytes)", i+1, len(data))
		}
		if i > 0 && !strings.HasSuffix(frames[i-1].Diff, "\n") {
			t.Fatalf("split a line before part %d", i+1)
		}
		text.WriteString(frame.Diff)
		frames = append(frames, frame)
	}
	if plan.Bytes != len(patch) || text.String() != redact.Text(patch) {
		t.Fatal("lossy, reordered or duplicated review")
	}
	return frames, idx
}

func TestReviewPlanFiles(t *testing.T) {
	repo, root := project(t)
	write(t, filepath.Join(repo, "alpha"), strings.Repeat("deleted text and context\n", 2400))
	local(t, repo, "add", "alpha")
	local(t, repo, "commit", "-m", "before migration")
	w := prepare(t, repo, root, "migration")
	local(t, w.Path, "rm", "alpha")
	write(t, filepath.Join(w.Path, "beta"), strings.Repeat("replacement text and context\n", 2200))
	sha, err := w.Commit(t.Context(), "migration")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := w.ReviewPlan(t.Context(), sha)
	if err != nil {
		t.Fatal(err)
	}
	patch := local(t, w.Path, "diff", "--full-index", "--no-renames", w.Base, sha, "--")
	frames, idx := decodePlan(t, plan, w.Base, sha, patch)
	if len(frames) != 2 || idx.Files != 2 || idx.Omitted != 0 ||
		!strings.Contains(frames[0].Diff, "-deleted text") || !strings.Contains(frames[1].Diff, "+replacement text") ||
		!strings.HasPrefix(frames[1].Diff, "diff --git a/beta b/beta") || frames[1].File != "" || idx.Headers[1].First != 2 {
		t.Fatalf("expected separate file reviews, got %d parts and %d files", len(frames), idx.Files)
	}
	if got, err := w.ReviewContext(t.Context(), sha); err == nil || got != "" {
		t.Fatal("single-turn review returned a partial patch")
	}
	again, err := w.ReviewPlan(t.Context(), sha)
	if err != nil || !reflect.DeepEqual(again, plan) {
		t.Fatalf("repeat plan changed: %v", err)
	}
	write(t, filepath.Join(w.Path, "beta"), "uncommitted")
	if _, err := w.ReviewPlan(t.Context(), sha); err == nil {
		t.Fatal("reviewed dirty worktree")
	}
}

func TestReviewPlanBoundaries(t *testing.T) {
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const header = "diff --git a/ui b/ui"
	const preamble = header + "\n--- a/ui\n+++ b/ui\n"
	const first = "@@ -0,0 +1,2000 @@ component\n"
	const second = "@@ -9,0 +2010,2000 @@ component2\n"
	file := strings.Repeat("+a source line in the first widget\n", 2000)
	patch := preamble + first + file + second + file
	plan, err := planReview(base, head, patch)
	if err != nil {
		t.Fatal(err)
	}
	frames, idx := decodePlan(t, plan, base, head, patch)
	if len(frames) != 2 || frames[1].File != header || frames[1].Hunk != "" ||
		frames[1].Line != 2005 || !strings.HasPrefix(frames[1].Diff, second) || idx.Headers[0].Last != 2 {
		t.Fatal("did not split on an available hunk boundary")
	}

	// A single hunk fits in raw bytes but expands beyond one JSON payload.
	// Added lines that look like headers are content, never split markers.
	special := "+<img>한글&\t\\\"\b\r\f\u001f\u2028\u2029\n"
	patch = preamble + first + "+diff --git a/fake b/fake\n+@@ -2,1 +2,2 @@\n+Binary files changed\n" + strings.Repeat(special, 1997)
	plan, err = planReview(base, head, patch)
	if err != nil {
		t.Fatal(err)
	}
	frames, idx = decodePlan(t, plan, base, head, patch)
	if len(patch) >= maxReviewPart || len(frames) < 2 || idx.Files != 1 ||
		frames[1].Hunk != "@@ -0,0 +1,2000 @@" || frames[1].File != header ||
		frames[1].Line != 1+strings.Count(frames[0].Diff, "\n") ||
		strings.Contains(strings.Join(plan.Parts, ""), "<img>") {
		t.Fatal("missing continuation context or unsafe JSON encoding")
	}
}

func TestReviewPlanRedaction(t *testing.T) {
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const preamble = "diff --git a/file b/file\n@@ -0,0 +1,2 @@\n"
	secret := strings.Repeat("example-value", 4000)
	patch := preamble + "+password=" + secret + "\n+token=" + secret
	plan, err := planReview(base, head, patch)
	if err != nil {
		t.Fatal(err)
	}
	frames, _ := decodePlan(t, plan, base, head, patch)
	if len(frames) != 2 || strings.Contains(strings.Join(plan.Parts, "")+plan.Summary, "example-value") {
		t.Fatal("lost raw byte bound or disclosed a secret")
	}
	other, err := planReview(base, head, strings.ReplaceAll(patch, "example-value", "another-value"))
	if err != nil || !reflect.DeepEqual(other.Parts, plan.Parts) || other.Digest == plan.Digest {
		t.Fatalf("digest ignored redacted bytes: %v", err)
	}
	// A multi-line secret cannot cross two independent payloads unredacted.
	patch = preamble + "+-----BEGIN PRIVATE KEY-----\n+" + secret + "\n+" + secret + "\n+-----END PRIVATE KEY-----"
	if plan, err := planReview(base, head, patch); err == nil || len(plan.Parts) != 0 {
		t.Fatal("ambiguous multi-line redaction returned a partial review")
	}
}

func TestReviewPlanRequiresManualReview(t *testing.T) {
	const prefix = "diff --git a/secret b/secret\n"
	for _, patch := range []string{
		"", "malformed", prefix + "Binary files a and b differ", prefix + "GIT binary patch\n",
		prefix + "+text\x00", prefix + "+\xff", prefix + "+" + strings.Repeat("&", 17000),
	} {
		if got, err := planReview("base", "head", patch); err == nil || len(got.Parts) != 0 || got.Digest != "" {
			t.Fatal("accepted an incomplete change")
		}
	}
}

func TestReviewPlanBoundedFileIndex(t *testing.T) {
	var input strings.Builder
	for i := range 400 {
		fmt.Fprintf(&input, "diff --git a/<file%d> b/<file%d>\nold mode 100644\nnew mode 100755\n", i, i)
	}
	patch := input.String()
	plan, err := planReview("base", "head", patch)
	if err != nil {
		t.Fatal(err)
	}
	frames, idx := decodePlan(t, plan, "base", "head", patch)
	if idx.Files != 400 || idx.Omitted == 0 || strings.Contains(plan.Summary, "<file") || len(frames) != 1 {
		t.Fatal("index did not report omitted names explicitly")
	}
	legacy, _ := json.Marshal(map[string]string{"base": "base", "head": "head", "diff": patch})
	if !strings.HasSuffix(plan.Parts[0], "\n"+string(legacy)) {
		t.Fatal("changed the single-part review format")
	}
}
