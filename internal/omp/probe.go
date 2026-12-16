package omp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
	"github.com/happyaspic-byte/CatDori/internal/routing"
)

// Probe discovers models and active tools without starting an agent turn.
func Probe(ctx context.Context, executable, dir string) (Capabilities, error) {
	return ProbeWithSuperkit(ctx, executable, dir, "")
}

// ProbeWithSuperkit also loads an explicitly configured Superkit release.
func ProbeWithSuperkit(ctx context.Context, executable, dir, path string) (caps Capabilities, err error) {
	if path != "" && !filepath.IsAbs(path) {
		return caps, errors.New("expected an absolute Superkit path")
	}
	caps.Version, err = Version(ctx, executable)
	if err != nil {
		return caps, err
	}
	p, err := launch(ctx, Request{Executable: executable, Dir: dir, SuperkitPath: path}, true)
	if err != nil {
		return caps, err
	}
	stop := context.AfterFunc(ctx, p.kill)
	defer func() {
		stop()
		err = errors.Join(err, p.close(false))
	}()
	caps.Protocol = p.ProtocolVersion()
	state, tools, err := p.startup(ctx)
	if err != nil {
		return caps, err
	}
	caps.Extension = true
	caps.Tools = tools
	caps.DefaultModel = projectState(state).Model
	caps.Thinking = selectors(state.ThinkingLevels)
	commands, err := p.GetAvailableCommands(ctx)
	if err != nil {
		return caps, err
	}
	caps.Commands = make([]string, 0, len(commands))
	for _, c := range commands {
		caps.Commands = append(caps.Commands, c.Name)
	}
	caps.Superkit = supportsSuperkit(commands) && p.superstack
	if path != "" && !caps.Superkit {
		return caps, errors.New("Superkit commands or packaged Superstack skill missing, configure the release directory")
	}
	items, err := p.GetAvailableModels(ctx)
	if err != nil {
		return caps, err
	}
	picker, err := p.GetModelPicker(ctx, rpc.GetModelPickerCommand{Limit: rpc.Ptr(int64(max(1, len(items))))})
	if err != nil {
		return caps, err
	}
	caps.Models = projectModels(items, picker.Rows)
	return caps, nil
}

func supportsSuperkit(commands []rpc.AvailableSlashCommand) bool {
	for _, w := range routing.Workflows() {
		if routing.NeedsSuperkit(w) && !slices.ContainsFunc(commands, func(c rpc.AvailableSlashCommand) bool {
			return c.Name == w && c.Source == "extension"
		}) {
			return false
		}
	}
	return true
}

func projectModels(models []rpc.ModelInfo, rows []rpc.ModelPickerRow) []Model {
	lookup := map[string]rpc.ModelPickerRow{}
	for _, r := range rows {
		lookup[r.Provider+"/"+r.ID] = r
	}
	out := make([]Model, 0, len(models))
	for _, m := range models {
		row := lookup[m.Provider+"/"+m.ID]
		item := Model{ID: m.ID, Provider: m.Provider, Name: m.Name, Reasoning: m.Reasoning,
			ContextWindow: value(m.ContextWindow), InputUSD: m.Cost.Input, OutputUSD: m.Cost.Output,
			Thinking: selectors(row.Thinking)}
		for _, r := range row.Roles {
			item.Roles = append(item.Roles, r.Role)
		}
		if len(item.Thinking) == 0 && m.Thinking != nil {
			for _, effort := range m.Thinking.Efforts {
				item.Thinking = append(item.Thinking, string(effort))
			}
		}
		out = append(out, item)
	}
	return out
}

func selectors(levels []rpc.ConfiguredThinkingLevel) []string {
	out := make([]string, len(levels))
	for i, v := range levels {
		out[i] = string(v)
	}
	return out
}

func value[T any](ptr *T) T {
	var zero T
	if ptr == nil {
		return zero
	}
	return *ptr
}

