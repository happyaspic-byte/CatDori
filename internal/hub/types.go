// Package hub owns durable coordination. The public types below are projections;
// provider credentials, raw jobs and private worker receipts are never API fields.
package hub

import (
	"github.com/happyaspic-byte/CatDori/internal/githubwatch"
	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/routing"
	"github.com/happyaspic-byte/CatDori/internal/worker"
	"time"
)

const (
	Queued    = "queued"
	Running   = "running"
	Paused    = "paused"
	Waiting   = "waiting"
	Blocked   = "blocked"
	Review    = "review"
	Completed = "completed"
	Failed    = "failed"
	Canceled  = "canceled"
)

type User struct {
	Name string `json:"name"`
	Role string `json:"role"`
}
type Project struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Path           string            `json:"path"`
	Paths          map[string]string `json:"paths"` // remote worker -> relative project path
	Repo           string            `json:"repo"`
	Base           string            `json:"base"`
	Test           []string          `json:"test"`
	Worktree       bool              `json:"worktree"`
	AutoPR         bool              `json:"auto_pr"`
	AutoMerge      bool              `json:"auto_merge"`
	RequiredChecks []string          `json:"required_checks"`
	AllowedModels  []string          `json:"allowed_models,omitempty"` // omit to preserve existing project policy hashes
	Persistent     bool              `json:"persistent,omitempty"`
	AutoApprove    bool              `json:"auto_approve,omitempty"`
	CreatedAt      string            `json:"created_at"`
}

type Input struct {
	ProjectID    string   `json:"project_id"`
	Title        string   `json:"title"`
	Prompt       string   `json:"prompt"`
	Kind         string   `json:"kind"`
	Workflow     string   `json:"workflow"`
	Model        string   `json:"model"`
	Thinking     string   `json:"thinking"`
	Priority     int      `json:"priority"`
	AgentCount   int      `json:"agent_count"`
	MaxRetries   int      `json:"max_retries"`
	Dependencies []string `json:"dependencies"`
	EstimateUSD  float64  `json:"estimate_usd"`
}

// ReviewProgress accounts for partial verdicts only. Only a separate
// cross-file verdict may set Complete and the commit's review SHA.
type ReviewProgress struct {
	Parts    int    `json:"parts"`
	Approved int    `json:"approved"`
	Bytes    int    `json:"bytes"`
	Digest   string `json:"digest"`
	Complete bool   `json:"complete"`
}

