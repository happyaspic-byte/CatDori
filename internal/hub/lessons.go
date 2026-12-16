package hub

import (
	"fmt"
	"strings"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

// Lesson is an append-only incident with a separate resolution. Its text is
// operational history only. Never feed old errors or notes into agent prompts.
type Lesson struct {
	ID         string `json:"id"`
	ProjectID  string `json:"project_id"`
	TaskID     string `json:"task_id"`
	AgentID    string `json:"agent_id"`
	Role       string `json:"role"`
	Kind       string `json:"kind"`
	Class      string `json:"class"`
	Reason     string `json:"reason"`
	Occurrence int    `json:"occurrence"`
	CreatedAt  string `json:"created_at"`
	ResolvedAt string `json:"resolved_at"`
	Resolution string `json:"resolution"`
}

func (q *transaction) incident(t Task, a planStep, class, reason string) {
	bucket := instance.Digest(strings.Join([]string{t.ProjectID, t.Kind, a.Role, class}, "\x00"))
	count, _ := get[int](q, "lesson_count", bucket)
	x := Lesson{ID: id(), ProjectID: t.ProjectID, TaskID: t.ID, AgentID: a.ID, Role: a.Role, Kind: t.Kind, Class: class, Reason: short(redact.Text(reason), 2048), Occurrence: count + 1, CreatedAt: stamp(q.now)}
	q.put("lesson_count", bucket, t.ProjectID, x.Occurrence)
	q.put("lesson", x.ID, t.ProjectID, x)
	q.put("unresolved", x.ID, a.ID, x.ID)
	if count > 0 {
		q.log("warn", "lesson.repeated", t.ID, fmt.Sprintf("%s · %s · %d occurrences in %s", a.Role, class, x.Occurrence, t.Kind))
	}
}

func (q *transaction) recovered(t Task, a planStep, r attempt) {
	for _, key := range children[string](q, "unresolved", a.ID) {
		x := must[Lesson](q, "lesson", key)
		if x.ProjectID != t.ProjectID || x.TaskID != t.ID || x.AgentID != a.ID {
			q.fail(conflict("lesson ownership changed"))
			return
		}
		note := fmt.Sprintf("Stage succeeded on worker %s in attempt %s", r.WorkerID, r.ID)
		if a.SessionID != "" {
			session := must[Session](q, "session", a.SessionID)
			if session.Model != "" {
				note += " with " + session.Model
			}
		}
		if t.Commit != "" {
			note += " at " + t.Commit
		}
		x.Resolution = redact.Text(note)
		x.ResolvedAt = stamp(q.now)
		q.put("lesson", x.ID, x.ProjectID, x)
		q.remove("unresolved", x.ID)
		q.log("info", "lesson.recovered", t.ID, note)
	}
}

func (q *transaction) resolveLesson(o operation) (any, error) {
	if o.method != "POST" || o.key == "" {
		return nil, missing("route")
	}
	var in struct{ ID, Note string }
	if err := o.decode(&in); err != nil {
		return nil, err
	}
	in.Note = strings.TrimSpace(in.Note)
	if in.ID == "" || in.Note == "" || len(in.Note) > 4096 {
		return nil, invalid("provide lesson id and a note of 1–4096 bytes")
	}
	x := must[Lesson](q, "lesson", in.ID)
	if x.ProjectID != o.key {
		return nil, missing("lesson")
	}
	if x.ResolvedAt != "" {
		return nil, conflict("lesson already resolved")
	}
	x.Resolution = redact.Text(o.user.Name + " · " + in.Note)
	x.ResolvedAt = stamp(q.now)
	q.remove("unresolved", x.ID)
	q.put("lesson", x.ID, x.ProjectID, x)
	q.log("info", "lesson.resolved", x.TaskID, o.user.Name+" · "+x.ID)
	return x, q.err
}
