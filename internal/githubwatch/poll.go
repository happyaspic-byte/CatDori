package githubwatch

import (
	"context"
	"strings"
)

// GitHub is the read surface used by polling. It deliberately has no write
// methods: observing a repository can never mutate GitHub.
type GitHub interface {
	OpenPulls(ctx context.Context, repo string) ([]Remote, error)
	OpenIssues(ctx context.Context, repo string) ([]Remote, error)
	PullStatus(ctx context.Context, repo string, number int) (PullStatus, error)
}

// Entry pairs one new durable item with the CatDori task request derived
// from it.
type Entry struct {
	Item   Item
	Task   TaskSpec
	Remote Remote
}

func matchesLabels(filter, labels []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, want := range filter {
		for _, have := range labels {
			if strings.EqualFold(strings.TrimSpace(want), strings.TrimSpace(have)) {
				return true
			}
		}
	}
	return false
}

// Observe reads the open pull requests and issues for a watch and applies
// the optional label filter. It performs no detail reads and no writes.
func Observe(ctx context.Context, gh GitHub, w Watch) ([]Remote, error) {
	pulls, err := gh.OpenPulls(ctx, w.Repo)
	if err != nil {
		return nil, err
	}
	issues, err := gh.OpenIssues(ctx, w.Repo)
	if err != nil {
		return nil, err
	}
	remotes := make([]Remote, 0, len(pulls)+len(issues))
	for _, pull := range pulls {
		if matchesLabels(w.Labels, pull.Labels) {
			remotes = append(remotes, pull)
		}
	}
	for _, issue := range issues {
		if matchesLabels(w.Labels, issue.Labels) {
			remotes = append(remotes, issue)
		}
	}
	return remotes, nil
}

// Plan observes the repository, skips revisions whose deduplication key is
// already stored, enriches new pull requests with current checks and review
// state, and converts each remaining item into a task request. It never
// writes to GitHub or to the database; the caller records items and creates
// tasks in its own transaction.
func Plan(ctx context.Context, db DB, gh GitHub, w Watch) ([]Entry, error) {
	remotes, err := Observe(ctx, gh, w)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(remotes))
	for _, remote := range remotes {
		key, err := Key(w.Repo, remote)
		if err != nil {
			return nil, err
		}
		seen, err := HasItem(ctx, db, key)
		if err != nil {
			return nil, err
		}
		if seen {
			continue
		}
		if remote.Kind == KindPR {
			status, err := gh.PullStatus(ctx, w.Repo, remote.Number)
			if err != nil {
				return nil, err
			}
			if status.HeadSHA != "" && status.HeadSHA != remote.HeadSHA {
				// The pull request advanced between listing and detail read.
				// Leave it to the next poll, which observes the new head.
				continue
			}
			remote.StatusKnown = true
			remote.CI, remote.Review = status.CI, status.Review
			remote.Draft = remote.Draft || status.Draft
			remote.Fork = remote.Fork || status.Fork
			remote.Mergeable = status.Mergeable && status.State == "open" && !remote.Draft && !status.Draft
			remote.Checks = status.Checks
		}
		item, task, err := Triage(w, remote)
		if err != nil {
			return nil, err
		}
		item.WatchID = w.ID
		item.ProjectID = w.ProjectID
		item.Mode = w.Mode
		entries = append(entries, Entry{Item: item, Task: task, Remote: remote})
	}
	return entries, nil
}
