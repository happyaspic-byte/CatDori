package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/routing"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

var forbidden = &problem{http.StatusForbidden, "insufficient privileges"}
var validBase = regexp.MustCompile(`^[[:alnum:]_][[:alnum:]_./-]*$`)

type operation struct {
	user                                     User
	method, resource, key, action, requestID string
	body                                     []byte
	query                                    url.Values
}

func (o operation) decode(dst any) error {
	if len(o.body) == 0 {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(o.body))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || !errors.Is(d.Decode(new(any)), io.EOF) || !bytes.HasPrefix(bytes.TrimSpace(o.body), []byte("{")) {
		return invalid("invalid JSON object or unsupported field")
	}
	return nil
}
func (o operation) permissions() error {
	if o.user.Role == "admin" {
		return nil
	}
	if o.user.Role == "operator" && o.resource == "projects" && o.action == "lessons" && o.method == "POST" {
		return nil
	}
	if o.user.Role != "operator" || o.resource == "projects" || o.resource == "workers" || o.resource == "settings" || o.resource == "approvals" || o.resource == "watches" || o.action == "rollback" {
		return forbidden
	}
	return nil
}

func (h *Hub) mutate(ctx context.Context, o operation) (result any, err error) {
	if err = o.permissions(); err != nil {
		return nil, err
	}
	if h.frozen {
		return nil, conflict("restore review pending; stop service and run catdori restore --activate --yes")
	}
	if o.resource == "projects" && o.action == "issues" && o.method == "POST" {
		return h.issues(ctx, o)
	}
	err = h.run(ctx, func(q *transaction) error {
		switch o.resource {
		case "projects":
			if o.action == "lessons" {
				result, err = q.resolveLesson(o)
			} else {
				result, err = q.project(o, h.home)
			}
		case "workers":
			result, err = q.worker(o)
		case "tasks":
			result, err = q.task(o)
		case "sessions":
			result, err = q.session(o)
		case "approvals":
			if o.method != "POST" || o.key == "" || o.action != "approve" && o.action != "reject" {
				return missing("route")
			}
			d := must[dialog](q, "dialog", o.key)
			var in struct {
				Answer string `json:"answer"`
			}
			if err = o.decode(&in); err != nil {
				return err
			}
			err = q.answer(&d, o.action == "approve", in.Answer)
			result = d.Approval
		case "schedules":
			result, err = q.schedule(o)
		case "watches":
			result, err = q.watchOperation(o)
		case "pulls":
			if o.method != "POST" || o.action != "refresh" {
				return missing("route")
			}
			p := must[Pull](q, "pull", o.key)
			e := must[evidence](q, "evidence", p.TaskID)
			if !e.Merging {
				e.Next = q.now
				q.put("evidence", p.TaskID, "", e)
			}
			result = p
		case "settings":
			if o.method != "PATCH" || o.key != "" {
				return missing("route")
			}
			s := must[Settings](q, "settings", "global")
			var fields map[string]json.RawMessage
			if err = o.decode(&fields); err != nil {
				return err
			}
			if _, ok := fields["roles"]; ok {
				s.Roles = map[string]routing.Role{}
			}
			if err = o.decode(&s); err != nil {
				return err
			}
			if s.Roles == nil {
				s.Roles = map[string]routing.Role{}
			}
			s.Integrations = []string{}
			if err = validateSettings(s); err != nil {
				return err
			}
			q.put("settings", "global", "", s)
			result = s
		default:
			return missing("route")
		}
		if err != nil {
			return err
		}
		q.log("info", "api."+strings.ToLower(o.method)+"."+o.resource, "", strings.TrimSpace(o.user.Name+" "+o.key+" "+o.action))
		return q.err
	})
	if err == nil {
		h.wake()
	}
	if result == nil {
		result = map[string]bool{"ok": err == nil}
	}
	return result, err
}
func (h *Hub) issues(ctx context.Context, o operation) (result any, err error) {
	var p Project
	err = h.run(ctx, func(q *transaction) error {
		p = must[Project](q, "project", o.key)
		if p.Repo == "" {
			return invalid("no GitHub repository configured")
		}
		if o.method == "POST" {
			q.log("info", "github.issue.create", "", o.user.Name+" "+p.Repo)
		}
		return q.err
	})
	if err != nil {
		return nil, err
	}
	if o.method == "GET" {
		result, err = h.github.Issues(ctx, p.Repo)
	} else {
		var in struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		if e := o.decode(&in); e != nil {
			return nil, e
		}
		result, err = h.github.CreateIssue(ctx, p.Repo, in.Title, in.Body)
	}
	if err != nil {
		return nil, &problem{502, "GitHub: " + short(redact.Text(err.Error()), 512)}
	}
	return result, nil
}

