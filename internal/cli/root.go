// Package cli provides the local admin tools and typed REST client used by
// the catdori command. Secrets are read from private files, never argv flags.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/happyaspic-byte/CatDori/internal/instance"
)

type client struct {
	home      string
	json      bool
	tokenPath string
	timeout   time.Duration
	ui        http.Handler
	requestID string
}

func (c *client) emit(v any) error {
	if !c.json {
		if s, ok := v.(string); ok {
			_, err := fmt.Println(s)
			return err
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	if !c.json {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
func (c *client) request(ctx context.Context, method, route string, body any) (json.RawMessage, error) {
	cfg, e := instance.Load(c.home)
	if e != nil {
		return nil, e
	}
	path := c.tokenPath
	if path == "" {
		path = filepath.Join(c.home, "admin.token")
	}
	b, e := instance.ReadPrivate(path)
	if e != nil {
		return nil, e
	}
	var input io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		input = bytes.NewReader(data)
	}
	req, e := http.NewRequestWithContext(ctx, method, "http://"+cfg.Listen+"/api/v1/"+route, input)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(b)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CatDori", "1")
	if c.requestID != "" {
		req.Header.Set("Idempotency-Key", c.requestID)
	}
	api := &http.Client{Timeout: c.timeout, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := api.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	data, e := io.ReadAll(io.LimitReader(res.Body, 128<<20))
	if e != nil {
		return nil, e
	}
	if res.StatusCode != 200 {
		var problem struct{ Error string }
		if json.Unmarshal(data, &problem) == nil && problem.Error != "" {
			return nil, errors.New(problem.Error)
		}
		return nil, fmt.Errorf("hub: %s", res.Status)
	}
	if !json.Valid(data) {
		return nil, errors.New("invalid response from hub")
	}
	return data, nil
}
func (c *client) api(cmd *cobra.Command, method, path string, body any) error {
	v, err := c.request(cmd.Context(), method, path, body)
	if err != nil {
		return err
	}
	return c.emit(v)
}
func cmd(use, short string, args cobra.PositionalArgs, run func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: args, RunE: run}
}
func group(use, short string, commands ...*cobra.Command) *cobra.Command {
	g := &cobra.Command{Use: use, Short: short}
	g.AddCommand(commands...)
	return g
}
func (c *client) get(use, short, route string) *cobra.Command {
	n := strings.Count(route, "{id}")
	return cmd(use, short, cobra.ExactArgs(n), func(cmd *cobra.Command, args []string) error {
		p := route
		for _, a := range args {
			p = strings.Replace(p, "{id}", a, 1)
		}
		return c.api(cmd, "GET", p, nil)
	})
}

func Execute(ctx context.Context, ui http.Handler) int {
	c := &client{ui: ui}
	root := &cobra.Command{Use: "catdori", Short: "CatDori · OMP orchestration hub", SilenceErrors: true, SilenceUsage: true, Version: instance.Version,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			abs, e := filepath.Abs(c.home)
			if e != nil {
				return e
			}
			c.home = abs
			if c.timeout <= 0 {
				return errors.New("timeout must be positive")
			}
			return nil
		}}
	root.SetVersionTemplate("{{.Version}}\n")
	root.PersistentFlags().StringVar(&c.home, "home", instance.DefaultHome(), "private data directory (CATDORI_HOME)")
	root.PersistentFlags().StringVar(&c.tokenPath, "token-file", "", "private API token file (defaults to admin.token)")
	root.PersistentFlags().BoolVar(&c.json, "json", false, "write machine-readable JSON")
	root.PersistentFlags().DurationVar(&c.timeout, "timeout", 30*time.Second, "HTTP request timeout")
	root.AddCommand(cmd("version", "Print the installed version", cobra.NoArgs, func(*cobra.Command, []string) error {
		if c.json {
			return c.emit(map[string]string{"version": instance.Version})
		}
		return c.emit(instance.Version)
	}))
	c.runtime(root)
	c.resources(root)
	c.settings(root)
	c.maintenance(root)
	if err := root.ExecuteContext(ctx); err != nil {
		if c.json {
			_ = json.NewEncoder(os.Stderr).Encode(map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, "catdori:", err)
		}
		return 1
	}
	return 0
}