func projectState(s rpc.SessionState) State {
	out := State{SessionID: s.SessionID, SessionFile: value(s.SessionFile),
		Streaming: s.IsStreaming, Compacting: s.IsCompacting, Settled: s.IsSettled,
		Thinking: string(value(s.ThinkingLevel)), ConfiguredThinking: string(value(s.ConfiguredThinkingLevel))}
	if s.Model != nil {
		out.Model = s.Model.Provider + "/" + s.Model.ID
		out.ContextWindow = value(s.Model.ContextWindow)
	}
	if s.ContextUsage != nil {
		out.ContextPercent = s.ContextUsage.Percent
		out.ContextTokens = s.ContextUsage.Tokens
		out.ContextWindow = s.ContextUsage.ContextWindow
	}
	if s.UsageLimit != nil {
		switch limit := s.UsageLimit.Value.(type) {
		case rpc.UsageLimitWrapUp:
			out.UsageLimit = "wrap_up"
			out.ResetsAt = int64(value(limit.ResetsAtSec))
		case rpc.UsageLimitLowPriority:
			out.UsageLimit = "low_priority"
			out.ResetsAt = int64(limit.ResetsAtSec)
		}
	}
	return out
}

// startup verifies the actual RPC version and tool surface. In standard
// sessions pi.getActiveTools includes tools exposed via OMP tool commands,
// which can be absent from get_state.dumpTools.
func (p *runtime) startup(ctx context.Context) (rpc.SessionState, []string, error) {
	if p.ProtocolVersion() != 2 {
		return rpc.SessionState{}, nil, errors.New("OMP RPC v2 negotiation failed")
	}
	if _, err := p.SetCacheWarming(ctx, rpc.SetCacheWarmingCommand{Mode: rpc.CacheWarmingModeOff}); err != nil {
		return rpc.SessionState{}, nil, err
	}
	s, err := p.GetState(ctx)
	if err != nil {
		return s, nil, err
	}
	if p.prefix == "" {
		var tools []string
		for _, d := range s.DumpTools {
			switch d.Name {
			case "read", "grep", "glob":
				tools = append(tools, d.Name)
			default:
				return s, nil, fmt.Errorf("unexpected tool %q in read-only session", d.Name)
			}
		}
		if !slices.Contains(tools, "read") {
			return s, nil, errors.New("read-only tool set unavailable")
		}
		return s, tools, nil
	}
	// OMP queues session_start notifications before acknowledging get_state.
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return s, nil, ctx.Err()
		case <-timeout.C:
			return s, nil, errors.New("OMP observer extension failed to start")
		case f, ok := <-p.Frames():
			if !ok {
				return s, nil, p.Err()
			}
			switch e := f.Value.(type) {
			case rpc.ExtensionUiRequest:
				v, ok := e.Value.(rpc.NotifyUiRequest)
				if !ok {
					continue
				}
				observation := p.observe(v.Message)
				if observation.Key == "tools" {
					var active struct {
						Names        []string
						Superstack   bool
						JournalStart string
						SessionCost  *float64
					}
					if err := json.Unmarshal(observation.Value, &active); err != nil {
						return s, nil, err
					}
					p.superstack = active.Superstack
					p.journalStart = active.JournalStart
					p.sessionCost = active.SessionCost
					return s, active.Names, nil
				}
			case rpc.ExtensionError:
				return s, nil, errors.New("OMP extension startup failed")
			case rpc.NoticeEvent:
				if e.Level == "error" {
					return s, nil, errors.New("OMP reported a startup error")
				}
			}
		}
	}
}

type observation struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

func (p *runtime) observe(message string) observation {
	var out observation
	if p.prefix != "" && strings.HasPrefix(message, p.prefix) {
		if json.Unmarshal([]byte(message[len(p.prefix):]), &out) != nil {
			return observation{}
		}
	}
	return out
}
