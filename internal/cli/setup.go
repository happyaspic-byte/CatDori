package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/messaging"
	"github.com/happyaspic-byte/CatDori/internal/omp"
)

func (c *client) settings(root *cobra.Command) {
	for _, mode := range []string{"init", "setup"} {
		var addr, path, kit string
		var yes, systemd, updates bool
		command := cmd(mode, "Initialize private data and local operator credentials", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
			if err := instance.Init(c.home, addr); err != nil {
				return err
			}
			if mode == "setup" {
				lock, err := instance.Lock(c.home)
				if err != nil {
					return err
				}
				defer lock.Unlock()
			}
			cfg, err := instance.Load(c.home)
			if err != nil {
				return err
			}
			if mode == "setup" {
				if cmd.Flags().Changed("listen") {
					cfg.Listen = addr
				}
				if path != "" {
					cfg.OMP = path
				}
				if kit != "" {
					cfg.SuperkitPath = kit
				}
				if !yes && !c.json && term.IsTerminal(int(os.Stdin.Fd())) {
					if err := wizard(&cfg); err != nil {
						return err
					}
				}
				// Resolve filesystem overrides before changing to the user
				// manager's working directory. Bare command names use PATH.
				if cfg.OMP != "" && !filepath.IsAbs(cfg.OMP) && filepath.Base(cfg.OMP) != cfg.OMP {
					cfg.OMP, err = filepath.Abs(cfg.OMP)
					if err != nil {
						return err
					}
				}
				if cfg.SuperkitPath != "" && !filepath.IsAbs(cfg.SuperkitPath) {
					cfg.SuperkitPath, err = filepath.Abs(cfg.SuperkitPath)
					if err != nil {
						return err
					}
				}
				configPath := filepath.Join(c.home, "config.json")
				original, err := instance.ReadPrivate(configPath)
				if err != nil {
					return err
				}
				if err := instance.Save(c.home, cfg); err != nil {
					return err
				}
				if systemd || updates {
					if err := c.register(cmd.Context(), updates); err != nil {
						return errors.Join(err, instance.WriteFile(configPath, original))
					}
				}
			}
			executable := cfg.OMP
			if executable == "" {
				executable = "omp"
			}
			result := map[string]any{"home": c.home, "listen": cfg.Listen, "token_file": filepath.Join(c.home, "admin.token")}
			if mode == "setup" {
				if systemd || updates {
					result["systemd"] = hubUnit
				}
				if updates {
					result["update_timer"] = timerUnit
				}
				found, err := exec.LookPath(executable)
				if err == nil {
					var version string
					version, err = omp.Version(cmd.Context(), found)
					if err == nil {
						result["omp"] = found
						result["omp_version"] = version
					}
				}
				if err != nil {
					result["warning"] = "Local OMP unavailable or incompatible; install the tested version and run catdori doctor, or use a remote worker."
				}
				result["next"] = "catdori start"
			}
			return c.emit(result)
		})
		command.Flags().StringVar(&addr, "listen", "127.0.0.1:7737", "loopback IP and port")
		if mode == "setup" {
			command.Flags().BoolVar(&systemd, "systemd", false, "register and enable systemd user service")
			command.Flags().BoolVar(&updates, "auto-update", false, "also register a weekly update timer (implies --systemd)")
			command.Short = "Configure OMP and optional chat integrations"
			command.Flags().StringVar(&path, "omp", "", "OMP executable")
			command.Flags().StringVar(&kit, "superkit", "", "absolute installed Superkit path")
			command.Flags().BoolVarP(&yes, "yes", "y", false, "non-interactive setup (keeps existing settings)")
		}
		root.AddCommand(command)
	}
	var role string
	add := cmd("add NAME", "Issue an API token in a new private file", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
		l, e := instance.Lock(c.home)
		if e != nil {
			return e
		}
		defer l.Unlock()
		cfg, e := instance.Load(c.home)
		if e != nil {
			return e
		}
		name := args[0]
		token := instance.Token()
		if len(name) < 1 || len(name) > 64 || strings.ContainsAny(name, "\t\n\r/\\") {
			return errors.New("invalid account name")
		}
		cfg.Users = append(cfg.Users, instance.Account{Name: name, Role: role, Digest: instance.Digest(token)})
		if e := cfg.Validate(); e != nil {
			return e
		}
		file := filepath.Join(c.home, "user-"+instance.Token()+".token")
		if e := instance.WriteFile(file, []byte(token+"\n")); e != nil {
			return e
		}
		if e := instance.Save(c.home, cfg); e != nil {
			os.Remove(file)
			return e
		}
		return c.emit(map[string]string{"name": name, "role": role, "token_file": file})
	})
	add.Flags().StringVar(&role, "role", "viewer", "viewer, operator or admin")
	revoke := cmd("revoke NAME", "Revoke a user's API access while the hub is stopped", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
		if args[0] == "admin" {
			return errors.New("the bootstrap admin cannot be removed")
		}
		l, e := instance.Lock(c.home)
		if e != nil {
			return e
		}
		defer l.Unlock()
		cfg, e := instance.Load(c.home)
		if e != nil {
			return e
		}
		for i, u := range cfg.Users {
			if u.Name != args[0] {
				continue
			}
			cfg.Users = append(cfg.Users[:i], cfg.Users[i+1:]...)
			if e := instance.Save(c.home, cfg); e != nil {
				return e
			}
			return c.emit(map[string]string{"revoked": u.Name})
		}
		return errors.New("unknown user")
	})
	root.AddCommand(group("user", "Manage hub accounts offline", add, revoke))
}