type Task struct {
	Input
	ID             string          `json:"id"`
	Status         string          `json:"status"`
	Reason         string          `json:"reason"`
	Progress       int             `json:"progress"`
	WorkerID       string          `json:"worker_id"`
	Heavy          bool            `json:"heavy"`
	MemoryMB       int             `json:"memory_mb"`
	DiskMB         int             `json:"disk_mb"`
	Attempts       int             `json:"attempts"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	FinishedAt     string          `json:"finished_at"`
	ArchivedAt     string          `json:"archived_at,omitempty"`
	Commit         string          `json:"commit"`
	Branch         string          `json:"branch"`
	Result         string          `json:"result"`
	Cost           float64         `json:"cost"`
	CostKnown      bool            `json:"cost_known"`
	Source         string          `json:"source"`
	ReviewProgress *ReviewProgress `json:"review_progress,omitempty"`
}
type Session struct {
	ReviewPart *worker.ReviewPart `json:"review_part,omitempty"`

	ID             string  `json:"id"`
	TaskID         string  `json:"task_id"`
	ProjectID      string  `json:"project_id"`
	WorkerID       string  `json:"worker_id"`
	Role           string  `json:"role"`
	Status         string  `json:"status"`
	Model          string  `json:"model"`
	Thinking       string  `json:"thinking"`
	ContextPercent float64 `json:"context_percent"`
	Limit          string  `json:"limit"`
	ResetsAt       int64   `json:"resets_at"`
	Tokens         int64   `json:"tokens"`
	Cost           float64 `json:"cost"`
	CostKnown      bool    `json:"cost_known"`
	UpdatedAt      string  `json:"updated_at"`
}
type Agent struct {
	ID        string `json:"id"`
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id"`
	WorkerID  string `json:"worker_id"`
	routing.Step
	Status    string   `json:"status"`
	Progress  int      `json:"progress"`
	Evidence  []string `json:"evidence"`
	UpdatedAt string   `json:"updated_at"`
}
type Worker struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Host        string   `json:"host"`
	Root        string   `json:"root"`
	Status      string   `json:"status"`
	CPU         float64  `json:"cpu"`
	CPUs        int      `json:"cpus"`
	MemoryMB    int64    `json:"memory_mb"`
	AvailableMB int64    `json:"available_mb"`
	DiskMB      int64    `json:"disk_mb"`
	FreeMB      int64    `json:"free_mb"`
	Slots       int      `json:"slots"`
	Active      int      `json:"active"`
	Weight      int      `json:"weight"`
	OMPVersion  string   `json:"omp_version"`
	Tools       []string `json:"tools"`
	Projects    []string `json:"projects"`
	Error       string   `json:"error"`
	UpdatedAt   string   `json:"updated_at"`
}
type Model struct {
	Default        bool     `json:"default"`
	ThinkingLevels []string `json:"thinking_levels"`
	Roles          []string `json:"roles"`
	ContextWindow  int64    `json:"context_window"`
	InputUSD       float64  `json:"input_usd"`
	OutputUSD      float64  `json:"output_usd"`
	ID             string   `json:"id"`
	Provider       string   `json:"provider"`
	Name           string   `json:"name"`
	Thinking       bool     `json:"thinking"`
	WorkerID       string   `json:"worker_id"`
}
type Workflow struct {
	ID          string   `json:"id"`
	Available   bool     `json:"available"`
	Description string   `json:"description"`
	Tools       []string `json:"tools"`
}
type Approval struct {
	ID        string   `json:"id"`
	TaskID    string   `json:"task_id"`
	SessionID string   `json:"session_id"`
	Kind      string   `json:"kind"`
	Question  string   `json:"question"`
	Options   []string `json:"options"`
	Status    string   `json:"status"`
	Answer    string   `json:"answer"`
	CreatedAt string   `json:"created_at"`
}
type Pull struct {
	ID     string `json:"id"`
	TaskID string `json:"task_id"`
	Repo   string `json:"repo"`
	gitops.Pull
	UpdatedAt string `json:"updated_at"`
}
type Schedule struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ProjectID string `json:"project_id"`
	Prompt    string `json:"prompt"`
	Cron      string `json:"cron"`
	Enabled   bool   `json:"enabled"`
	NextAt    string `json:"next_at"`
	LastAt    string `json:"last_at"`
}
type Log struct {
	ID        string `json:"id"`
	Level     string `json:"level"`
	Event     string `json:"event"`
	Message   string `json:"message"`
	TaskID    string `json:"task_id"`
	CreatedAt string `json:"created_at"`
}
type Message struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}
type Usage struct {
	AttemptNumber int     `json:"attempt_number,omitempty"`
	Total         int64   `json:"total"`
	Reasoning     int64   `json:"reasoning"`
	TokensMissing bool    `json:"tokens_missing"`
	ID            string  `json:"id"`
	TaskID        string  `json:"task_id"`
	SessionID     string  `json:"session_id"`
	ProjectID     string  `json:"project_id"`
	WorkerID      string  `json:"worker_id"`
	AttemptID     string  `json:"attempt_id"`
	Model         string  `json:"model"`
	Provider      string  `json:"provider"`
	Input         int64   `json:"input"`
	Output        int64   `json:"output"`
	CacheRead     int64   `json:"cache_read"`
	CacheWrite    int64   `json:"cache_write"`
	Cost          float64 `json:"cost"`
	CostKnown     bool    `json:"cost_known"`
	CreatedAt     string  `json:"created_at"`
}
type Settings struct {
	DailyBudget   float64                 `json:"daily_budget"`
	MonthlyBudget float64                 `json:"monthly_budget"`
	MaxAgents     int                     `json:"max_agents"`
	Superkit      bool                    `json:"superkit"`
	Roles         map[string]routing.Role `json:"roles"`
	Integrations  []string                `json:"integrations"`
	ApprovalMode  string                  `json:"approval_mode"`
	TimeoutSec    int                     `json:"timeout_sec"`
}
type Snapshot struct {
	ActiveAttempts int                 `json:"active_attempts"`
	Users          []User              `json:"users,omitempty"`
	RestorePending bool                `json:"restore_pending"`
	User           User                `json:"user"`
	Version        string              `json:"version"`
	StartedAt      string              `json:"started_at"`
	Projects       []Project           `json:"projects"`
	Tasks          []Task              `json:"tasks"`
	Sessions       []Session           `json:"sessions"`
	Agents         []Agent             `json:"agents"`
	Workers        []Worker            `json:"workers"`
	Models         []Model             `json:"models"`
	Workflows      []Workflow          `json:"workflows"`
	Approvals      []Approval          `json:"approvals"`
	Pulls          []Pull              `json:"pulls"`
	Schedules      []Schedule          `json:"schedules"`
	Logs           []Log               `json:"logs"`
	Usage          []Usage             `json:"usage"`
	Settings       Settings            `json:"settings"`
	Watches        []githubwatch.Watch `json:"watches"`
	WatchItems     []githubwatch.Item  `json:"watch_items"`
}

