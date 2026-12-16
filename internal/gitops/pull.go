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

func (p Pull) sameRevision(q Pull) bool {
	return p.Number == q.Number && p.Base == q.Base && p.BaseSHA == q.BaseSHA &&
		p.Branch == q.Branch && p.SHA == q.SHA && p.State == q.State && p.Merged == q.Merged
}

// Status takes one coherent observation of an individual PR. If a push,
// retarget or merge races the reads, discard the whole observation.
func (g GitHub) Status(ctx context.Context, repo string, number int) (Pull, error) {
	first, err := g.pull(ctx, repo, number)
	if err != nil {
		return Pull{}, err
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
	if !p.sameRevision(first) {
		return Pull{}, errors.New("pull request changed during observation")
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

func (g GitHub) find(ctx context.Context, repo, base, branch string) (int, error) {
	owner, _, _ := strings.Cut(repo, "/")
	q := url.Values{"head": {owner + ":" + branch}, "base": {base}, "state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"100"}}
	var rows []pullRow
	if err := g.get(ctx, repo, "/pulls?"+q.Encode(), &rows); err != nil {
		return 0, err
	}
	if rows == nil {
		return 0, errors.New("missing pull request listing")
	}
	for _, r := range rows {
		if r.Number <= 0 || r.Head.Ref != branch || r.Base.Ref != base || !strings.EqualFold(r.Head.Repo.FullName, repo) ||
			!strings.EqualFold(r.Base.Repo.FullName, repo) {
			return 0, errors.New("mismatched pull request listing")
		}
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return rows[0].Number, nil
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
	number, err := g.find(ctx, repo, base, branch)
	if err != nil {
		return Pull{}, err
	}
	if number == 0 {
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
		var created pullRow
		payload := map[string]string{"base": base, "head": branch, "title": title, "body": body}
		if err := g.request(ctx, http.MethodPost, repo, "/pulls", payload, &created); err != nil {
			// Concurrent peer or lost response. Reconcile by identity once.
			found, findErr := g.find(ctx, repo, base, branch)
			if findErr != nil || found == 0 {
				return Pull{}, err
			}
			number = found
		} else {
			number = created.Number
		}
	}
	p, err := g.Status(ctx, repo, number)
	if err != nil {
		return Pull{}, err
	}
	if p.SHA != sha || p.Base != base || p.Branch != branch {
		return Pull{}, ErrRevisionChanged
	}
	return p, nil
}
