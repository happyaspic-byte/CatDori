package hub

import (
	"context"
	"slices"
	"strings"

	"github.com/happyaspic-byte/CatDori/internal/githubwatch"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/routing"
)

// Each CLI collection reads its own documents. Only the dashboard needs all
// projections in the same SQLite snapshot.
func (h *Hub) snapshot(q *transaction, user User, resource, archived string) Snapshot {
	s := Snapshot{RestorePending: h.frozen, User: user, Version: instance.Version, StartedAt: stamp(h.started)}
	want := func(section string) bool { return resource == "snapshot" || resource == section }
	if want("projects") {
		s.Projects = all[Project](q, "project")
	}
	if want("tasks") {
		s.Tasks = list[Task](q, "task", "ORDER BY rowid DESC")
		// The snapshot is the complete dashboard state, including archived
		// tasks. Lists default to active tasks; archived selects the rest.
		if resource == "tasks" {
			s.Tasks = filterArchived(s.Tasks, archived)
		}
	}
	if want("sessions") {
		s.Sessions = list[Session](q, "session", "ORDER BY rowid DESC")
	}
	if want("agents") {
		s.Agents = all[Agent](q, "agent")
	}
	if want("approvals") {
		s.Approvals = list[Approval](q, "dialog", "ORDER BY rowid DESC")
	}
	if want("pulls") {
		s.Pulls = list[Pull](q, "pull", "ORDER BY rowid DESC")
	}
	if want("schedules") {
		s.Schedules = all[Schedule](q, "schedule")
	}
	if want("watches") || want("watch_items") {
		s.Watches = all[githubwatch.Watch](q, "watch")
		s.WatchItems = list[githubwatch.Item](q, "watch_item", "ORDER BY rowid DESC LIMIT 200")
	}
	if want("logs") {
		s.Logs = list[Log](q, "log", "ORDER BY rowid DESC LIMIT 500")
	}
	if want("usage") {
		s.Usage = list[Usage](q, "usage", "ORDER BY rowid DESC")
	}
	if want("settings") || resource == "workflows" || resource == "status" {
		s.Settings = must[Settings](q, "settings", "global")
	}
	if resource == "snapshot" && user.Role == "admin" {
		for _, account := range h.config.Users {
			s.Users = append(s.Users, User{Name: account.Name, Role: account.Role})
		}
	}
	for i := range s.Tasks {
		s.Tasks[i].Prompt = redact.Text(s.Tasks[i].Prompt)
	}
	for i := range s.Schedules {
		s.Schedules[i].Prompt = redact.Text(s.Schedules[i].Prompt)
	}
	for i := range s.Projects {
		for j, arg := range s.Projects[i].Test {
			s.Projects[i].Test[j] = redact.Text(arg)
		}
	}
	if !want("settings") && !want("workers") && !want("models") && !want("workflows") && resource != "status" {
		return s
	}
	if h.config.GitHubToken != "" {
		s.Settings.Integrations = append(s.Settings.Integrations, "github")
	}
	if h.bridge != nil {
		for _, b := range h.bridge.Status() {
			s.Settings.Integrations = append(s.Settings.Integrations, b.Service)
		}
	}
	if resource == "settings" {
		return s
	}
	s.Workers = []Worker{}
	s.Models = []Model{}
	s.Workflows = []Workflow{}
	active := map[string]int{}
	for _, a := range all[struct{ WorkerID string }](q, "active") {
		// The hub limits its own reservations. Worker telemetry can lag
		// or include requests started outside this scheduler.
		s.ActiveAttempts++
		active[a.WorkerID]++
	}
	if resource == "workers" || resource == "status" {
		s.Workers = all[Worker](q, "worker")
		for i := range s.Workers {
			n := &s.Workers[i]
			n.Active = max(n.Active, active[n.ID])
		}
		return s
	}
	nodes := all[node](q, "worker")
	for _, n := range nodes {
		n.Active = max(n.Active, active[n.ID])
		s.Workers = append(s.Workers, n.Worker)
		for _, m := range n.Caps.Models {
			s.Models = append(s.Models, Model{ID: m.Provider + "/" + m.ID, Provider: m.Provider, Name: m.Name, Thinking: m.Reasoning, WorkerID: n.ID,
				Default:        n.Caps.DefaultModel == m.Provider+"/"+m.ID,
				ThinkingLevels: append([]string{}, m.Thinking...), Roles: append([]string{}, m.Roles...),
				ContextWindow: m.ContextWindow, InputUSD: m.InputUSD, OutputUSD: m.OutputUSD})
		}
	}
	for _, name := range routing.Workflows() {
		w := Workflow{ID: name, Description: routing.Description(name), Tools: routing.Requirements(name)}
		for _, n := range nodes {
			if n.Status != "online" || n.OMPVersion == "" || n.Error != "" {
				continue
			}
			if routing.NeedsSuperkit(name) && (!s.Settings.Superkit || !n.Caps.Superkit) {
				continue
			}
			w.Available = true
			for _, tool := range w.Tools {
				if !slices.Contains(n.Caps.Tools, tool) {
					w.Available = false
				}
			}
			if w.Available {
				break
			}
		}
		s.Workflows = append(s.Workflows, w)
	}
	return s
}

func (h *Hub) query(ctx context.Context, user User, resource, key, action string) (out any, err error) {
	return h.queryArchived(ctx, user, resource, key, action, "")
}

