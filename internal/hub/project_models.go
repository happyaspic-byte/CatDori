package hub

import (
	"slices"

	"github.com/happyaspic-byte/CatDori/internal/routing"
)

func (p Project) checkModel(model string) error {
	if model != "" && len(p.AllowedModels) != 0 && !slices.Contains(p.AllowedModels, model) {
		return invalid("model not allowed for this project; choose an allowed model or automatic selection")
	}
	return nil
}

// With a project list an empty selector must survive planning, including
// workflow selection. Resolve role preferences against the chosen worker
// only when a slot is actually reserved.
func (p Project) planningRoles(roles map[string]routing.Role) map[string]routing.Role {
	if len(p.AllowedModels) == 0 {
		return roles
	}
	out := make(map[string]routing.Role, len(roles))
	for name, role := range roles {
		out[name] = routing.Role{Thinking: role.Thinking}
	}
	return out
}

func (p Project) offers(n node, model string) bool {
	if len(p.AllowedModels) == 0 {
		return offersModel(n, model)
	}
	// A missing catalog is not evidence that the worker can honor a list.
	for _, m := range n.Caps.Models {
		id := m.Provider + "/" + m.ID
		if (model == "" || id == model) && slices.Contains(p.AllowedModels, id) {
			return true
		}
	}
	return false
}

// A running process has a frozen catalog. A follow-up must reopen its
// history on the original worker, even when another worker offers the ID.
func (q *transaction) sessionOffers(p Project, a planStep, model string) bool {
	if a.AttemptID != "" {
		return slices.Contains(must[attempt](q, "active", a.AttemptID).Job.AllowedModels, model)
	}
	if model == "" || model == a.Model {
		return true
	}
	workerID := a.WorkerID
	if workerID == "" {
		workerID = must[Task](q, "task", a.TaskID).WorkerID
	}
	if workerID == "" {
		return true
	}
	n := must[node](q, "worker", workerID)
	return len(n.Caps.Models) == 0 || p.offers(n, model)
}

// Bind a concrete ID in the same transaction as the worker reservation.
// Explicit choices and retries already have an ID and never advance the
// project cursor. Only automatic assignments get pool-based failover.
func (q *transaction) bindProjectModel(p Project, n node, role routing.Role, a *planStep) []string {
	if len(p.AllowedModels) == 0 || a.SessionID == "" {
		return nil
	}
	offered := make(map[string]bool, len(n.Caps.Models))
	for _, m := range n.Caps.Models {
		offered[m.Provider+"/"+m.ID] = true
	}
	var available []string
	for _, id := range p.AllowedModels {
		if offered[id] {
			available = append(available, id)
		}
	}
	if len(available) == 0 || a.Model != "" && !slices.Contains(available, a.Model) {
		q.fail(conflict("no allowed project model for this assignment"))
		return nil
	}
	if a.Model != "" {
		return available
	}

	if slices.Contains(available, role.Model) {
		a.Model = role.Model
	} else {
		last, _ := get[string](q, "model_cursor", p.ID)
		start := slices.Index(p.AllowedModels, last) + 1
		for i := range p.AllowedModels {
			id := p.AllowedModels[(start+i)%len(p.AllowedModels)]
			if offered[id] {
				a.Model = id
				break
			}
		}
		q.put("model_cursor", p.ID, "", a.Model)
	}
	// Prefer eligible role fallbacks, then the remaining pool in turn.
	a.Failover = nil
	seen := map[string]bool{a.Model: true}
	add := func(id string) {
		if !seen[id] {
			a.Failover = append(a.Failover, id)
			seen[id] = true
		}
	}
	for _, id := range role.Failover {
		if slices.Contains(p.AllowedModels, id) {
			add(id)
		}
	}
	start := slices.Index(p.AllowedModels, a.Model) + 1
	for i := range p.AllowedModels {
		add(p.AllowedModels[(start+i)%len(p.AllowedModels)])
	}
	session := must[Session](q, "session", a.SessionID)
	session.Model, session.Limit, session.ResetsAt = a.Model, "", 0
	q.put("session", session.ID, a.TaskID, session)
	q.log("info", "model.selected", a.TaskID, a.Role+" · "+a.Model)
	return available
}
