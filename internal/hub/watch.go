package hub

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/githubwatch"
	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

type watchInput struct {
	Repo      string   `json:"repo"`
	ProjectID string   `json:"project_id"`
	Mode      string   `json:"mode"`
	Enabled   *bool    `json:"enabled"`
	Interval  *int     `json:"interval"`
	Labels    []string `json:"labels"`
}

type watchPatch struct {
	Repo      *string   `json:"repo"`
	ProjectID *string   `json:"project_id"`
	Mode      *string   `json:"mode"`
	Enabled   *bool     `json:"enabled"`
	Interval  *int      `json:"interval"`
	Labels    *[]string `json:"labels"`
}

func (q *transaction) prepareWatch(w *githubwatch.Watch) error {
	githubwatch.Normalize(w)
	if w.ProjectID == "" {
		return invalid("watch requires a project")
	}
	p := must[Project](q, "project", w.ProjectID)
	if q.err != nil {
		return q.err
	}
	if p.Repo == "" {
		return invalid("watch requires a project with a GitHub repository")
	}
	if strings.TrimSpace(w.Repo) == "" {
		w.Repo = p.Repo
	}
	if !strings.EqualFold(w.Repo, p.Repo) {
		return invalid("watch repository must match the project repository")
	}
	w.Repo = p.Repo
	if err := githubwatch.Validate(*w); err != nil {
		return invalid(err.Error())
	}
	return nil
}

// watch manages repository watch registrations. Only administrators reach
// this mutation; viewers and operators keep read-only access.
func (q *transaction) watchOperation(o operation) (any, error) {
	switch {
	case o.method == "POST" && o.key == "" && o.action == "":
		var in watchInput
		if err := o.decode(&in); err != nil {
			return nil, err
		}
		w := githubwatch.Watch{ID: id(), Repo: in.Repo, ProjectID: strings.TrimSpace(in.ProjectID), Mode: in.Mode, Enabled: true, CreatedAt: stamp(q.now)}
		if in.Enabled != nil {
			w.Enabled = *in.Enabled
		}
		if in.Interval != nil {
			w.Interval = *in.Interval
		}
		w.Labels = in.Labels
		if err := q.prepareWatch(&w); err != nil {
			return nil, err
		}
		q.put(githubwatch.WatchKind, w.ID, w.ProjectID, w)
		q.log("info", "watch.create", "", o.user.Name+" · "+w.Repo+" · "+w.Mode+" · "+w.ID)
		return w, q.err
	case o.method == "PATCH" && o.key != "" && o.action == "":
		w := must[githubwatch.Watch](q, "watch", o.key)
		if q.err != nil {
			return nil, q.err
		}
		var in watchPatch
		if err := o.decode(&in); err != nil {
			return nil, err
		}
		if in.ProjectID != nil && in.Repo == nil {
			w.Repo = ""
			w.ProjectID = strings.TrimSpace(*in.ProjectID)
		}
		if in.Repo != nil {
			w.Repo = *in.Repo
		}
		if in.Mode != nil {
			w.Mode = *in.Mode
		}
		if in.Enabled != nil {
			w.Enabled = *in.Enabled
		}
		if in.Interval != nil {
			w.Interval = *in.Interval
		}
		if in.Labels != nil {
			w.Labels = *in.Labels
		}
		if err := q.prepareWatch(&w); err != nil {
			return nil, err
		}
		q.put(githubwatch.WatchKind, w.ID, w.ProjectID, w)
		q.log("info", "watch.update", "", o.user.Name+" · "+w.Repo+" · "+w.Mode+" · enabled="+strconv.FormatBool(w.Enabled))
		return w, q.err
	case o.method == "DELETE" && o.key != "" && o.action == "":
		w := must[githubwatch.Watch](q, "watch", o.key)
		if q.err != nil {
			return nil, q.err
		}
		q.remove(githubwatch.WatchKind, o.key)
		q.log("info", "watch.delete", "", o.user.Name+" · "+w.Repo+" · "+o.key)
		return nil, q.err
	default:
		return nil, missing("route")
	}
}

