// Package worker provides the durable local and OpenSSH worker protocol.
// Both transports start the same detached catdori worker-agent process.
package worker

import (
	"errors"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
)

// Target is operator configuration. Host is an OpenSSH destination (alone,
// never options). A remote Root is an absolute path on the remote worker.
// Pin Identity to HostInfo.Identity to detect a reinstalled worker or lost DB.
type Target struct {
	Host         string `json:"host,omitempty"` // empty = local
	Root         string `json:"root"`           // local may leave blank if Dir is absolute
	Identity     string `json:"identity,omitempty"`
	StateDir     string `json:"state_dir,omitempty"`     // local only
	OMP          string `json:"omp,omitempty"`           // local only
	SuperkitPath string `json:"superkit_path,omitempty"` // local only
}

// HostInfo reports measured capacity. MB fields are MiB, CPU is a percentage
// over a sampling interval; a failed measurement is recorded in Warnings.
type HostInfo struct {
	Identity   string            `json:"identity"`
	OS         string            `json:"os"`
	Arch       string            `json:"arch"`
	CPUs       int               `json:"cpus"`
	CPU        float64           `json:"cpu"`
	RAMMB      int64             `json:"ram_mb"`
	FreeMB     int64             `json:"free_mb"`
	DiskMB     int64             `json:"disk_mb"`
	DiskFreeMB int64             `json:"disk_free_mb"`
	Tools      map[string]string `json:"tools"`
	Warnings   []string          `json:"warnings,omitempty"`
	Active     int               `json:"active"`
}

// Job.ID is a globally unique attempt key. Preserve all fields when resending
// after an ambiguous transport error. A deliberate retry needs a new ID.
// Session is an opaque logical key, never a path. Reuse on the same worker,
// project and worktree to resume. Test is a trusted, administrator-defined argv.
type Job struct {
	ID           string      `json:"id"`
	TaskID       string      `json:"task_id"`
	Dir          string      `json:"dir"` // absolute or relative to Target.Root
	Session      string      `json:"session,omitempty"`
	Prompt       string      `json:"prompt,omitempty"`
	Model        string      `json:"model,omitempty"`
	Thinking     string      `json:"thinking,omitempty"`
	Role         string      `json:"role,omitempty"`
	Workflow     string      `json:"workflow,omitempty"`
	Superkit     bool        `json:"superkit,omitempty"`
	ApprovalMode string      `json:"approval_mode,omitempty"`
	AutoApprove  bool        `json:"auto_approve,omitempty"`
	MaxAgents    int         `json:"max_agents,omitempty"`
	MaxCost      float64     `json:"max_cost,omitempty"`    // absolute OMP limit on previously issued jobs
	TurnBudget   float64     `json:"turn_budget,omitempty"` // USD reserved for this attempt
	ReadOnly     bool        `json:"read_only,omitempty"`
	Images       []omp.Image `json:"images,omitempty"`
	TimeoutSec   int         `json:"timeout_sec,omitempty"`
	Mode         string      `json:"mode,omitempty"`     // run (default), review, verify, push, cleanup, regression, rollback
	Worktree     bool        `json:"worktree,omitempty"` // prepare isolated git tree in run mode
	Base         string      `json:"base,omitempty"`     // local base reference for prepare
	Fetch        bool        `json:"fetch,omitempty"`    // refresh repo base through verified origin before creating the tree
	Commit       bool        `json:"commit,omitempty"`   // commit after run
	Test         []string    `json:"test,omitempty"`     // verify commit after run, or for verify/regression/rollback
	Repo         string      `json:"repo,omitempty"`     // GitHub owner/name
	SHA          string      `json:"sha,omitempty"`      // exact commit for non-run modes

	// RequireHistory prevents a retry or follow-up from losing the prior conversation.
	RequireHistory bool        `json:"require_history,omitempty"`
	AllowedModels  []string    `json:"allowed_models,omitempty"`
	ReviewPart     *ReviewPart `json:"review_part,omitempty"`
}

const (
	Queued    = "queued"
	Running   = "running"
	Succeeded = "succeeded"
	Failed    = "failed"
	Canceled  = "canceled"
	Lost      = "lost" // executor exited without a final receipt; effects unknown
)

// ErrNotFound does not prove a remote launch failed. Reconcile with the
// original worker and same immutable Start request, never a second dispatch.
var ErrNotFound = errors.New("worker has no record of this attempt")
var ErrIdentity = errors.New("worker identity changed")
var ErrPruned = errors.New("worker receipt already acknowledged and pruned")
var ErrConflict = errors.New("worker attempt identity conflict")
var ErrBusy = errors.New("task or session already running on worker")
var ErrRejected = errors.New("worker rejected assignment")

type Event struct {
	Seq   int64     `json:"seq"`
	Time  time.Time `json:"time"`
	Event omp.Event `json:"event"`
}

// Snapshot.Cursor is the last returned event sequence, to pass to Poll.
// If More is true, drain the next pages before consuming any final result.
type Snapshot struct {
	ID         string             `json:"id"`
	Identity   string             `json:"identity"`
	State      string             `json:"state"`
	Error      string             `json:"error,omitempty"`
	Heartbeat  time.Time          `json:"heartbeat"`
	Progress   time.Time          `json:"progress"`
	Stage      string             `json:"stage"`
	Result     omp.Result         `json:"result"`
	Worktree   gitops.Worktree    `json:"worktree"`
	SHA        string             `json:"sha,omitempty"`
	Test       *gitops.TestResult `json:"test,omitempty"`
	Events     []Event            `json:"events,omitempty"`
	Cursor     int64              `json:"cursor"`
	More       bool               `json:"more,omitempty"`
	ReviewPart *ReviewPart        `json:"review_part,omitempty"`
}

func (s Snapshot) Terminal() bool {
	switch s.State {
	case Succeeded, Failed, Canceled, Lost:
		return true
	default:
		return false
	}
}