func (q *transaction) project(o operation, home string) (any, error) {
	p := Project{ID: id(), CreatedAt: stamp(q.now)}
	if o.action != "" {
		return nil, missing("route")
	}
	if o.method == "PATCH" && o.key != "" {
		p = must[Project](q, "project", o.key)
		for _, t := range children[Task](q, "task", p.ID) {
			if !terminal(t.Status) || len(children[attempt](q, "active", t.ID)) > 0 {
				return nil, conflict("project has unfinished work")
			}
		}
		var changes map[string]json.RawMessage
		if err := o.decode(&changes); err != nil {
			return nil, err
		}
		for k := range changes {
			if strings.EqualFold(k, "paths") {
				p.Paths = nil
			}
		}
	} else if o.method != "POST" || o.key != "" {
		return nil, missing("route")
	}
	key, created := p.ID, p.CreatedAt
	if err := o.decode(&p); err != nil {
		return nil, err
	}
	p.ID = key
	p.CreatedAt = created
	p.Name = strings.TrimSpace(p.Name)
	seen := make(map[string]bool)
	models := p.AllowedModels[:0]
	for _, model := range p.AllowedModels {
		if !omp.ExactModelID(model) {
			return nil, invalid("allowed_models requires exact provider/model IDs")
		}
		if !seen[model] {
			models = append(models, model)
			seen[model] = true
		}
	}
	p.AllowedModels = models
	if p.Name == "" || len(p.Name) > 128 || p.Path == "" || strings.ContainsRune(p.Path, 0) || filepath.Dir(p.Path) == p.Path {
		return nil, invalid("provide a project name and a dedicated project directory")
	}
	if filepath.IsAbs(p.Path) {
		canonical, err := localPath(p.Path, home)
		if err != nil {
			return nil, err
		}
		p.Path = canonical
	} else if !remotePath(p.Path) {
		return nil, invalid("relative SSH project path must be below the worker root")
	}
	if p.Paths == nil {
		p.Paths = map[string]string{}
	}
	if p.Test == nil {
		p.Test = []string{}
	}
	if p.RequiredChecks == nil {
		p.RequiredChecks = []string{}
	}
	for key, path := range p.Paths {
		if key == "local" || !remotePath(path) {
			return nil, invalid("worker paths must be relative to the configured root")
		}
	}
	if p.Repo != "" && !gitops.ValidRepo(p.Repo) {
		return nil, invalid("expected GitHub owner/repository")
	}
	if p.Base != "" && (!validBase.MatchString(p.Base) || strings.Contains(p.Base, "..") || strings.HasSuffix(p.Base, "/")) {
		return nil, invalid("invalid base branch")
	}
	if len(p.Test) > 0 && (strings.TrimSpace(p.Test[0]) == "" || !p.Worktree) {
		return nil, invalid("test command requires an isolated worktree")
	}
	for _, s := range p.Test {
		if strings.ContainsRune(s, 0) || redact.Text(s) != s {
			return nil, invalid("invalid or sensitive test argument")
		}
	}
	if p.AutoPR && (!p.Worktree || p.Repo == "" || p.Base == "" || p.Base == "HEAD" || strings.HasPrefix(p.Base, "refs/") || strings.HasPrefix(p.Base, "origin/") || len(p.Test) == 0) {
		return nil, invalid("auto_pr requires worktree, repo, short base branch name and test argv")
	}
	if p.AutoMerge && (!p.AutoPR || len(p.RequiredChecks) == 0) {
		return nil, invalid("auto_merge requires auto_pr and named checks")
	}
	for _, check := range p.RequiredChecks {
		if strings.TrimSpace(check) == "" {
			return nil, invalid("empty required check")
		}
	}
	for _, other := range all[Project](q, "project") {
		if other.ID != p.ID && (strings.EqualFold(other.Name, p.Name) || other.Path == p.Path) {
			return nil, conflict("project name or path already registered")
		}
	}
	prev, exists := get[Project](q, "project", p.ID)
	if p.AutoApprove != prev.AutoApprove {
		action := "disabled"
		if p.AutoApprove {
			action = "enabled"
		}
		q.log("info", "project.auto_approve", "", o.user.Name+" · "+p.ID+" · "+action)
	}
	if exists && policyHash(prev) != policyHash(p) {
		if !slices.Equal(prev.AllowedModels, p.AllowedModels) {
			q.remove("model_cursor", p.ID)
		}
		// After a path or execution policy change, the next main-channel
		// message must open a fresh session under the new policy. Existing
		// conversations keep their history and cannot be resumed across scopes.
		q.exec("DELETE FROM records WHERE kind='conversation' AND parent=?", p.ID)
		for _, schedule := range children[Schedule](q, "schedule", p.ID) {
			if schedule.Enabled {
				return nil, conflict("disable active schedules before changing project policy")
			}
		}
	}
	q.put("project", p.ID, "", p)
	projects := all[Project](q, "project")
	for _, w := range all[node](q, "worker") {
		if err := checkDistinct(w, projects); err != nil {
			return nil, err
		}
	}
	return p, q.err
}
func (q *transaction) worker(o operation) (any, error) {
	n := node{Worker: Worker{ID: id(), Slots: 1, Weight: 1, Status: "unknown", Tools: []string{}, Projects: []string{}}}
	if o.key != "" {
		n = must[node](q, "worker", o.key)
	}
	switch {
	case o.method == "DELETE" && o.key != "" && o.action == "":
		if o.key == "local" {
			return nil, invalid("cannot remove built-in worker; drain it instead")
		}
		for _, a := range all[attempt](q, "active") {
			if a.WorkerID == o.key {
				return nil, conflict("worker still owns an attempt")
			}
		}
		for _, t := range all[Task](q, "task") {
			if t.WorkerID == o.key && !terminal(t.Status) {
				return nil, conflict("worker owns unfinished work")
			}
		}
		q.remove("worker", o.key)
		return nil, q.err
	case o.method == "POST" && o.key != "" && o.action == "probe":
		n.UpdatedAt = ""
		n.Inspected = time.Time{}
	case o.method == "POST" && o.key == "":
		var in struct {
			Name          string `json:"name"`
			Host          string `json:"host"`
			Root          string `json:"root"`
			Slots, Weight int
			Projects      []string
		}
		in.Slots = 1
		in.Weight = 1
		if err := o.decode(&in); err != nil {
			return nil, err
		}
		n.Name = strings.TrimSpace(in.Name)
		n.Root = in.Root
		n.Host = in.Host
		n.Slots = in.Slots
		n.Weight = in.Weight
		n.Projects = in.Projects
		if n.Name == "" || len(n.Name) > 128 || n.Host == "" || n.Root == "/" {
			return nil, invalid("supply a worker name, SSH host and dedicated absolute root")
		}
		if err := worker.Validate(worker.Target{Host: n.Host, Root: n.Root}); err != nil {
			return nil, invalid(err.Error())
		}
		for _, w := range all[node](q, "worker") {
			if strings.EqualFold(w.Name, n.Name) || w.Host == n.Host {
				return nil, conflict("worker name or SSH destination already registered")
			}
		}
	case o.method == "PATCH" && o.key != "" && o.action == "":
		in := struct {
			Slots, Weight int
			Projects      []string
			Status        string
		}{n.Slots, n.Weight, n.Projects, ""}
		if err := o.decode(&in); err != nil {
			return nil, err
		}
		n.Slots = in.Slots
		n.Weight = in.Weight
		n.Projects = in.Projects
		if in.Status != "" {
			if in.Status != "unknown" && in.Status != "draining" {
				return nil, invalid("use draining or unknown")
			}
			n.Status = in.Status
			n.UpdatedAt = ""
		}
	default:
		return nil, missing("route")
	}
	if n.Slots < 1 || n.Slots > 32 || n.Weight < 1 || n.Weight > 100 {
		return nil, invalid("worker slots 1–32 and weight 1–100 required")
	}
	if n.Projects == nil {
		n.Projects = []string{}
	}
	for _, k := range n.Projects {
		must[Project](q, "project", k)
	}
	if err := checkDistinct(n, all[Project](q, "project")); err != nil {
		return nil, err
	}
	q.put("worker", n.ID, "", n)
	return n.Worker, q.err
}
func (q *transaction) task(o operation) (any, error) {
	if o.method == "POST" && o.key == "" {
		in := Input{Priority: 50, MaxRetries: 1}
		if err := o.decode(&in); err != nil {
			return nil, err
		}
		key := instance.Digest(o.user.Name + "\x00" + o.requestID)
		hash := instance.Digest(string(o.body))
		if o.requestID != "" {
			if cached, ok := get[[2]string](q, "dedup", key); ok {
				if cached[0] != hash {
					return nil, conflict("idempotency key already used with another payload")
				}
				existing := must[Task](q, "task", cached[1])
				existing.Prompt = redact.Text(existing.Prompt)
				return existing, q.err
			}
		}
		t, err := q.create(in, "api:"+o.user.Name)
		if err == nil && o.requestID != "" {
			q.put("dedup", key, t.ID, [2]string{hash, t.ID})
		}
		t.Prompt = redact.Text(t.Prompt)
		return t, err
	}
	t := must[Task](q, "task", o.key)
	if q.err != nil {
		return nil, q.err
	}
	var err error
	switch {
	case o.method == "PATCH" && o.action == "":
		in := t.Input
		if err = o.decode(&in); err == nil {
			err = q.editTask(&t, in)
		}
	case o.method == "POST" && o.action == "rollback":
		err = q.rollback(&t)
	case o.method == "POST" && o.action != "":
		err = q.action(&t, o.action)
	default:
		return nil, missing("route")
	}
	t.Prompt = redact.Text(t.Prompt)
	return t, err
}
func (q *transaction) session(o operation) (any, error) {
	s := must[Session](q, "session", o.key)
	if q.err != nil {
		return nil, q.err
	}
	switch {
	case o.method == "PATCH" && o.action == "":
		var in struct{ Model, Thinking *string }
		if err := o.decode(&in); err != nil {
			return nil, err
		}
		if in.Model == nil && in.Thinking == nil {
			return nil, invalid("supply a model or thinking level")
		}
		if err := q.changeModel(o.key, in.Model, in.Thinking); err != nil {
			return nil, err
		}
	case o.method == "POST" && o.action == "message":
		var in struct{ Text string }
		if err := o.decode(&in); err != nil {
			return nil, err
		}
		if err := q.follow(o.key, in.Text); err != nil {
			return nil, err
		}
	case o.method == "POST" && s.Status == Running && slices.Contains([]string{"compact", "state"}, o.action):
		if o.action == "compact" && len(must[Project](q, "project", s.ProjectID).AllowedModels) > 0 {
			return nil, conflict("OMP compaction cannot guarantee the project model list")
		}
		for _, a := range children[planStep](q, "agent", s.TaskID) {
			if a.SessionID == s.ID && a.AttemptID != "" {
				q.control(a.AttemptID, omp.Control{Kind: o.action})
			}
		}
	default:
		return nil, missing("route")
	}
	return must[Session](q, "session", s.ID), q.err
}
func (q *transaction) schedule(o operation) (any, error) {
	s := Schedule{ID: id()}
	if o.action != "" {
		return nil, missing("route")
	}
	if o.key != "" {
		s = must[Schedule](q, "schedule", o.key)
		if o.method == "DELETE" {
			q.remove("schedule", o.key)
			return nil, q.err
		}
		if o.method != "PATCH" {
			return nil, missing("route")
		}
	} else if o.method != "POST" {
		return nil, missing("route")
	}
	key, last := s.ID, s.LastAt
	if err := o.decode(&s); err != nil {
		return nil, err
	}
	s.ID = key
	s.LastAt = last
	must[Project](q, "project", s.ProjectID)
	if strings.TrimSpace(s.Prompt) == "" || strings.TrimSpace(s.Name) == "" || len(s.Name) > 128 || len(s.Prompt) > 64000 {
		return nil, invalid("invalid schedule name or prompt")
	}
	next, err := schedule(s.Cron, q.now)
	if err != nil {
		return nil, err
	}
	s.NextAt = next
	q.put("schedule", s.ID, s.ProjectID, s)
	s.Prompt = redact.Text(s.Prompt)
	return s, q.err
}
