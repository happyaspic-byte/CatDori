package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/maintenance"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func (c *client) runtime(root *cobra.Command) {
	root.AddCommand(cmd("serve", "Run the hub in the foreground", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error { return c.serve(cmd.Context()) }))
	for _, action := range []string{"start", "stop", "restart"} {
		root.AddCommand(cmd(action, strings.ToUpper(action[:1])+action[1:]+" the hub", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
			if action != "start" {
				if err := c.stop(cmd.Context()); err != nil {
					return err
				}
			}
			if action != "stop" {
				return c.start(cmd.Context())
			}
			return c.emit(map[string]bool{"stopped": true})
		}))
	}
	root.AddCommand(c.get("health", "Check the authenticated API and service state", "health"))
	root.AddCommand(c.get("status", "Show hub, worker and queue status", "status"))
	root.AddCommand(c.get("logs", "Print recent audit and service events", "logs"))
	root.AddCommand(cmd("dashboard", "Show the private dashboard address and token file", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
		cfg, e := instance.Load(c.home)
		if e != nil {
			return e
		}
		u := "http://" + cfg.Listen + "/"
		path := c.tokenPath
		if path == "" {
			path = filepath.Join(c.home, "admin.token")
		}
		if c.json {
			return c.emit(map[string]string{"url": u, "token_file": path})
		}
		return c.emit(u + "\nSign in with the contents of " + path)
	}))
	root.AddCommand(cmd("doctor", "Inspect the local worker, RPC compatibility and service health", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
		cfg, e := instance.Load(c.home)
		if e != nil {
			return e
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
		defer cancel()
		target := worker.Target{StateDir: filepath.Join(c.home, "worker"), OMP: cfg.OMP, SuperkitPath: cfg.SuperkitPath}
		info, probeErr := worker.Probe(ctx, target)
		caps, rpcErr := worker.Inspect(ctx, target, ".")
		data, healthErr := c.request(ctx, "GET", "health", nil)
		out := map[string]any{"version": instance.Version, "home": c.home, "local": info, "omp_version": caps.Version, "protocol": caps.Protocol, "models": len(caps.Models), "tools": caps.Tools, "superkit": caps.Superkit, "health": data}
		if probeErr != nil {
			out["worker_error"] = probeErr.Error()
		}
		if rpcErr != nil {
			out["omp_error"] = rpcErr.Error()
		}
		if healthErr != nil {
			out["health_error"] = healthErr.Error()
		}
		if e := c.emit(out); e != nil {
			return e
		}
		if probeErr != nil || rpcErr != nil {
			return errors.New("local worker diagnostics failed; see reported errors")
		}
		return nil
	}))
}
func (c *client) serve(ctx context.Context) error {
	lock, err := instance.Lock(c.home)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	// Release installation use before the instance lock. A completed stop
	// can then immediately proceed to an update or uninstall.
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	use, err := maintenance.LockHub(exe)
	if err != nil {
		return err
	}
	if use != nil {
		defer use.Unlock()
	}
	cfg, err := instance.Load(c.home)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	defer ln.Close()
	h, err := hub.New(ctx, c.home, cfg)
	if err != nil {
		return err
	}
	defer h.Close()
	control, err := listenControl(c.home)
	if err != nil {
		return err
	}
	defer os.Remove(filepath.Join(c.home, controlFile))
	defer control.Close()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	srv := http.Server{Handler: h.Handler(ctx, c.ui, stop), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10}
	var wg sync.WaitGroup
	wg.Go(func() { h.Run(ctx) })
	served := make(chan error, 2)
	for _, listener := range []net.Listener{ln, control} {
		wg.Go(func() { served <- srv.Serve(listener) })
	}
	select {
	case <-ctx.Done():
	case err = <-served:
		stop()
	}
	timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if shutdownErr := srv.Shutdown(timeout); shutdownErr != nil {
		_ = srv.Close()
		err = errors.Join(err, shutdownErr)
	}
	wg.Wait()
	return err
}
func (c *client) start(ctx context.Context) error {
	health, err := c.startHealth(ctx)
	if err != nil {
		return err
	}
	return c.emit(health)
}

// Maintenance may need to restart the old binary after a failed update.
// Let the outer command report the overall outcome exactly once.
func (c *client) startHealth(ctx context.Context) (json.RawMessage, error) {
	if _, err := instance.Load(c.home); err != nil {
		return nil, fmt.Errorf("run catdori setup first: %w", err)
	}
	if res, e := c.request(ctx, "GET", "health", nil); e == nil {
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var exited chan error
	if c.managed() {
		if err := c.system(ctx, "start"); err != nil {
			return nil, err
		}
	} else {
		exe, e := os.Executable()
		if e != nil {
			return nil, e
		}
		f, e := os.OpenFile(filepath.Join(c.home, "service.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		child := exec.Command(exe, "--home", c.home, "serve")
		child.Stdout = f
		child.Stderr = f
		detach(child)
		if err := child.Start(); err != nil {
			return nil, err
		}
		exited = make(chan error, 1)
		go func() { exited <- child.Wait() }()
	}
	for {
		if res, e := c.request(ctx, "GET", "health", nil); e == nil {
			return res, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("hub did not become ready: %w", ctx.Err())
		case <-exited:
			return nil, fmt.Errorf("hub exited; inspect %s", filepath.Join(c.home, "service.log"))
		case <-time.After(100 * time.Millisecond):
		}
	}
}
func (c *client) stop(ctx context.Context) error {
	_, err := c.stopHub(ctx)
	return err
}

// stopHub reports whether this operation actually stopped a running hub.
// Failed maintenance restores only services that were active beforehand.
func (c *client) stopHub(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if c.managed() {
		return c.changeService(ctx, "stop")
	}
	if _, err := instance.Load(c.home); err != nil {
		return false, err
	}
	if lock, err := instance.Lock(c.home); err == nil {
		return false, lock.Unlock()
	}
	if _, err := c.request(ctx, "POST", "shutdown", struct{}{}); err != nil {
		return false, err
	}
	for {
		if lock, err := instance.Lock(c.home); err == nil {
			return true, lock.Unlock()
		}
		select {
		case <-ctx.Done():
			return false, errors.New("shutdown timed out")
		case <-time.After(100 * time.Millisecond):
		}
	}
}
