package hub

import (
	"context"
	"slices"
	"strings"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/routing"
)

func (h *Hub) snapshot(q *transaction, user User) Snapshot {
	s := Snapshot{RestorePending: h.frozen, User: user, Version: instance.Version, StartedAt: stamp(h.started),
		Projects: all[Project](q, "project"), Tasks: list[Task](q, "task", "ORDER BY rowid DESC"),
		Sessions: list[Session](q, "session", "ORDER BY rowid DESC"), Agents: all[Agent](q, "agent"),
		Workers: []Worker{}, Models: []Model{}, Workflows: []Workflow{},
		Approvals: list[Approval](q, "dialog", "ORDER BY rowid DESC"), Pulls: list[Pull](q, "pull", "ORDER BY rowid DESC"),
		Schedules: all[Schedule](q, "schedule"), Logs: list[Log](q, "log", "ORDER BY rowid DESC LIMIT 500"),
		Usage:    list[Usage](q, "usage", "ORDER BY rowid DESC"),
		Settings: must[Settings](q, "settings", "global"),
	}
	if user.Role == "admin" {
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
	if h.config.GitHubToken != "" {
		s.Settings.Integrations = append(s.Settings.Integrations, "github")
	}
	if h.bridge != nil {
		for _, b := range h.bridge.Status() {
			s.Settings.Integrations = append(s.Settings.Integrations, b.Service)
		}
	}
	active := map[string]int{}
	for _, a := range all[attempt](q, "active") {
		active[a.WorkerID]++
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
		s := h.snapshot(q, user)
		switch resource {
		case "snapshot":
			out = s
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
		default:
			return missing("route")
		}
		return q.err
	})
	return out, err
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
