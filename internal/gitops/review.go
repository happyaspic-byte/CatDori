package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/happyaspic-byte/CatDori/internal/redact"
)

const (
	// MaxReviewBytes bounds only the read-only base-to-head patch. Other Git
	// commands retain their smaller output budget.
	MaxReviewBytes = 8 << 20
	// MaxReviewParts bounds the number of independent diff turns per plan.
	MaxReviewParts = 128
	maxReviewPart  = 96 << 10
)

var errReviewSize = errors.New("review diff exceeds 8 MiB; split the task or review manually")

// ReviewPlan is ephemeral. Persist only the digest, counts and verdicts. Every
// part must be reviewed before a cross-file verdict can cover a split change.
type ReviewPlan struct {
	Parts   []string
	Digest  string
	Bytes   int
	Summary string
}

// ReviewContext is for callers that can submit only a single turn. Never
// return the first fragment in place of a complete diff.
func (w Worktree) ReviewContext(ctx context.Context, sha string) (string, error) {
	plan, err := w.ReviewPlan(ctx, sha)
	if err != nil {
		return "", err
	}
	if len(plan.Parts) != 1 {
		return "", errors.New("change requires multiple review parts; review the complete plan")
	}
	return plan.Parts[0], nil
}

// ReviewPlan checks ownership, the index and the exact HEAD on either side of
// planning. The base is the registered starting SHA, even after a retry.
func (w Worktree) ReviewPlan(ctx context.Context, sha string) (ReviewPlan, error) {
	if err := w.Check(ctx, sha); err != nil {
		return ReviewPlan{}, err
	}
	if !validSHA(w.Base) || sha == w.Base {
		return ReviewPlan{}, errors.New("a changed Git commit is required for review")
	}
	patch, err := w.reviewDiff(ctx, sha)
	if err != nil {
		return ReviewPlan{}, err
	}
	plan, err := planReview(w.Base, sha, patch)
	if err != nil {
		return ReviewPlan{}, err
	}
	if err := w.Check(ctx, sha); err != nil {
		return ReviewPlan{}, err
	}
	return plan, nil
}

func (w Worktree) reviewDiff(ctx context.Context, sha string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := command(ctx, w.Path, true, "git", "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames",
		"--ignore-submodules=none", "--submodule=short", "--no-relative", "--full-index", w.Base, sha, "--")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("git diff: %w", err)
	}
	// Allow Git's terminal newline, plus one byte for detecting overflow.
	data, readErr := io.ReadAll(io.LimitReader(out, MaxReviewBytes+2))
	if readErr != nil || len(data) > MaxReviewBytes+1 {
		cancel()
	}
	waitErr := cmd.Wait()
	if len(data) > MaxReviewBytes+1 {
		return "", errReviewSize
	}
	if err := errors.Join(ctx.Err(), readErr, waitErr); err != nil {
		return "", fmt.Errorf("git diff: %w", err)
	}
	return strings.TrimSuffix(string(data), "\n"), nil
}

func planReview(base, head, patch string) (ReviewPlan, error) {
	switch {
	case patch == "":
		return ReviewPlan{}, errors.New("empty change set requires manual review")
	case len(patch) > MaxReviewBytes:
		return ReviewPlan{}, errReviewSize
	case !utf8.ValidString(patch), strings.Contains(patch, "\x00"), strings.Contains(patch, "\nBinary files "), strings.Contains(patch, "\nGIT binary patch"):
		return ReviewPlan{}, errors.New("binary or non-UTF-8 changes require manual review")
	case !strings.HasPrefix(patch, "diff --git "):
		return ReviewPlan{}, errors.New("unrecognized Git patch requires manual review")
	}

	// Redact the full input before choosing boundaries. A credential can
	// otherwise be divided between two prompts and evade the redactor.
	visible := redact.Text(patch)
	b := reviewBuilder{base: base, head: head}
	if err := b.partition(patch, visible, fileBoundary, continuation{}); err != nil {
		return ReviewPlan{}, err
	}
	if err := b.flush(); err != nil {
		return ReviewPlan{}, err
	}
	b.index.Base, b.index.Head, b.index.Parts = base, head, len(b.parts)
	summary, err := json.Marshal(b.index)
	if err != nil {
		return ReviewPlan{}, err
	}

	// Bind the original bytes (including redactions), both revisions, the
	// ordered messages and the final index. None can contain an unescaped NUL.
	hash := sha256.New()
	for _, field := range []string{"catdori-review-v1", base, head, patch, string(summary)} {
		io.WriteString(hash, field)
		hash.Write([]byte{0})
	}
	for _, part := range b.parts {
		io.WriteString(hash, part)
		hash.Write([]byte{0})
	}
	return ReviewPlan{Parts: b.parts, Bytes: len(patch), Digest: hex.EncodeToString(hash.Sum(nil)), Summary: string(summary)}, nil
}
