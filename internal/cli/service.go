package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

func (c *client) managed() bool {
	_, err := os.Lstat(filepath.Join(c.home, receiptFile))
	// A broken or unreadable receipt must never trigger a detached fallback.
	return !os.IsNotExist(err)
}

func (c *client) service() (userService, error) {
	if runtime.GOOS != "linux" {
		return userService{}, errors.New("systemd requires Linux")
	}
	if err := instance.CheckDir(c.home); err != nil {
		return userService{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return userService{}, err
	}
	dir, err := unitDir()
	if err != nil {
		return userService{}, err
	}
	return userService{home: c.home, exe: exe, dir: dir}, nil
}

func (s userService) lock() (*flock.Flock, error) {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return nil, err
	}
	st, err := os.Lstat(s.dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
		return nil, errors.New("systemd unit directory must be a trusted directory and not a link")
	}
	file := filepath.Join(s.dir, ".catdori.lock")
	if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid systemd registration lock")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	lock := flock.New(file)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("another CatDori systemd operation is in progress")
	}
	return lock, nil
}

func systemctl(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_PAGER=")
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return out, fmt.Errorf("systemctl --user %s failed; check the systemd user session: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

type unitState struct {
	enabled, active bool
}

// A higher-priority unit or a unit installed outside the local configuration
// tree can have the same name. Verify what the user manager would operate on.
func (s userService) inspect(ctx context.Context, name string, registered bool) (unitState, error) {
	if err := s.checkEnablementLink(name, registered); err != nil {
		return unitState{}, err
	}
	out, err := systemctl(ctx, "show", "--property=LoadState,FragmentPath,UnitFileState,ActiveState,DropInPaths", name)
	props := map[string]string{}
	for line := range strings.SplitSeq(string(out), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			props[k] = v
		}
	}
	var state unitState
	if !registered && props["LoadState"] == "not-found" && props["FragmentPath"] == "" {
		var exit *exec.ExitError
		if err == nil || errors.As(err, &exit) && exit.ExitCode() == 4 {
			return state, nil
		}
	}
	if err != nil {
		return state, err
	}
	if !registered || props["LoadState"] != "loaded" || props["FragmentPath"] != filepath.Join(s.dir, name) || strings.Contains(props["DropInPaths"], name+".d/") {
		return state, fmt.Errorf("refusing unmanaged, shadowed or overridden systemd unit %s", name)
	}
	switch props["UnitFileState"] {
	case "enabled":
		state.enabled = true
	case "disabled", "static":
	default:
		return state, fmt.Errorf("unexpected enablement state for %s", name)
	}
	switch props["ActiveState"] {
	case "active", "activating", "deactivating", "reloading", "refreshing":
		// A service in the auto-restart delay must remain stoppable
		// so a failed update can roll back to the earlier binary.
		state.active = true
	case "inactive", "failed":
	default:
		return state, fmt.Errorf("systemd unit %s is changing state", name)
	}
	return state, nil
}

func (c *client) system(ctx context.Context, action string) error {
	_, err := c.changeService(ctx, action)
	return err
}

func (c *client) changeService(ctx context.Context, action string) (bool, error) {
	s, err := c.service()
	if err != nil {
		return false, err
	}
	r, receipt, err := s.registration()
	if err != nil {
		return false, err
	}
	if receipt == nil {
		return false, errors.New("missing systemd registration")
	}
	if _, err := s.readUnit(r, hubUnit); err != nil {
		return false, err
	}
	state, err := s.inspect(ctx, hubUnit, true)
	if err != nil {
		return false, err
	}
	_, err = systemctl(ctx, action, hubUnit)
	return state.active, err
}

// Undo actions run in reverse under a fresh timeout even if the initiating
// command was interrupted. Rollback failures are returned to the operator.
type serviceChanges []func(context.Context) error

func (tx *serviceChanges) finish(err *error) {
	if *err == nil || len(*tx) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for i := len(*tx) - 1; i >= 0; i-- {
		if e := (*tx)[i](ctx); e != nil {
			*err = errors.Join(*err, fmt.Errorf("service rollback: %w", e))
		}
	}
}

func (tx *serviceChanges) write(path string, old, next []byte) error {
	if bytes.Equal(old, next) {
		return nil
	}
	*tx = append(*tx, func(context.Context) error {
		if cur, err := serviceFile(path); err == nil && bytes.Equal(cur, old) {
			return nil
		}
		return replaceServiceFile(path, next, old)
	})
	return replaceServiceFile(path, old, next)
}

func (tx *serviceChanges) change(ctx context.Context, unit, action, undo string) error {
	// A failed systemctl call may have already modified an enablement link.
	*tx = append(*tx, func(ctx context.Context) error {
		_, err := systemctl(ctx, undo, unit)
		return err
	})
	_, err := systemctl(ctx, action, unit)
	return err
}

func reloadUnits(ctx context.Context) error {
	_, err := systemctl(ctx, "daemon-reload")
	return err
}

func (c *client) register(ctx context.Context, updates bool) error {
	s, err := c.service()
	if err != nil {
		return err
	}
	return s.register(ctx, updates)
}

func (s userService) register(ctx context.Context, updates bool) (err error) {
	lock, err := s.lock()
	if err != nil {
		return err
	}
	defer lock.Unlock()
	r, marker, err := s.registration()
	if err != nil {
		return err
	}
	timer := updates || len(r.Units) == 3
	next, err := s.units(os.Getenv("PATH"), timer)
	if err != nil {
		return err
	}
	newMarker, err := s.receipt(next)
	if err != nil {
		return err
	}
	names := unitNames(timer)
	current := make(map[string][]byte)
	prior := make(map[string]unitState)
	for _, name := range names {
		current[name], err = s.readUnit(r, name)
		if err != nil {
			return err
		}
		prior[name], err = s.inspect(ctx, name, current[name] != nil)
		if err != nil {
			return err
		}
		if name != timerUnit && prior[name].active {
			return fmt.Errorf("stop %s before reconfiguration", name)
		}
	}
	tx := serviceChanges{reloadUnits}
	defer tx.finish(&err)
	for _, name := range names {
		if err := tx.write(filepath.Join(s.dir, name), current[name], next[name]); err != nil {
			return err
		}
	}
	if err := reloadUnits(ctx); err != nil {
		return err
	}
	for _, name := range names {
		if _, err := s.inspect(ctx, name, true); err != nil {
			return err
		}
	}
	if err := tx.write(filepath.Join(s.home, receiptFile), marker, newMarker); err != nil {
		return err
	}
	if !prior[hubUnit].enabled {
		if err := tx.change(ctx, hubUnit, "enable", "disable"); err != nil {
			return err
		}
	}
	if updates {
		if !prior[timerUnit].enabled {
			if err := tx.change(ctx, timerUnit, "enable", "disable"); err != nil {
				return err
			}
		}
		if !prior[timerUnit].active {
			return tx.change(ctx, timerUnit, "start", "stop")
		}
	}
	return nil
}