func wizard(cfg *instance.Config) error {
	reader := bufio.NewReader(os.Stdin)
	var failed error
	ask := func(prompt string) string {
		if failed != nil {
			return ""
		}
		fmt.Fprint(os.Stderr, prompt+" ")
		var line string
		line, failed = reader.ReadString('\n')
		return strings.TrimSpace(line)
	}
	confirm := func(prompt string) bool { return strings.EqualFold(ask(prompt+" [y/N]"), "y") }
	secret := func(prompt string) string {
		if failed != nil {
			return ""
		}
		fmt.Fprint(os.Stderr, prompt+" ")
		var b []byte
		b, failed = term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(string(b))
	}
	fmt.Fprintln(os.Stderr, "CatDori · Enter keeps existing settings / Enter로 기존 설정 유지")
	if p := ask("OMP executable [omp]"); p != "" {
		cfg.OMP = p
	}
	if p := ask("Superkit path [optional]"); p != "" {
		cfg.SuperkitPath = p
	}
	fmt.Fprintln(os.Stderr, "Create a project first to enable chat. You can rerun setup while stopped.\n메신저 연결에는 프로젝트 ID가 필요합니다. 먼저 프로젝트를 추가하고 허브를 중지한 후 설정을 다시 실행할 수 있습니다.")
	for _, item := range []struct {
		name string
		ptr  **messaging.Bot
	}{{"Discord", &cfg.Messaging.Discord}, {"Telegram", &cfg.Messaging.Telegram}, {"Slack", &cfg.Messaging.Slack}} {
		if !confirm("Configure " + item.name + "?") {
			continue
		}
		bot := *item.ptr
		if bot == nil {
			bot = &messaging.Bot{}
		}
		if token := secret("Bot token"); token != "" {
			bot.Token = token
		}
		if item.name == "Slack" {
			if token := secret("Slack app token"); token != "" {
				bot.AppToken = token
			}
		}
		route := messaging.Route{ProjectID: ask("Project ID"), Main: ask("Main channel/chat ID (#catdori)"), Work: ask("Work channel ID (#catdori-work, optional)"), Ops: ask("Ops channel ID (#catdori-ops, optional)"), Alerts: ask("Alerts channel ID (#catdori-alerts, optional)")}
		if item.name == "Telegram" {
			route.Topics = confirm("Enable forum topics?")
		}
		route.Users = map[string]string{ask("Administrator's provider user ID"): "admin"}
		replaced := false
		for i, old := range bot.Routes {
			if old.ProjectID == route.ProjectID {
				if !confirm("Replace this project's route and member list?") {
					return errors.New("setup canceled")
				}
				bot.Routes[i] = route
				replaced = true
			}
		}
		if !replaced {
			bot.Routes = append(bot.Routes, route)
		}
		*item.ptr = bot
	}
	if confirm("Configure GitHub API?") {
		if v := secret("GitHub token"); v != "" {
			cfg.GitHubToken = v
		}
	}
	if failed != nil {
		return failed
	}
	return cfg.Validate()
}
