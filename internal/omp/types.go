// Package omp adapts the official OMP RPC client. Wire types, raw provider
// payloads, tool arguments and hidden model reasoning never leave this boundary.
package omp

// TestedVersion is the npm @oh-my-pi/pi-coding-agent version used for compatibility tests.
const TestedVersion = "19.7.0"

// SessionPersistenceCode marks a failed native history write. A provider
// request or tool action may already have taken effect.
const SessionPersistenceCode = "session_persistence"

// SessionShutdownCode means the runtime did not close cleanly. The absence
// of a final storage error cannot confirm that OMP saved the last turn.
const SessionShutdownCode = "session_shutdown"

// RetryExhaustedCode means OMP reported a failed recovery despite a
// completed prompt. Earlier tool changes may already be on disk.
const RetryExhaustedCode = "retry_exhausted"

// CostUnconfirmedCode means a delegated title was still outstanding at
// settlement. A provider error alone cannot authorize automatic replay.
const CostUnconfirmedCode = "cost_unconfirmed"

// Request starts one turn. Dir, SessionDir, Executable and SuperkitPath are
// worker-controlled paths, never taken verbatim from a messenger prompt.
// Reuse SessionDir and SessionID for each turn to resume the same transcript.
type Request struct {
	Executable   string  `json:"executable,omitempty"`
	Dir          string  `json:"dir"`
	SessionDir   string  `json:"session_dir"`
	SessionID    string  `json:"session_id"` // UUID, or stable application ID mapped to a UUID
	Prompt       string  `json:"prompt"`
	Model        string  `json:"model,omitempty"` // exact provider/id, OMP role, or empty for OMP's selection
	Thinking     string  `json:"thinking,omitempty"`
	Workflow     string  `json:"workflow,omitempty"` // requested proof, not a claim of activation
	SuperkitPath string  `json:"superkit_path,omitempty"`
	ReadOnly     bool    `json:"read_only,omitempty"`     // suppress extension/MCP discovery and allow only read tools
	ApprovalMode string  `json:"approval_mode,omitempty"` // default write
	AutoApprove  bool    `json:"auto_approve,omitempty"`  // explicit project grant for writable turns
	MaxCost      float64 `json:"max_cost,omitempty"`      // USD, across the OMP session including prior turns
	TurnBudget   float64 `json:"turn_budget,omitempty"`   // USD available for this turn alone
	MaxAgents    int     `json:"max_agents,omitempty"`    // upper bound on OMP task concurrency
	Images       []Image `json:"images,omitempty"`

	// RequireHistory asks OMP to reopen the saved conversation and fail if it is empty.
	RequireHistory bool     `json:"require_history,omitempty"`
	AllowedModels  []string `json:"allowed_models,omitempty"` // exact models offered by this worker within the project policy
}

type Image struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"` // base64
}

type Model struct {
	ID            string   `json:"id"` // model ID without provider
	Provider      string   `json:"provider"`
	Name          string   `json:"name"`
	Reasoning     bool     `json:"reasoning"`
	Roles         []string `json:"roles,omitempty"`
	Thinking      []string `json:"thinking"`
	ContextWindow int64    `json:"context_window,omitempty"`
	InputUSD      float64  `json:"input_usd,omitempty"` // per million tokens
	OutputUSD     float64  `json:"output_usd,omitempty"`
}

type Capabilities struct {
	Version      string   `json:"version"`
	Protocol     int      `json:"protocol"`
	Models       []Model  `json:"models"`
	Tools        []string `json:"tools"`
	Commands     []string `json:"commands"`
	DefaultModel string   `json:"default_model,omitempty"`
	Thinking     []string `json:"thinking,omitempty"`
	Extension    bool     `json:"extension"`
	Superkit     bool     `json:"superkit"`
}

// Usage refers to this turn only. CostUSD is OMP's reported USD estimate.
// Zero rates do not establish that a provider is free.
type Usage struct {
	Input         int64   `json:"input"`
	Output        int64   `json:"output"`
	CacheRead     int64   `json:"cache_read"`
	CacheWrite    int64   `json:"cache_write"`
	Total         int64   `json:"total"`
	Reasoning     int64   `json:"reasoning"`
	TokensMissing bool    `json:"tokens_missing,omitempty"`
	CostUSD       float64 `json:"cost_usd"`
	CostKnown     bool    `json:"cost_known"`
}

// State is a narrow projection of get_state. Full replies can contain secrets.
type State struct {
	SessionID          string  `json:"session_id"`
	SessionFile        string  `json:"session_file,omitempty"`
	Model              string  `json:"model,omitempty"` // provider/id
	Thinking           string  `json:"thinking,omitempty"`
	ConfiguredThinking string  `json:"configured_thinking,omitempty"`
	Streaming          bool    `json:"streaming"`
	Compacting         bool    `json:"compacting"`
	Settled            bool    `json:"settled"`
	ContextTokens      int64   `json:"context_tokens,omitempty"`
	ContextWindow      int64   `json:"context_window,omitempty"`
	ContextPercent     float64 `json:"context_percent,omitempty"`
	UsageLimit         string  `json:"usage_limit,omitempty"`
	ResetsAt           int64   `json:"resets_at,omitempty"` // epoch seconds
}

// Event is emitted synchronously, in order. A callback error aborts execution.
// Kinds: ready, state, assistant, usage (delta), workflow (observed proof),
// tool_start, tool_update, tool_end, agent, approval, question, dialog_closed, notice, error.
type Event struct {
	Kind     string   `json:"kind"`
	Text     string   `json:"text,omitempty"`
	ID       string   `json:"id,omitempty"` // tool, agent or dialog identity
	Options  []string `json:"options,omitempty"`
	Model    string   `json:"model,omitempty"`
	Workflow string   `json:"workflow,omitempty"`
	Tool     string   `json:"tool,omitempty"`
	Agent    string   `json:"agent,omitempty"`
	PID      int      `json:"pid,omitempty"`
	State    *State   `json:"state,omitempty"`
	Usage    *Usage   `json:"usage,omitempty"`
}

// Control is submitted on the running process's inbox. For dialogs, use
// kind=answer with Event.ID, Approved and optionally Text (exact select value
// or free-form answer). A missing answer never consents. Other kinds are
// steer (Text), model (provider/id and/or Thinking), state, compact, cancel.
type Control struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	Approved bool   `json:"approved,omitempty"`
	Text     string `json:"text,omitempty"`
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
}

// ModelUsage attributes a charge that could not reach the live event log.
// It is part of the final total, never an additional bill.
type ModelUsage struct {
	Model string `json:"model"`
	Usage Usage  `json:"usage"`
}

type Result struct {
	State      State        `json:"state"`
	Text       string       `json:"text,omitempty"`
	Usage      Usage        `json:"usage"`
	Unstreamed []ModelUsage `json:"unstreamed_usage,omitempty"`
	Workflows  []string     `json:"workflows,omitempty"` // observed in this turn
	Retryable  bool         `json:"retryable,omitempty"`
	Code       string       `json:"code,omitempty"`
}

// HistoryUncertain reports whether the last turn may be missing from a
// native session, even when an earlier transcript still exists.
func (r Result) HistoryUncertain() bool {
	return r.Code == SessionPersistenceCode || r.Code == SessionShutdownCode
}
