package omp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
)

// OMP initializes --max-cost from the root session's entire entry index.
// The active RPC branch can be smaller. The hub's ledger, in turn, may
// include subagent calls that never reached a completed task result.
type costSeed struct {
	path  string
	spent float64
}

// Use the same absolute limit as the child process. On an older read-only
// request without a seed or observer this can only check the new charges.
// OMP still enforces its own historical balance.
func (p *runtime) exhausted(spent float64) bool {
	return p.maxCost > 0 && max(p.seed.spent, value(p.sessionCost))+spent >= p.maxCost
}

// Apply a single temporary OMP overlay, leaving the worker profile untouched.
// Some optional judges in OMP 19.7.0 call the provider outside its cost gate.
// Skip automatic recall itself to avoid injecting unfiltered memories when
// the profile uses the memory relevance judge.
func (r Request) limitSettings() string {
	restricted := len(r.AllowedModels) > 0
	if r.MaxAgents <= 0 && r.MaxCost <= 0 && !restricted {
		return ""
	}
	settings := "task:\n"
	if r.MaxAgents > 0 {
		settings += fmt.Sprintf("  maxConcurrency: %d\n", r.MaxAgents)
	}
	if r.MaxCost > 0 || restricted {
		settings += `  autoParallel: "off"
  workerThreads: 0
prewalk:
  auto: "off"
features:
  unexpectedStopDetection: mechanical
ttsr:
  judge: "off"
mnemopi:
  autoRecall: false
`
	}
	// Leave fallback to the hub. Auxiliary chat roles (including task
	// labels and summaries) can otherwise consult the whole profile.
	if restricted || r.MaxCost > 0 && !r.ReadOnly {
		settings += "retry:\n  modelFallback: false\n"
	}
	if restricted {
		// OMP 19.7 resolves judge, widget and other side requests against
		// the full catalog even with retry.modelFallback off. An explicit
		// empty chain suppresses both configured and built-in alternatives.
		roles := []string{"default", "smol", "slow", "vision", "plan", "commit", "tiny", "memory", "task", "advisor", "widget", "judge"}
		settings += "  fallbackChains:\n"
		for _, role := range roles {
			settings += "    " + role + ": []\n"
		}
		// Promotion and compaction consult models.yml directly. Even
		// without a compactionModel OMP tries an unused large-context
		// model. Disable those paths, including cold and idle maintenance.
		settings += `advisor:
  enabled: false
contextPromotion:
  enabled: false
compaction:
  enabled: false
  experimentalContextManagement: false
  methodOrder: []
  idleEnabled: false
  idleMethodOrder: []
models:
  offline: true
images:
  describeForTextModels: false
  questionRouting: active
`
		scope, _ := json.Marshal(r.AllowedModels)
		selected, _ := json.Marshal(r.Model)
		settings += "enabledModels: " + string(scope) + "\nmodelRoles:\n"
		for _, role := range roles {
			settings += "  " + role + ": " + string(selected) + "\n"
		}
		// These selectors take precedence over their respective roles.
		settings += "find:\n  verifyModel: " + string(selected) + "\n"
		settings += "edit:\n  magic:\n    model: " + string(selected) + "\n"
		settings += "sharpshooter:\n  model: " + string(selected) + "\n"
	}
	return settings
}

// The compact RPC in 19.7.0 can return an untyped CostCapError after
// prompt_result has already succeeded. Match the native diagnostic only
// on compaction failure paths. Never infer a refusal from assistant text.
var compactCostError = regexp.MustCompile(`^Cost cap reached: this session spent \$[0-9]+\.[0-9]{2,4} of its \$[0-9]+\.[0-9]{2,4} cap \(--max-cost / session\.maxCost\), so the next model request was not sent\.$`)

func compactRefused(err error) bool {
	var cmd *rpc.CommandError
	return errors.As(err, &cmd) && cmd.Command == "compact" &&
		(cmd.Code == "cost_cap" || cmd.Code == "" && compactCostError.MatchString(cmd.Message))
}

func autoCompactRefused(e rpc.AutoCompactionEndEvent) bool {
	if e.Aborted || e.Result != nil || value(e.Skipped) {
		return false
	}
	msg := strings.TrimSuffix(value(e.ErrorMessage), "; trying the next preferred compaction method.")
	for _, prefix := range []string{"Auto-compaction failed: ", "Context overflow recovery failed: ", "Incomplete response recovery failed: "} {
		if reason, ok := strings.CutPrefix(msg, prefix); ok {
			return compactCostError.MatchString(reason)
		}
	}
	return false
}

