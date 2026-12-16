package gitops

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

func (gate Gate) evidence() error {
	author, reviewer := strings.TrimSpace(gate.Author), strings.TrimSpace(gate.Reviewer)
	switch {
	case gate.ExpectedMerge != "":
		return errors.New("merge already acknowledged, reconcile the existing receipt")
	case !gate.Enabled:
		return errors.New("automatic merge is disabled")
	case !validSHA(gate.SHA) || !managedBranch(gate.Branch):
		return errors.New("missing tested task identity")
	case gate.TestSHA != gate.SHA || gate.ReviewSHA != gate.SHA:
		return errors.New("missing or stale test and independent review evidence")
	case author == "" || reviewer == "" || strings.EqualFold(author, reviewer):
		return errors.New("independent reviewer required")
	}
	return nil
}

func (gate Gate) matches(p Pull) bool {
	return p.SHA == gate.SHA && p.Branch == gate.Branch && p.Base == gate.Base
}

// Check is a local explanation of the merge decision. Merge repeats it on
// fresh API data and lets GitHub enforce repository protections.
func (gate Gate) Check(p Pull) error {
	if err := gate.evidence(); err != nil {
		return err
	}
	switch {
	case !gate.matches(p):
		return ErrRevisionChanged
	case p.Number <= 0 || !validBranch(gate.Base) || !validSHA(p.BaseSHA) || p.Base == p.Branch:
		return errors.New("invalid pull request number or target")
	case p.State != "open" || p.Draft || p.Merged:
		return errors.New("pull request must be open and ready for review")
	case p.Review != "none" && p.Review != "approved":
		return errors.New("GitHub review is incomplete or requests changes")
	case !p.Mergeable:
		return errors.New("GitHub has not confirmed a clean, mergeable pull request")
	}
	return gate.CheckCI(p)
}

// CheckCI is shared by pre-merge admission and the completion check for
// externally merged PRs. Neither a closed PR nor a local test can attest CI.
func (gate Gate) CheckCI(p Pull) error {
	if p.SHA != gate.SHA || p.CI != "success" || summarize(p.Checks) != "success" {
		return errors.New("CI has not passed for this head")
	}
	for _, required := range gate.RequiredChecks {
		found := false
		for _, check := range p.Checks {
			if check.Name == required && required != "" {
				if check.State != "success" {
					return fmt.Errorf("required check %q did not pass", required)
				}
				found = true
			}
		}
		if !found {
			return fmt.Errorf("required check %q missing", required)
		}
	}
	return nil
}

// Merge requests a regular merge commit with the exact approved head SHA.
// It never modifies repository rules, retries a write, or requests a bypass.
// The caller can distinguish an ambiguous result by reconciling with Status.
func (g GitHub) Merge(ctx context.Context, repo string, number int, gate Gate) (string, error) {
	return g.MergeWithIntent(ctx, repo, number, gate, nil, nil)
}

// MergeWithIntent records intent before the single merge request and the
// successful reply before any confirming read. A failed intent aborts the
// write. A lost confirmation cannot discard a recorded receipt.
func (g GitHub) MergeWithIntent(ctx context.Context, repo string, number int, gate Gate, record func() error, receipt func(string) error) (string, error) {
	if err := gate.evidence(); err != nil {
		return "", err
	}
	if strings.TrimSpace(g.Token) == "" {
		return "", errors.New("a GitHub token is required for merges")
	}
	base, err := g.base(ctx, repo, gate.Base)
	if err != nil {
		return "", err
	}
	gate.Base = base
	p, err := g.StatusFor(ctx, repo, number, &gate)
	if err != nil {
		return "", err
	}
	if err := gate.Check(p); err != nil {
		return "", err
	}
	var comparison struct {
		State    string `json:"status"`
		Behind   *int   `json:"behind_by"`
		Ancestor struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
	}
	if err := g.get(ctx, repo, "/compare/"+p.BaseSHA+"..."+p.SHA+"?per_page=1", &comparison); err != nil {
		return "", err
	}
	if comparison.State != "ahead" || comparison.Behind == nil || *comparison.Behind != 0 || comparison.Ancestor.SHA != p.BaseSHA {
		return "", errors.New("target branch is not included in the tested head, update and reverify")
	}
	last, err := g.pull(ctx, repo, number)
	if err != nil {
		return "", err
	}
	if err := p.compareRevision(last); err != nil {
		return "", err
	}
	if !last.Mergeable || last.Draft {
		return "", errors.New("pull request changed before merge")
	}
	var answer struct {
		Merged bool   `json:"merged"`
		SHA    string `json:"sha"`
	}
	path := fmt.Sprintf("/pulls/%d/merge", number)
	payload := map[string]string{"sha": gate.SHA, "merge_method": "merge"}
	if record != nil {
		if err := record(); err != nil {
			return "", err
		}
	}
	if err := g.request(ctx, http.MethodPut, repo, path, payload, &answer); err != nil {
		return "", err
	}
	if !answer.Merged || !validSHA(answer.SHA) {
		return "", errors.New("GitHub did not confirm merge")
	}
	if receipt != nil {
		if err := receipt(answer.SHA); err != nil {
			return "", err
		}
	}
	gate.ExpectedMerge = answer.SHA
	confirmed, err := g.pull(ctx, repo, number)
	if err != nil {
		return "", err
	}
	if err := gate.checkIdentity(confirmed); err != nil {
		return "", err
	}
	if !confirmed.Merged {
		return "", errors.New("merge outcome uncertain, reconcile pull request before proceeding")
	}
	return answer.SHA, nil
}
