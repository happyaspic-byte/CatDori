package gitops

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ErrRevisionChanged permanently invalidates the published evidence. A
// temporary read failure must not be confused with observing a different head.
var ErrRevisionChanged = errors.New("remote revision changed; invalidate earlier evidence")

// ErrMergeConflict records a contradictory observation even when a later
// check or review request would fail before the end of the read.
var ErrMergeConflict = errors.New("GitHub merge SHA contradicts the merge receipt, inspect GitHub")

func (gate Gate) checkIdentity(p Pull) error {
	if !gate.matches(p) {
		return ErrRevisionChanged
	}
	if gate.ExpectedMerge != "" && p.Merged && p.MergeSHA != gate.ExpectedMerge {
		return ErrMergeConflict
	}
	return nil
}

type pullRef struct {
	SHA  string `json:"sha"`
	Ref  string `json:"ref"`
	Repo struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

type pullRow struct {
	Number     int     `json:"number"`
	Title      string  `json:"title"`
	State      string  `json:"state"`
	Base       pullRef `json:"base"`
	Head       pullRef `json:"head"`
	Draft      *bool   `json:"draft"`
	Merged     *bool   `json:"merged"`
	MergeSHA   string  `json:"merge_commit_sha"`
	Mergeable  bool    `json:"mergeable"`
	MergeState string  `json:"mergeable_state"`
}

func (g GitHub) pull(ctx context.Context, repo string, number int) (Pull, error) {
	if number <= 0 {
		return Pull{}, errors.New("positive pull request number required")
	}
	var row pullRow
	if err := g.get(ctx, repo, "/pulls/"+strconv.Itoa(number), &row); err != nil {
		return Pull{}, err
	}
	if row.Number != number || !strings.EqualFold(row.Base.Repo.FullName, repo) ||
		!validSHA(row.Head.SHA) || !validSHA(row.Base.SHA) || row.Base.Ref == "" || row.Head.Ref == "" ||
		(row.State != "open" && row.State != "closed") || row.Merged == nil || row.Draft == nil {
		return Pull{}, errors.New("incomplete or mismatched GitHub pull request")
	}
	p := Pull{
		Number: number, URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, number),
		Title: row.Title, State: row.State, SHA: row.Head.SHA,
		Base: row.Base.Ref, BaseSHA: row.Base.SHA, Branch: row.Head.Ref,
		Mergeable: row.Mergeable && row.MergeState == "clean" && strings.EqualFold(row.Head.Repo.FullName, repo),
		Merged:    *row.Merged, Draft: *row.Draft,
	}
	if p.Merged {
		// Before the merge, this API field is a synthetic test merge.
		if !validSHA(row.MergeSHA) || p.State != "closed" {
			return Pull{}, errors.New("unconfirmed GitHub merge commit")
		}
		p.MergeSHA = row.MergeSHA
	}
	return p, nil
}

// A push or retarget invalidates the task's evidence. Advancing the same
// base branch or closing the PR only invalidates this observation.
func (p Pull) compareRevision(q Pull) error {
	if p.Base != q.Base || p.Branch != q.Branch || p.SHA != q.SHA {
		return ErrRevisionChanged
	}
	if p.Number != q.Number || p.BaseSHA != q.BaseSHA || p.State != q.State || p.Merged != q.Merged || p.MergeSHA != q.MergeSHA {
		return errors.New("pull request changed during observation")
	}
	return nil
}

// Status takes one coherent observation of an individual PR. If a push,
// retarget or merge races the reads, discard the whole observation.
func (g GitHub) Status(ctx context.Context, repo string, number int) (Pull, error) {
	return g.StatusFor(ctx, repo, number, nil)
}

// StatusFor checks the task identity before querying CI. An unavailable
// checks endpoint cannot conceal a head change already seen on the PR.
func (g GitHub) StatusFor(ctx context.Context, repo string, number int, expected *Gate) (Pull, error) {
	first, err := g.pull(ctx, repo, number)
	if err != nil {
		return Pull{}, err
	}
	if expected != nil {
		if err := expected.checkIdentity(first); err != nil {
			return Pull{}, err
		}
	}
	checks, err := g.checks(ctx, repo, first.SHA)
	if err != nil {
		return Pull{}, err
	}
	review, err := g.reviews(ctx, repo, number, first.SHA)
	if err != nil {
		return Pull{}, err
	}
	p, err := g.pull(ctx, repo, number)
	if err != nil {
		return Pull{}, err
	}
	if expected != nil {
		if err := expected.checkIdentity(p); err != nil {
			return Pull{}, err
		}
	}
	if err := p.compareRevision(first); err != nil {
		return Pull{}, err
	}
	p.Checks = checks
	p.CI = summarize(checks)
	p.Review = review
	return p, nil
}

