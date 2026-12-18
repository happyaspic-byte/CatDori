package hub

import (
	"cmp"
	"slices"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// AttemptReport is a diagnostic projection. A worker success is only a
// claim. The gate separately checks its evidence before advancing a task.
type AttemptReport struct {
	ReviewPart   *worker.ReviewPart `json:"review_part,omitempty"`
	ID           string             `json:"id"`
	TaskID       string             `json:"task_id"`
	AgentID      string             `json:"agent_id"`
	SessionID    string             `json:"session_id"`
	WorkerID     string             `json:"worker_id"`
	Role         string             `json:"role"`
	Mode         string             `json:"mode"`
	Model        string             `json:"model"`
	Workflow     string             `json:"workflow"`
	Number       int                `json:"attempt_number"`
	State        string             `json:"state"`
	Stage        string             `json:"stage"`
	StartedAt    string             `json:"started_at"`
	Heartbeat    string             `json:"heartbeat"`
	LastProgress string             `json:"last_progress"`
	FinishedAt   string             `json:"finished_at"`
	Cursor       int64              `json:"cursor"`
	Misses       int                `json:"misses"`
	Error        string             `json:"error"`
	SHA          string             `json:"sha"`
	Test         *gitops.TestResult `json:"test,omitempty"`
}

func reportedAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return stamp(t)
}

func (q *transaction) attempts(taskID string) []AttemptReport {
	rows := make([]AttemptReport, 0)
	for _, kind := range []string{"receipt", "active"} {
		for _, r := range children[attempt](q, kind, taskID) {
			rows = append(rows, AttemptReport{
				ID: r.ID, TaskID: r.TaskID, AgentID: r.AgentID, SessionID: r.Job.Session, WorkerID: r.WorkerID,
				Role: r.Job.Role, Mode: r.Job.Mode, Model: cmp.Or(r.ObservedModel, r.Job.Model), Workflow: r.Job.Workflow,
				Number: r.Number, State: r.State, Stage: r.Stage, StartedAt: reportedAt(r.Started), Heartbeat: reportedAt(r.Heartbeat),
				LastProgress: reportedAt(r.LastProgress), FinishedAt: reportedAt(r.Finished),
				ReviewPart: r.ReviewPart, Cursor: r.Cursor, Misses: r.Misses, Error: redact.Text(r.Error), SHA: r.SHA, Test: r.Test,
			})
		}
	}
	slices.SortStableFunc(rows, func(a, b AttemptReport) int { return cmp.Compare(a.StartedAt, b.StartedAt) })
	return rows
}