// watchTick syncs recorded watch items with their tasks and reports due
// watches and act-mode comments. It performs no network or GitHub writes.
func (q *transaction) watchTick() ([]githubwatch.Watch, []githubwatch.Item) {
	due := []githubwatch.Watch{}
	modes := map[string]string{}
	for _, w := range all[githubwatch.Watch](q, "watch") {
		modes[w.ID] = w.Mode
		if githubwatch.Due(w, q.now) {
			due = append(due, w)
		}
	}
	items := list[githubwatch.Item](q, githubwatch.ItemKind,
		"AND ((json_extract(data,'$.task_id')<>'' AND json_extract(data,'$.outcome') NOT IN ('completed','failed','canceled','error')) OR json_extract(data,'$.comment_state') IN ('due','sending')) ORDER BY rowid")
	comments := []githubwatch.Item{}
	for _, item := range items {
		changed := false
		if item.TaskID != "" {
			if t, ok := get[Task](q, "task", item.TaskID); ok {
				if t.Status != item.Outcome {
					item.Outcome = t.Status
					changed = true
				}
				if terminal(t.Status) && item.HandledAt == "" {
					item.HandledAt = stamp(q.now)
					changed = true
				}
				if t.Status == Completed && item.CommentState == "" && item.Mode == githubwatch.ModeAct &&
					githubwatch.CommentAllowed(item.Mode) && strings.TrimSpace(t.Result) != "" {
					item.CommentState = "due"
					changed = true
				}
			}
		}
		if item.CommentState == "sending" {
			attempt := parse(item.CommentAttemptAt)
			if attempt.IsZero() || q.now.Sub(attempt) > 5*time.Minute {
				item.CommentState = "uncertain"
				item.CommentError = "comment outcome unconfirmed after restart or timeout; check GitHub"
				changed = true
				q.log("warn", "watch.comment_uncertain", item.TaskID, item.Repo+" #"+strconv.Itoa(item.Number)+" "+item.CommentError)
			}
		}
		if changed {
			q.put(githubwatch.ItemKind, item.ID, item.WatchID, item)
		}
		if item.CommentState == "due" && modes[item.WatchID] == githubwatch.ModeAct {
			comments = append(comments, item)
		}
	}
	return due, comments
}

type watchGitHub struct{ gh gitops.GitHub }

