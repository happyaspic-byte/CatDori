// Package routing provides deterministic CatDori planning and admission policies.
// All inputs are snapshots. The caller owns persistence, atomic reservation and I/O.
package routing

import "time"

// Role can name any OMP provider/model, including a user-defined router.
// An empty model leaves selection to OMP; Failover is ordered.
type Role struct {
	Model    string   `json:"model,omitempty"`
	Thinking string   `json:"thinking,omitempty"`
	Failover []string `json:"failover,omitempty"`
}

type Input struct {
	RequireReview       bool            `json:"-"` // Operator policy requires review for a writable Git worktree.
	Prompt              string          `json:"prompt"`
	Kind                string          `json:"kind,omitempty"`
	Model               string          `json:"model,omitempty"`
	Thinking            string          `json:"thinking,omitempty"`
	Workflow            string          `json:"workflow,omitempty"`
	Roles               map[string]Role `json:"roles,omitempty"`
	Superkit            bool            `json:"superkit"`
	SuperkitUnavailable bool            `json:"superkit_unavailable,omitempty"` // No eligible installation for automatic routing. Explicit requests still require Superkit.
	Tools               []string        `json:"tools"`                          // nil means unknown, [] means none.
	Agents              int             `json:"agents,omitempty"`               // Optional upper bound on generated steps, excluding any external gate.
	DependencyCount     int             `json:"dependency_count,omitempty"`
	BudgetUSD           float64         `json:"budget_usd,omitempty"`   // Positive remaining budget limits planning. Hub enforces spend.
	EstimateUSD         float64         `json:"estimate_usd,omitempty"` // Caller estimate for one normal turn; 0 means unknown.
}

type Decision struct {
	Kind     string `json:"kind"`
	Workflow string `json:"workflow"`
	Heavy    bool   `json:"heavy"`
	MemoryMB int    `json:"memory_mb"` // MiB reserved per concurrently dispatched step.
	DiskMB   int    `json:"disk_mb"`
	Steps    []Step `json:"steps"`
	Reason   string `json:"reason"`
	Error    string `json:"error,omitempty"` // Reject this request before dispatch when nonempty.
}

// Step is a unit of work. Execute equal stages concurrently. Advance only after
// every step of the current stage succeeds. At most one step has write access.
type Step struct {
	Stage       int      `json:"stage"`
	Role        string   `json:"role"`
	Model       string   `json:"model,omitempty"`
	Thinking    string   `json:"thinking,omitempty"`
	Workflow    string   `json:"workflow,omitempty"`
	Instruction string   `json:"instruction"`
	ReadOnly    bool     `json:"read_only"`
	Failover    []string `json:"failover,omitempty"`
}

// Worker contains a recent observation and currently committed reservations.
// Filter workers to the project's allowed hosts and confirmed liveness before
// scoring. Reserve memory/disk for accepted runs the last sample has yet to see.
type Worker struct {
	ID                         string
	Online                     bool
	Weight                     int
	Active, Limit, Heavy       int
	CPU                        float64
	CPUs                       int
	RAMMB, FreeMB, DiskFreeMB  int64
	ReservedMB, ReservedDiskMB int64
	LastAssigned               time.Time
}

type Need struct {
	Heavy            bool
	MemoryMB, DiskMB int
}

// Watch distinguishes transport heartbeat from useful work. A zero timestamp
// falls back to Started. Stage tracks the last nudge within a progress interval.
type Watch struct {
	Started, Heartbeat, Progress time.Time
	Stage                        int
	Waiting, LongRunning         bool
}

// Action is the result of Evaluate(now, watch). Dead means check ownership,
// not permission to launch a second copy.
type Action string

const (
	Healthy  Action = ""
	Nudge    Action = "nudge"
	Escalate Action = "escalate"
	Dead     Action = "dead"
)

type Failure struct {
	Class    string        `json:"class"`
	Retry    bool          `json:"retry"`
	Failover bool          `json:"failover"`
	Delay    time.Duration `json:"-"`
}