func (g GitHub) base(ctx context.Context, repo, branch string) (string, error) {
	switch {
	case branch == "" || branch == "HEAD":
		var project struct {
			Branch string `json:"default_branch"`
		}
		if err := g.get(ctx, repo, "", &project); err != nil {
			return "", err
		}
		branch = project.Branch
	default:
		branch = remoteBranch(branch)
	}
	if !validBranch(branch) {
		return "", errors.New("invalid pull request target")
	}
	return branch, nil
}

func managedBranch(s string) bool {
	task, ok := strings.CutPrefix(s, "catdori/")
	return ok && taskName.MatchString(task)
}

// A task branch owns one PR. Filtering by base would hide a retargeted
// PR after a lost creation response and could cause a second submission.
func (g GitHub) find(ctx context.Context, repo, branch string) (pullRow, error) {
	owner, _, _ := strings.Cut(repo, "/")
	q := url.Values{"head": {owner + ":" + branch}, "state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"100"}}
	var rows []pullRow
	if err := g.get(ctx, repo, "/pulls?"+q.Encode(), &rows); err != nil {
		return pullRow{}, err
	}
	if rows == nil {
		return pullRow{}, errors.New("missing pull request listing")
	}
	for _, r := range rows {
		if r.Number <= 0 || r.Head.Ref != branch || r.Base.Ref == "" || !strings.EqualFold(r.Head.Repo.FullName, repo) ||
			!strings.EqualFold(r.Base.Repo.FullName, repo) {
			return pullRow{}, errors.New("mismatched pull request listing")
		}
	}
	if len(rows) == 0 {
		return pullRow{}, nil
	}
	return rows[0], nil
}

// EnsurePR reconciles an earlier creation before posting. A closed PR is
// observed, never reopened or silently replaced. PR creation has no merge
// side effects. Provide only operator-approved text for publication.
func (g GitHub) EnsurePR(ctx context.Context, repo, base, branch, sha, title, body string) (Pull, error) {
	if !ValidRepo(repo) || !managedBranch(branch) || !validSHA(sha) || !validContent(title, body) {
		return Pull{}, errors.New("invalid task pull request")
	}
	base, err := g.base(ctx, repo, base)
	if err != nil {
		return Pull{}, err
	}
	if base == branch {
		return Pull{}, errors.New("target and source branch must differ")
	}
	pr, err := g.find(ctx, repo, branch)
	if err != nil {
		return Pull{}, err
	}
	if pr.Number == 0 {
		var ref struct {
			Ref    string `json:"ref"`
			Object struct {
				Type string `json:"type"`
				SHA  string `json:"sha"`
			} `json:"object"`
		}
		if err := g.get(ctx, repo, "/git/ref/heads/"+branch, &ref); err != nil {
			return Pull{}, err
		}
		if ref.Ref != "refs/heads/"+branch || ref.Object.SHA != sha || ref.Object.Type != "commit" {
			return Pull{}, ErrRevisionChanged
		}
		payload := map[string]string{"base": base, "head": branch, "title": title, "body": body}
		if err := g.request(ctx, http.MethodPost, repo, "/pulls", payload, &pr); err != nil {
			// Concurrent peer or lost response. Reconcile by identity once.
			found, findErr := g.find(ctx, repo, branch)
			if findErr != nil || found.Number == 0 {
				return Pull{}, err
			}
			pr = found
		}
	}
	// A push can race PR creation. A later read failure must not erase a
	// change already observed in the listing or creation response.
	if validSHA(pr.Head.SHA) && pr.Head.SHA != sha || pr.Head.Ref != "" && pr.Head.Ref != branch ||
		pr.Base.Ref != "" && pr.Base.Ref != base {
		return Pull{}, ErrRevisionChanged
	}
	return g.StatusFor(ctx, repo, pr.Number, &Gate{Base: base, Branch: branch, SHA: sha})
}
