package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// APIError omits GitHub response text. Neither a credential nor untrusted
// repository content belongs in a transport error.
type APIError struct {
	Status     int
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("GitHub HTTP %d (%s)", e.Status, http.StatusText(e.Status))
	if e.RetryAfter > 0 {
		s += fmt.Sprintf(", retry after %s", e.RetryAfter.Round(time.Second))
	}
	return s
}

func retryAfter(h http.Header) time.Duration {
	var when time.Time
	if value := h.Get("Retry-After"); value != "" {
		if seconds, err := strconv.ParseInt(value, 10, 32); err == nil {
			return max(0, time.Duration(seconds)*time.Second)
		}
		when, _ = http.ParseTime(value)
	} else if h.Get("X-RateLimit-Remaining") == "0" {
		if sec, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			when = time.Unix(sec, 0)
		}
	}
	return max(0, time.Until(when))
}

// request never follows external links. Only transient, idempotent reads
// are retried. Mutations require a subsequent reconciliation read instead.
func (g GitHub) request(ctx context.Context, method, repo, path string, input, output any) error {
	if !ValidRepo(repo) {
		return errors.New("GitHub repository must be owner/name")
	}
	var body []byte
	if input != nil {
		if strings.TrimSpace(g.Token) == "" {
			return errors.New("a GitHub token is required for writes")
		}
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	client := http.Client{Transport: g.Transport, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, "https://api.github.com/repos/"+repo+path, bytes.NewReader(body))
		if err != nil {
			return errors.New("invalid GitHub request")
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "CatDori")
		if g.Token != "" {
			req.Header.Set("Authorization", "Bearer "+g.Token)
		}
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("GitHub request failed, reconcile remote state before retrying writes")
		}
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			const limit = 8 << 20
			data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
			res.Body.Close()
			if err != nil || len(data) > limit || json.Unmarshal(data, output) != nil {
				return errors.New("invalid or oversized GitHub response")
			}
			return nil
		}
		res.Body.Close()
		apiErr := &APIError{Status: res.StatusCode, RetryAfter: retryAfter(res.Header)}
		if method != http.MethodGet || attempt >= 2 || apiErr.RetryAfter > 2*time.Second ||
			(res.StatusCode != 429 && res.StatusCode != 502 && res.StatusCode != 503 && res.StatusCode != 504) {
			return apiErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(max(apiErr.RetryAfter, 250*time.Millisecond<<attempt)):
		}
	}
}

func (g GitHub) get(ctx context.Context, repo, path string, output any) error {
	return g.request(ctx, http.MethodGet, repo, path, nil, output)
}

// GitHub's issues endpoint also lists pull requests.
type issueRow struct {
	Number int       `json:"number"`
	Title  string    `json:"title"`
	Body   string    `json:"body"`
	State  string    `json:"state"`
	PR     *struct{} `json:"pull_request"`
}

func (i issueRow) issue(repo string) (Issue, error) {
	if i.PR != nil || i.Number <= 0 || i.Title == "" || (i.State != "open" && i.State != "closed") {
		return Issue{}, errors.New("expected a GitHub issue")
	}
	return Issue{Number: i.Number, Title: i.Title, Body: i.Body, State: i.State, URL: fmt.Sprintf("https://github.com/%s/issues/%d", repo, i.Number)}, nil
}

// Issues returns up to 100 recently updated, open issues, excluding PRs.
func (g GitHub) Issues(ctx context.Context, repo string) ([]Issue, error) {
	issues := make([]Issue, 0)
	for page := 1; page <= 5; page++ {
		var rows []issueRow
		if err := g.get(ctx, repo, fmt.Sprintf("/issues?state=open&sort=updated&per_page=100&page=%d", page), &rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.PR != nil {
				continue
			}
			issue, err := row.issue(repo)
			if err != nil {
				return nil, err
			}
			issues = append(issues, issue)
			if len(issues) == 100 {
				return issues, nil
			}
		}
		if len(rows) < 100 {
			break
		}
	}
	return issues, nil
}

func (g GitHub) Issue(ctx context.Context, repo string, number int) (Issue, error) {
	if number <= 0 {
		return Issue{}, errors.New("positive issue number required")
	}
	var row issueRow
	if err := g.get(ctx, repo, "/issues/"+strconv.Itoa(number), &row); err != nil {
		return Issue{}, err
	}
	if row.Number != number {
		return Issue{}, errors.New("GitHub issue number mismatch")
	}
	return row.issue(repo)
}

func validContent(title, body string) bool {
	return strings.TrimSpace(title) != "" && len([]rune(title)) <= 256 && !strings.ContainsAny(title, "\r\n\x00") && len(body) <= 65536
}

func (g GitHub) CreateIssue(ctx context.Context, repo, title, body string) (Issue, error) {
	if !validContent(title, body) {
		return Issue{}, errors.New("invalid GitHub issue title or body")
	}
	var row issueRow
	if err := g.request(ctx, http.MethodPost, repo, "/issues", map[string]string{"title": title, "body": body}, &row); err != nil {
		return Issue{}, err
	}
	return row.issue(repo)
}