// archived filters task lists: "" hides archived tasks (the default), "all"
// includes them and "only" returns archived tasks alone. The snapshot always
// includes both so the dashboard can toggle without losing task details.
func (h *Hub) queryArchived(ctx context.Context, user User, resource, key, action, archived string) (out any, err error) {
	if resource == "tasks" && key == "" && archived != "" && archived != "all" && archived != "only" {
		return nil, invalid("archived must be all or only")
	}
	err = h.run(ctx, func(q *transaction) error {
		if key != "" {
			switch resource + "/" + action {
			case "sessions/messages":
				must[Session](q, "session", key)
				out = children[Message](q, "message", key)
			case "workers/samples":
				must[node](q, "worker", key)
				out = children[Worker](q, "sample", key)
			case "tasks/":
				task := must[Task](q, "task", key)
				task.Prompt = redact.Text(task.Prompt)
				out = task
			case "tasks/attempts":
				must[Task](q, "task", key)
				out = q.attempts(key)
			case "tasks/evidence":
				must[Task](q, "task", key)
				e, _ := get[evidence](q, "evidence", key)
				out = e
			case "sessions/":
				out = must[Session](q, "session", key)
			case "workers/":
				out = must[node](q, "worker", key).Worker
			case "projects/lessons":
				must[Project](q, "project", key)
				out = list[Lesson](q, "lesson", "AND parent=? ORDER BY rowid DESC", key)
			case "projects/":
				out = must[Project](q, "project", key)
			case "pulls/":
				out = must[Pull](q, "pull", key)
			case "watches/":
				out = must[githubwatch.Watch](q, "watch", key)
			case "watches/items":
				must[githubwatch.Watch](q, "watch", key)
				items, e := githubwatch.ListItems(ctx, q.Tx, key)
				if e != nil {
					return e
				}
				out = items
			default:
				return missing("route")
			}
			return q.err
		}
		if resource == "health" {
			state := "ok"
			if h.frozen {
				state = "restore_review"
			}
			out = map[string]any{"status": state, "version": instance.Version, "started_at": stamp(h.started), "user": user}
			return nil
		}
		if resource == "integrations" {
			if h.bridge == nil {
				out = []any{}
			} else {
				out = h.bridge.Status()
			}
			return nil
		}
		s := h.snapshot(q, user, resource, archived)
		switch resource {
		case "snapshot":
			out = s
		case "status":
			var nProjects, nSessions int
			q.fail(q.QueryRow("SELECT count(*) FROM records WHERE kind='project'").Scan(&nProjects))
			q.fail(q.QueryRow("SELECT count(*) FROM records WHERE kind='session'").Scan(&nSessions))
			counts := map[string]int{}
			rows, e := q.Query("SELECT json_extract(data,'$.status'), count(*) FROM records WHERE kind='task' AND coalesce(json_extract(data,'$.archived_at'),'')='' GROUP BY 1")
			if e != nil {
				return e
			}
			defer rows.Close()
			for rows.Next() {
				var state string
				var n int
				if e = rows.Scan(&state, &n); e != nil {
					return e
				}
				counts[state] = n
			}
			if e = rows.Err(); e != nil {
				return e
			}
			out = map[string]any{"version": s.Version, "started_at": s.StartedAt, "restore_pending": s.RestorePending, "workers": s.Workers, "projects": nProjects, "tasks": counts, "sessions": nSessions, "integrations": s.Settings.Integrations}
		case "projects":
			out = s.Projects
		case "tasks":
			out = s.Tasks
		case "sessions":
			out = s.Sessions
		case "agents":
			out = s.Agents
		case "workers":
			out = s.Workers
		case "models":
			out = s.Models
		case "workflows":
			out = s.Workflows
		case "approvals":
			out = s.Approvals
		case "pulls":
			out = s.Pulls
		case "schedules":
			out = s.Schedules
		case "logs":
			out = s.Logs
		case "usage":
			out = s.Usage
		case "settings":
			out = s.Settings
		case "watches":
			out = s.Watches
		case "watch_items":
			out = s.WatchItems
		default:
			return missing("route")
		}
		return q.err
	})
	return out, err
}

func filterArchived(tasks []Task, archived string) []Task {
	out := make([]Task, 0, len(tasks))
	for _, task := range tasks {
		switch archived {
		case "all":
			out = append(out, task)
		case "only":
			if task.ArchivedAt != "" {
				out = append(out, task)
			}
		default:
			if task.ArchivedAt == "" {
				out = append(out, task)
			}
		}
	}
	return out
}

func validateSettings(s Settings) error {
	if s.DailyBudget < 0 || s.MonthlyBudget < 0 || s.MaxAgents < 1 || s.MaxAgents > 32 || s.TimeoutSec < 30 || s.TimeoutSec > 604800 {
		return invalid("check budgets, max_agents 1–32 and timeout_sec 30–604800")
	}
	if s.ApprovalMode != "write" && s.ApprovalMode != "always-ask" {
		return invalid("approval_mode must be write or always-ask")
	}
	for name, policy := range s.Roles {
		if !slices.Contains(routing.Roles(), name) || len(policy.Failover) > 8 {
			return invalid("unknown role or too many failover models")
		}
		if err := validateModel(policy.Model, policy.Thinking); err != nil {
			return err
		}
		for _, m := range policy.Failover {
			if strings.TrimSpace(m) == "" || validateModel(m, "") != nil {
				return invalid("invalid failover model")
			}
		}
	}
	return nil
}