// The durable private records below are deliberately separate from the above DTOs.
type node struct {
	SplitReviews bool
	Worker
	Identity     string
	LastAssigned time.Time
	Inspected    time.Time
	Caps         omp.Capabilities
}
type planStep struct {
	ReviewNotes []string `json:",omitempty"`
	Agent
	HasHistory bool
	Attempts   int
	AttemptID  string
	Tries      int
	Next       time.Time
	Mode       string
	Result     string
	Prompt     string
}
type attempt struct {
	ReviewPart     *worker.ReviewPart `json:",omitempty"`
	Finished       time.Time
	Heartbeat      time.Time
	Stage          string
	ObservedModel  string
	SHA            string
	Test           *gitops.TestResult
	NextAck        int64
	Number         int
	Launching      bool
	NextPoll       time.Time
	Misses         int
	ID             string
	AgentID        string
	WorkerID       string
	TaskID         string
	Target         worker.Target
	Job            worker.Job
	Started        time.Time
	State          string
	Cursor         int64
	Error          string
	Sent           bool
	LastProgress   time.Time
	NudgeStage     int
	InferenceReady bool
	Measured       bool
	Metered        omp.Usage
	Fencing        bool
	Budget         float64
}
type evidence struct {
	MergeReceiptSHA string             `json:"merge_receipt_sha,omitempty"`
	NeedsCIRefresh  bool               `json:"needs_ci_refresh,omitempty"`
	BaseSHA         string             `json:"base_sha,omitempty"`
	Publishing      bool               `json:"publishing"`
	Unchanged       bool               `json:"unchanged"`
	Regression      *gitops.TestResult `json:"regression,omitempty"`
	Revert          *gitops.TestResult `json:"revert,omitempty"`
	Merging         bool               `json:"merging"`
	Uncertain       bool               `json:"uncertain"`
	Author          string             `json:"author"`
	Reviewer        string             `json:"reviewer"`
	TestSHA         string             `json:"test_sha"`
	ReviewSHA       string             `json:"review_sha"`
	PushedSHA       string             `json:"pushed_sha"`
	MergedSHA       string             `json:"merged_sha"`
	Test            *gitops.TestResult `json:"test"`
	PullID          string             `json:"pull_id"`
	Next            time.Time          `json:"next_at"`
	Retries         int                `json:"retries"`
}
type dialog struct {
	Approval
	AttemptID, RemoteID string
}
type command struct {
	ID        string
	AttemptID string
	Control   omp.Control
}
