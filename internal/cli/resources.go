package cli

import (
	"errors"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/happyaspic-byte/CatDori/internal/hub"
)

func (c *client) resources(root *cobra.Command) {
	var p hub.Project
	remote := false
	add := cmd("add NAME PATH", "Register a trusted project", cobra.ExactArgs(2), func(cmd *cobra.Command, args []string) error {
		p.Name = args[0]
		p.Path = args[1]
		if remote {
			// The hub treats absolute paths as local. Require a clean SSH
			// path here, before the CLI-only --remote-only flag is lost.
			if !fs.ValidPath(p.Path) || p.Path == "." || !filepath.IsLocal(p.Path) || strings.ContainsAny(p.Path, "\x00\\:") {
				return errors.New("--remote-only requires a relative path below the SSH worker root, such as team/app")
			}
		} else {
			path, err := filepath.Abs(p.Path)
			if err != nil {
				return err
			}
			p.Path = path
		}
		return c.api(cmd, "POST", "projects", p)
	})
	add.Flags().BoolVar(&remote, "remote-only", false, "interpret PATH as relative to SSH worker roots")
	add.Flags().StringToStringVar(&p.Paths, "path-on", nil, "override remote paths by worker id=relative/path")
	add.Flags().StringVar(&p.Repo, "repo", "", "GitHub owner/repository")
	add.Flags().StringVar(&p.Base, "base", "", "base branch for worktrees")
	add.Flags().StringArrayVar(&p.AllowedModels, "allow-model", nil, "limit this project to an exact provider/model ID (repeat for each permitted model)")
	add.Flags().BoolVar(&p.Persistent, "persistent", false, "default to persistent thinking and verification within the task limits")
	add.Flags().BoolVar(&p.AutoApprove, "auto-approve", false, "approve ordinary OMP tool calls including shell commands for writable tasks in this trusted project")
	add.Flags().BoolVar(&p.Worktree, "worktree", false, "edit an isolated Git worktree, commit and independently review")
	add.Flags().StringArrayVar(&p.Test, "test-arg", nil, "trusted verification command, repeat for each argv element")
	add.Flags().BoolVar(&p.AutoPR, "auto-pr", false, "publish independently reviewed and tested changes to a PR")
	add.Flags().BoolVar(&p.AutoMerge, "auto-merge", false, "enable gated automatic merges")
	add.Flags().StringSliceVar(&p.RequiredChecks, "required-check", nil, "required CI check names")
	root.AddCommand(group("project", "Manage trusted workspaces", add, c.get("list", "List projects", "projects"),
		c.get("lessons ID", "Show repeated incidents and their resolutions", "projects/{id}/lessons"),
		cmd("resolve ID LESSON NOTE...", "Record a resolution for a project incident", cobra.MinimumNArgs(3), func(cmd *cobra.Command, args []string) error {
			return c.api(cmd, "POST", "projects/"+args[0]+"/lessons", map[string]string{"id": args[1], "note": strings.Join(args[2:], " ")})
		}),
		c.get("issues ID", "List open GitHub issues", "projects/{id}/issues")))
	var host struct {
		Name     string   `json:"name"`
		Host     string   `json:"host"`
		Root     string   `json:"root"`
		Slots    int      `json:"slots"`
		Weight   int      `json:"weight"`
		Projects []string `json:"projects"`
	}
	addWorker := cmd("add NAME HOST ROOT", "Add an OpenSSH destination with a dedicated root", cobra.ExactArgs(3), func(cmd *cobra.Command, args []string) error {
		host.Name = args[0]
		host.Host = args[1]
		host.Root = args[2]
		return c.api(cmd, "POST", "workers", host)
	})
	addWorker.Flags().IntVar(&host.Slots, "slots", 1, "concurrent job limit")
	addWorker.Flags().IntVar(&host.Weight, "weight", 1, "relative dispatch weight")
	addWorker.Flags().StringSliceVar(&host.Projects, "project", nil, "permitted project IDs (empty permits all)")
	workerGroup := group("worker", "Manage local and SSH workers", c.get("list", "List workers", "workers"), addWorker,
		cmd("status [ID]", "Show worker telemetry", cobra.MaximumNArgs(1), func(cmd *cobra.Command, args []string) error {
			path := "workers"
			if len(args) == 1 {
				path += "/" + args[0]
			}
			return c.api(cmd, "GET", path, nil)
		}), cmd("remove ID", "Unregister an idle remote worker", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error { return c.api(cmd, "DELETE", "workers/"+args[0], nil) }))
	for _, action := range []string{"drain", "resume", "probe"} {
		workerGroup.AddCommand(cmd(action+" ID", action+" worker", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
			path := "workers/" + args[0]
			if action == "probe" {
				return c.api(cmd, "POST", path+"/probe", struct{}{})
			}
			status := "draining"
			if action == "resume" {
				status = "unknown"
			}
			return c.api(cmd, "PATCH", path, map[string]string{"status": status})
		}))
	}
	root.AddCommand(workerGroup)
	var in hub.Input
	create := cmd("create [PROMPT...]", "Submit work to a project", cobra.ArbitraryArgs, func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			if in.Prompt != "" {
				return errors.New("use --prompt or positional text")
			}
			in.Prompt = strings.Join(args, " ")
		}
		if in.ProjectID == "" || in.Prompt == "" {
			return errors.New("provide --project ID and a prompt")
		}
		return c.api(cmd, "POST", "tasks", in)
	})
	create.Flags().StringVarP(&in.ProjectID, "project", "p", "", "project ID")
	create.Flags().StringVar(&in.Title, "title", "", "display title")
	create.Flags().StringVar(&in.Prompt, "prompt", "", "user request (or positional text)")
	create.Flags().StringVar(&in.Kind, "kind", "", "task kind (default inferred)")
	create.Flags().StringVar(&in.Workflow, "workflow", "", "OMP workflow, none, or automatic")
	create.Flags().StringVar(&in.Model, "model", "", "OMP provider/model or role")
	create.Flags().StringVar(&in.Thinking, "thinking", "", "reasoning effort")
	create.Flags().IntVar(&in.Priority, "priority", 50, "priority 0–100")
	create.Flags().IntVar(&in.AgentCount, "agents", 0, "plan size limit before mandatory review")
	create.Flags().IntVar(&in.MaxRetries, "retries", 1, "automatic transient retry limit 0–5")
	create.Flags().StringSliceVar(&in.Dependencies, "depends", nil, "required successful task IDs")
	create.Flags().Float64Var(&in.EstimateUSD, "estimate", 0, "estimated cost per attempt in USD")
	create.Flags().StringVar(&c.requestID, "request-id", "", "stable idempotency key for safe retransmission")
	var archived string
	listTasks := cmd("list", "List tasks; archived tasks are hidden unless selected", cobra.NoArgs, func(cmd *cobra.Command, args []string) error {
		if archived != "" && archived != "all" && archived != "only" {
			return errors.New("use --archived all or --archived only")
		}
		path := "tasks"
		if archived != "" {
			path += "?archived=" + url.QueryEscape(archived)
		}
		return c.api(cmd, "GET", path, nil)
	})
	listTasks.Flags().StringVar(&archived, "archived", "", "show archived tasks: all or only (default hides them)")
	task := group("task", "Submit and control tasks", create, c.inspectCommand(), listTasks, c.get("status ID", "Inspect a task", "tasks/{id}"),
		c.get("attempts ID", "Inspect worker heartbeats, retries and test receipts", "tasks/{id}/attempts"),
		c.get("evidence ID", "Show commit-bound test and review evidence", "tasks/{id}/evidence"))
	for _, action := range []string{"pause", "resume", "cancel", "retry", "rollback"} {
		task.AddCommand(cmd(action+" ID", action+" a task", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
			return c.api(cmd, "POST", "tasks/"+args[0]+"/"+action, struct{}{})
		}))
	}
	root.AddCommand(task)
	session := group("session", "Inspect and steer OMP sessions", c.get("list", "List sessions", "sessions"),
		c.get("inspect ID", "Inspect a session", "sessions/{id}"), c.get("messages ID", "Read conversation history", "sessions/{id}/messages"),
		cmd("send ID TEXT...", "Send a message or steer a running agent", cobra.MinimumNArgs(2), func(cmd *cobra.Command, args []string) error {
			return c.api(cmd, "POST", "sessions/"+args[0]+"/message", map[string]string{"text": strings.Join(args[1:], " ")})
		}))
	for _, action := range []string{"compact", "state"} {
		session.AddCommand(cmd(action+" ID", action+" a running session", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
			return c.api(cmd, "POST", "sessions/"+args[0]+"/"+action, struct{}{})
		}))
	}
	root.AddCommand(session)
	var thinking string
	set := cmd("set SESSION MODEL", "Change the OMP model for one session", cobra.ExactArgs(2), func(cmd *cobra.Command, args []string) error {
		body := map[string]string{"model": args[1]}
		if cmd.Flags().Changed("thinking") {
			body["thinking"] = thinking
		}
		return c.api(cmd, "PATCH", "sessions/"+args[0], body)
	})
	set.Flags().StringVar(&thinking, "thinking", "", "thinking level exposed by OMP")
	root.AddCommand(group("model", "Discover and choose OMP models", c.get("list", "List models exposed by workers", "models"), set))
	root.AddCommand(group("approval", "Review pending OMP dialogs", c.get("list", "List dialog history", "approvals"),
		cmd("approve ID [ANSWER]", "Approve once or answer an agent question", cobra.RangeArgs(1, 2), func(cmd *cobra.Command, args []string) error {
			return c.api(cmd, "POST", "approvals/"+args[0]+"/approve", map[string]string{"answer": strings.Join(args[1:], "")})
		}), cmd("reject ID", "Reject a pending request", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
			return c.api(cmd, "POST", "approvals/"+args[0]+"/reject", struct{}{})
		})))
	root.AddCommand(c.get("usage", "Show per-attempt usage and cost measurements", "usage"), c.get("workflows", "Show available native and Superkit workflows", "workflows"))
}