var errCostHistory = errors.New("cannot confirm OMP session history for the cost limit. Check the worker's saved session before retrying")

// OMP compares floating point dollars using a strict '<'. Leave a
// tolerance for pricing and subtraction noise at the scale of hub
// admission, including when receiving an older absolute limit.
func costAllowance(amount float64) float64 {
	return amount - min(1e-12, amount*1e-6)
}

func prepareCostLimit(ctx context.Context, r *Request) (costSeed, error) {
	seed, err := readCostSeed(ctx, *r)
	if err != nil {
		return costSeed{}, err
	}
	limit := seed.spent + costAllowance(r.TurnBudget)
	if math.IsInf(limit, 0) || limit <= seed.spent {
		return costSeed{}, errors.New("turn budget is outside the representable OMP cost range")
	}
	if r.MaxCost == 0 || limit < r.MaxCost {
		r.MaxCost = limit
	}
	return seed, nil
}

func readCostSeed(ctx context.Context, r Request) (costSeed, error) {
	var seed costSeed
	root, err := os.OpenRoot(r.SessionDir)
	if errors.Is(err, os.ErrNotExist) && !r.RequireHistory {
		return seed, nil
	}
	if err != nil {
		return seed, errCostHistory
	}
	defer root.Close()
	entries, ok := boundedDirectory(root, ".", 4096)
	if !ok {
		return seed, errCostHistory
	}
	sid := sessionID(r.SessionID)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), "_"+sid+".jsonl") {
			continue
		}
		if seed.path != "" {
			return costSeed{}, errCostHistory
		}
		seed.path = filepath.Join(r.SessionDir, entry.Name())
	}
	if seed.path == "" {
		if r.RequireHistory {
			return seed, errCostHistory
		}
		return seed, nil
	}
	file, info := openRegular(root, filepath.Base(seed.path))
	if file == nil {
		return costSeed{}, errCostHistory
	}
	defer file.Close()
	if sessionHeader(file).ID != sid {
		return costSeed{}, errCostHistory
	}
	// Only retain the running sum. Prior messages must not become new
	// usage or cross the worker boundary. Bound individual record size.
	ok = scanEntries(io.NewSectionReader(file, 0, info.Size()), 64<<20, false, func(_ string, kind string, line []byte) bool {
		if ctx.Err() != nil {
			return false
		}
		amount, valid := rootEntryCost(kind, line)
		seed.spent += amount
		return valid && !math.IsInf(seed.spent, 0)
	})
	if err := ctx.Err(); err != nil {
		return costSeed{}, err
	}
	if !ok {
		return costSeed{}, errCostHistory
	}
	return seed, nil
}

// Verify a positive offset against the file OMP opened before submitting
// any prompt. A reset or a changed selection must not grant extra credit.
func (s costSeed) confirm(ctx context.Context, r Request, state State, reported *float64) error {
	if s.spent == 0 {
		return nil
	}
	if !ownSession(r, state) || state.SessionFile != s.path {
		return errCostHistory
	}
	if !r.ReadOnly {
		// The observer can verify the native index directly on session_start.
		if reported == nil || *reported != s.spent {
			return errCostHistory
		}
		return nil
	}
	// --no-tools disables extensions. Recheck the selected file without
	// asking OMP to send the entire conversation over RPC.
	current, err := readCostSeed(ctx, r)
	if err != nil {
		return err
	}
	if current != s {
		return errCostHistory
	}
	return nil
}

// Match OMP 19.7.0 SessionManager.getUsageStatistics(). Its startup
// index includes each model_usage row, including discarded-turn, even
// though a live message event can already cover it in the hub ledger.
func rootEntryCost(kind string, line []byte) (float64, bool) {
	if kind != "model_usage" && kind != "message" {
		return 0, true
	}
	type usage struct {
		Cost struct{ Total float64 }
	}
	var record struct {
		Usage   usage
		Message struct {
			Role, ToolName string
			Usage          usage
			Details        json.RawMessage
		}
	}
	if json.Unmarshal(line, &record) != nil {
		return 0, false
	}
	var amount float64
	switch {
	case kind == "model_usage":
		amount = record.Usage.Cost.Total
	case record.Message.Role == "assistant":
		amount = record.Message.Usage.Cost.Total
	case record.Message.Role == "toolResult" && record.Message.ToolName == "task" && len(record.Message.Details) > 0:
		var details struct{ Usage usage }
		if json.Unmarshal(record.Message.Details, &details) != nil {
			return 0, false
		}
		amount = details.Usage.Cost.Total
	}
	return amount, amount >= 0
}
