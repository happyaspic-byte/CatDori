package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/happyaspic-byte/CatDori/internal/messaging"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

// Bot user IDs have meaning only in the authenticated provider + project
// scope. Replies do not reveal whether a foreign task or dialog exists.
func (h *Hub) handleMessenger(ctx context.Context, r messaging.Request) (messaging.Reply, error) {
	var out messaging.Reply
	err := h.run(ctx, func(q *transaction) error {
		if r.Key == "" || r.Service == "" || r.UserID == "" {
			return invalid("invalid message identity")
		}
		ns := strings.Join([]string{r.Service, r.ProjectID, r.UserID}, "/")
		key := ns + "/" + r.Key
		if cached, ok := get[messaging.Reply](q, "bot_reply", key); ok {
			out = cached
			return nil
		}
		if r.Role != "operator" && r.Role != "admin" && r.Action != "status" {
			return invalid("operator required")
		}
		p := must[Project](q, "project", r.ProjectID)
		if q.err != nil {
			return q.err
		}
		conversation := ns + "/" + r.Conversation
		var t Task
		if r.TaskID != "" {
			var ok bool
			t, ok = get[Task](q, "task", r.TaskID)
			if !ok || t.ProjectID != p.ID {
				return missing("task")
			}
		}
		switch r.Action {
		case "chat", "create":
			if r.Action == "chat" {
				if t.ID == "" {
					if tid, ok := get[string](q, "conversation", conversation); ok {
						prior := must[Task](q, "task", tid)
						if prior.ProjectID != r.ProjectID {
							return missing("task")
						}
						if prior.Status != Canceled && prior.Status != Failed {
							t = prior
						}
					}
				}
				if t.ID != "" {
					for _, a := range children[planStep](q, "agent", t.ID) {
						if a.Mode != "run" || a.Status != Running && !(a.Status == Completed && t.Status == Completed && t.AgentCount == 1) {
							continue
						}
						if err := q.follow(a.SessionID, r.Text); err != nil {
							return err
						}
						out = messaging.Reply{TaskID: t.ID, Text: "Message queued"}
						break
					}
					if out.TaskID == "" {
						return conflict("session is not accepting input yet")
					}
					break
				}
			}
			in := Input{ProjectID: p.ID, Prompt: r.Text, Priority: 50, MaxRetries: 1}
			if r.Action == "chat" {
				in.Kind = "question"
				in.AgentCount = 1
				in.Workflow = "none"
			}
			newTask, err := q.create(in, "messenger:"+r.Service)
			if err != nil {
				return err
			}
			if r.Action == "chat" {
				q.put("conversation", conversation, p.ID, newTask.ID)
			}
			out = messaging.Reply{TaskID: newTask.ID, Text: "Queued · " + newTask.ID}
		case "approve", "reject", "answer":
			if r.Role != "admin" {
				return invalid("admin required")
			}
			d := must[dialog](q, "dialog", r.ApprovalID)
			owner, ok := get[Task](q, "task", d.TaskID)
			if !ok || owner.ProjectID != p.ID || t.ID != "" && owner.ID != t.ID {
				return missing("dialog")
			}
			if (r.Action == "answer") != (d.Kind == "question") {
				return invalid("dialog action mismatch")
			}
			if err := q.answer(&d, r.Action != "reject", r.Text); err != nil {
				return err
			}
			out.Text = d.Status
		case "status":
			if t.ID == "" {
				tasks := list[Task](q, "task", "AND parent=? ORDER BY rowid DESC LIMIT 10", p.ID)
				out.Text = p.Name
				for _, task := range tasks {
					out.Text += fmt.Sprintf("\n%s · %s · %s", task.ID, task.Status, task.Title)
				}
			} else {
				out.Text = fmt.Sprintf("%s · %s · %d%%\n%s", t.Title, t.Status, t.Progress, t.Reason)
			}
		case "artifact":
			if t.ID == "" || t.Result == "" {
				return conflict("no result available")
			}
			out.Text = t.Title
			out.File = &messaging.File{Name: "catdori-" + t.ID + ".txt", Data: []byte(t.Result)}
		case "model":
			if t.ID == "" {
				tid := must[string](q, "conversation", conversation)
				t = must[Task](q, "task", tid)
				if t.ProjectID != p.ID {
					return missing("task")
				}
			}
			fields := strings.Fields(r.Text)
			if len(fields) < 1 || len(fields) > 2 {
				return invalid("expected a model and optional thinking level")
			}
			for _, a := range children[planStep](q, "agent", t.ID) {
				if a.Mode != "run" || a.Role == "reviewer" {
					continue
				}
				var thinking *string
				if len(fields) == 2 {
					thinking = &fields[1]
				}
				if err := q.changeModel(a.SessionID, &fields[0], thinking); err != nil {
					return err
				}
				out.Text = "Model selection saved"
			}
			if out.Text == "" {
				return missing("session")
			}
		case "pause", "resume", "cancel", "retry":
			if t.ID == "" {
				return missing("task")
			}
			if err := q.action(&t, r.Action); err != nil {
				return err
			}
			out.Text = t.Status
		default:
			return invalid("unknown bot operation")
		}
		out.Text = redact.Text(out.Text)
		q.log("info", "messenger."+r.Action, t.ID, ns)
		if r.Action != "status" && r.Action != "artifact" {
			q.put("bot_reply", key, r.ProjectID, out)
		}
		return q.err
	})
	var p *problem
	if errors.As(err, &p) {
		return messaging.Reply{Text: p.text}, nil
	}
	if err == nil {
		h.wake()
	}
	return out, err
}