func (w watchGitHub) OpenPulls(ctx context.Context, repo string) ([]githubwatch.Remote, error) {
	rows, err := w.gh.OpenPulls(ctx, repo)
	if err != nil {
		return nil, err
	}
	out := make([]githubwatch.Remote, 0, len(rows))
	for _, r := range rows {
		out = append(out, githubwatch.Remote{
			Kind: githubwatch.KindPR, Number: r.Number, Title: r.Title, Body: r.Body, URL: r.URL,
			State: r.State, Author: r.Author, Labels: r.Labels, Draft: r.Draft, Fork: r.Fork,
			HeadSHA: r.HeadSHA, HeadRef: r.HeadRef, BaseRef: r.BaseRef, UpdatedAt: r.UpdatedAt, CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

func (w watchGitHub) OpenIssues(ctx context.Context, repo string) ([]githubwatch.Remote, error) {
	rows, err := w.gh.OpenIssues(ctx, repo)
	if err != nil {
		return nil, err
	}
	out := make([]githubwatch.Remote, 0, len(rows))
	for _, r := range rows {
		out = append(out, githubwatch.Remote{
			Kind: githubwatch.KindIssue, Number: r.Number, Title: r.Title, Body: r.Body, URL: r.URL,
			State: r.State, Author: r.Author, Labels: r.Labels, UpdatedAt: r.UpdatedAt, CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

func (w watchGitHub) PullStatus(ctx context.Context, repo string, number int) (githubwatch.PullStatus, error) {
	p, err := w.gh.Status(ctx, repo, number)
	if err != nil {
		return githubwatch.PullStatus{}, err
	}
	checks := make([]githubwatch.Check, 0, len(p.Checks))
	for _, c := range p.Checks {
		checks = append(checks, githubwatch.Check{Name: c.Name, Source: c.Source, State: c.State})
	}
	return githubwatch.PullStatus{State: p.State, HeadSHA: p.SHA, CI: p.CI, Review: p.Review, Mergeable: p.Mergeable, Draft: p.Draft, Checks: checks}, nil
}

// pollWatch observes one repository watch. GitHub is only read here. New
// revisions become ordinary CatDori tasks in the same transaction that
// records their durable deduplication key.
func (h *Hub) pollWatch(ctx context.Context, watchID string) error {
	var w githubwatch.Watch
	var found bool
	err := h.run(ctx, func(q *transaction) error {
		w, found = get[githubwatch.Watch](q, "watch", watchID)
		return q.err
	})
	if err != nil || !found || !w.Enabled {
		return err
	}
	entries, planErr := githubwatch.Plan(ctx, h.db, watchGitHub{gh: h.github}, w)
	if planErr != nil {
		msg := short(redact.Text(planErr.Error()), 512)
		return h.run(ctx, func(q *transaction) error {
			cur, ok := get[githubwatch.Watch](q, "watch", watchID)
			if !ok {
				return nil
			}
			cur.LastSeen = stamp(q.now)
			cur.LastError = msg
			q.put(githubwatch.WatchKind, cur.ID, cur.ProjectID, cur)
			q.log("warn", "watch.error", "", cur.Repo+" "+msg)
			return q.err
		})
	}
	created := 0
	for _, entry := range entries {
		if err := h.run(ctx, func(q *transaction) error {
			cur, ok := get[githubwatch.Watch](q, "watch", watchID)
			if !ok || !cur.Enabled || cur.Mode != entry.Item.Mode {
				return nil
			}
			seen, err := githubwatch.HasItem(ctx, q.Tx, entry.Item.ID)
			if err != nil {
				return err
			}
			if seen {
				return nil
			}
			item := entry.Item
			item.WatchID = cur.ID
			item.ProjectID = cur.ProjectID
			item.Mode = cur.Mode
			item.Outcome = "queued"
			spec := entry.Task
			spec.Source = "watch:" + cur.ID
			if cur.Mode == githubwatch.ModeObserve && spec.Kind == githubwatch.TaskEdit {
				// Observe mode never schedules writable work.
				return nil
			}
			t, err := q.create(Input{ProjectID: cur.ProjectID, Title: spec.Title, Prompt: spec.Prompt, Kind: spec.Kind, Priority: spec.Priority, MaxRetries: 1}, spec.Source)
			if err != nil {
				if q.err != nil {
					return q.err
				}
				item.Outcome = "error"
				item.HandledAt = stamp(q.now)
				item.Decision = short(redact.Text(item.Decision+" · task rejected: "+err.Error()), 512)
				q.put(githubwatch.ItemKind, item.ID, cur.ID, item)
				q.log("warn", "watch.task_rejected", "", cur.Repo+" #"+strconv.Itoa(item.Number)+" "+redact.Text(err.Error()))
				return nil
			}
			item.TaskID = t.ID
			item.TaskKind = t.Kind
			q.put(githubwatch.ItemKind, item.ID, cur.ID, item)
			q.log("info", "watch.task", t.ID, cur.Repo+" #"+strconv.Itoa(item.Number)+" · "+t.Kind+" · "+spec.Source)
			created++
			return q.err
		}); err != nil {
			return err
		}
	}
	return h.run(ctx, func(q *transaction) error {
		cur, ok := get[githubwatch.Watch](q, "watch", watchID)
		if !ok {
			return nil
		}
		cur.LastSeen = stamp(q.now)
		cur.LastError = ""
		q.put(githubwatch.WatchKind, cur.ID, cur.ProjectID, cur)
		q.log("info", "watch.poll", "", fmt.Sprintf("%s · %d new", cur.Repo, created))
		return q.err
	})
}

// postWatchComment publishes one act-mode task summary comment. Intent is
// recorded before the single write; a lost outcome stays uncertain instead of
// being resent.
func (h *Hub) postWatchComment(ctx context.Context, key string) error {
	var item githubwatch.Item
	var task Task
	var prURL string
	ready := false
	err := h.run(ctx, func(q *transaction) error {
		it, ok := get[githubwatch.Item](q, "watch_item", key)
		if !ok || it.CommentState != "due" || !githubwatch.CommentAllowed(it.Mode) {
			return nil
		}
		watch, ok := get[githubwatch.Watch](q, "watch", it.WatchID)
		if !ok || watch.Mode != githubwatch.ModeAct {
			return nil
		}
		t, ok := get[Task](q, "task", it.TaskID)
		if !ok || t.Status != Completed {
			return nil
		}
		it.CommentState = "sending"
		it.CommentAttemptAt = stamp(q.now)
		it.CommentError = ""
		q.put(githubwatch.ItemKind, it.ID, it.WatchID, it)
		item, task, ready = it, t, true
		if pulls := children[Pull](q, "pull", task.ID); len(pulls) > 0 {
			prURL = pulls[len(pulls)-1].URL
		}
		return q.err
	})
	if err != nil || !ready {
		return err
	}
	summary := redact.Text(strings.TrimSpace(task.Result))
	if prURL != "" {
		summary += "\n\nPull request: " + prURL
	}
	body := githubwatch.CommentBody(item, task.ID, task.Commit, summary)
	commentID, postErr := h.github.Comment(ctx, item.Repo, item.Number, body)
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return h.run(saveCtx, func(q *transaction) error {
		it, ok := get[githubwatch.Item](q, "watch_item", key)
		if !ok || it.CommentState != "sending" {
			return nil
		}
		if postErr != nil {
			it.CommentState = "uncertain"
			it.CommentError = short(redact.Text(postErr.Error()), 512)
			q.put(githubwatch.ItemKind, it.ID, it.WatchID, it)
			q.log("warn", "watch.comment_uncertain", it.TaskID, it.Repo+" #"+strconv.Itoa(it.Number)+" "+it.CommentError)
			return q.err
		}
		it.CommentState = "sent"
		it.CommentID = commentID
		it.CommentError = ""
		q.put(githubwatch.ItemKind, it.ID, it.WatchID, it)
		q.log("info", "watch.comment", it.TaskID, it.Repo+" #"+strconv.Itoa(it.Number)+" · "+strconv.FormatInt(commentID, 10))
		return q.err
	})
}
