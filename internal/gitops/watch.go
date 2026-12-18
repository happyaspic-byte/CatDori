package gitops

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// WatchPull is the metadata of one open pull request used by the repository
// watcher. It is a read-only observation: the watcher decides separately
// whether an item is new and what task, if any, it should create.
type WatchPull struct {
	Number    int
	Title     string
	Body      string
	URL       string
	State     string
	Author    string
	Labels    []string
	Draft     bool
	Fork      bool
	HeadSHA   string
	HeadRef   string
	BaseRef   string
	UpdatedAt string
	CreatedAt string
}

type watchPullRow struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	State  string `json:"state"`
	Draft  *bool  `json:"draft"`
	User   struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Head struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"base"`
	UpdatedAt string `json:"updated_at"`
	CreatedAt string `json:"created_at"`
}

func labelsOf(rows []struct {
	Name string `json:"name"`
}) []string {
	labels := make([]string, 0, len(rows))
	for _, row := range rows {
		if name := strings.TrimSpace(row.Name); name != "" {
			labels = append(labels, name)
		}
	}
	return labels
}

// OpenPulls lists up to 500 recently updated open pull requests. It never
// follows links and rejects incomplete rows instead of guessing their head.
func (g GitHub) OpenPulls(ctx context.Context, repo string) ([]WatchPull, error) {
	pulls := make([]WatchPull, 0)
	seen := map[int]bool{}
	for page := 1; page <= 5; page++ {
		var rows []watchPullRow
		if err := g.get(ctx, repo, fmt.Sprintf("/pulls?state=open&sort=updated&direction=desc&per_page=100&page=%d", page), &rows); err != nil {
			return nil, err
		}
		if rows == nil {
			return nil, errors.New("missing GitHub pull request listing")
		}
		for _, row := range rows {
			if row.Number <= 0 || seen[row.Number] || row.State != "open" || row.Draft == nil ||
				!validSHA(row.Head.SHA) || row.Head.Ref == "" || row.Base.Ref == "" {
				return nil, errors.New("incomplete or mismatched GitHub pull request")
			}
			seen[row.Number] = true
			updated := row.UpdatedAt
			if updated == "" {
				updated = row.CreatedAt
			}
			if updated == "" {
				return nil, errors.New("GitHub pull request has no revision timestamp")
			}
			fork := row.Head.Repo.FullName != "" && !strings.EqualFold(row.Head.Repo.FullName, repo)
			pulls = append(pulls, WatchPull{
				Number: row.Number, Title: row.Title, Body: row.Body,
				URL:   fmt.Sprintf("https://github.com/%s/pull/%d", repo, row.Number),
				State: row.State, Author: row.User.Login, Labels: labelsOf(row.Labels),
				Draft: *row.Draft, Fork: fork, HeadSHA: row.Head.SHA, HeadRef: row.Head.Ref,
				BaseRef: row.Base.Ref, UpdatedAt: updated, CreatedAt: row.CreatedAt,
			})
		}
		if len(rows) < 100 {
			break
		}
	}
	return pulls, nil
}

// WatchIssue is the metadata of one open issue used by the repository watcher.
type WatchIssue struct {
	Number    int
	Title     string
	Body      string
	URL       string
	State     string
	Author    string
	Labels    []string
	UpdatedAt string
	CreatedAt string
}

type watchIssueRow struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	State  string `json:"state"`
	PR     *struct {
		URL string `json:"url"`
	} `json:"pull_request"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	UpdatedAt string `json:"updated_at"`
	CreatedAt string `json:"created_at"`
}

// OpenIssues lists up to 500 recently updated open issues, excluding pull
// requests which GitHub returns from the same endpoint.
func (g GitHub) OpenIssues(ctx context.Context, repo string) ([]WatchIssue, error) {
	issues := make([]WatchIssue, 0)
	seen := map[int]bool{}
	for page := 1; page <= 5; page++ {
		var rows []watchIssueRow
		if err := g.get(ctx, repo, fmt.Sprintf("/issues?state=open&sort=updated&direction=desc&per_page=100&page=%d", page), &rows); err != nil {
			return nil, err
		}
		if rows == nil {
			return nil, errors.New("missing GitHub issue listing")
		}
		for _, row := range rows {
			if row.PR != nil {
				continue
			}
			if row.Number <= 0 || seen[row.Number] || row.State != "open" {
				return nil, errors.New("incomplete or mismatched GitHub issue")
			}
			updated := row.UpdatedAt
			if updated == "" {
				updated = row.CreatedAt
			}
			if updated == "" {
				return nil, errors.New("GitHub issue has no revision timestamp")
			}
			seen[row.Number] = true
			issues = append(issues, WatchIssue{
				Number: row.Number, Title: row.Title, Body: row.Body,
				URL:   fmt.Sprintf("https://github.com/%s/issues/%d", repo, row.Number),
				State: row.State, Author: row.User.Login, Labels: labelsOf(row.Labels),
				UpdatedAt: updated, CreatedAt: row.CreatedAt,
			})
		}
		if len(rows) < 100 {
			break
		}
	}
	return issues, nil
}

// Comment posts one ordinary comment on an issue or pull request. GitHub
// serves pull request comments through the issues endpoint. Writes are never
// retried here; the caller records intent and reconciles the outcome.
func (g GitHub) Comment(ctx context.Context, repo string, number int, body string) (int64, error) {
	if !ValidRepo(repo) || number <= 0 || strings.TrimSpace(body) == "" || len(body) > 60000 || strings.ContainsRune(body, 0) {
		return 0, errors.New("invalid GitHub comment")
	}
	if strings.TrimSpace(g.Token) == "" {
		return 0, errors.New("a GitHub token is required for writes")
	}
	var row struct {
		ID int64 `json:"id"`
	}
	if err := g.request(ctx, http.MethodPost, repo, fmt.Sprintf("/issues/%d/comments", number), map[string]string{"body": body}, &row); err != nil {
		return 0, err
	}
	if row.ID <= 0 {
		return 0, errors.New("GitHub did not confirm the comment")
	}
	return row.ID, nil
}
