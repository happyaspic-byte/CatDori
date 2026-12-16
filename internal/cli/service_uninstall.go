//go:build linux || darwin

package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/maintenance"
)

func (c *client) uninstall(ctx context.Context) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := c.uninstallAt(ctx, exe); err != nil {
		return err
	}
	return c.emit(map[string]string{"removed": exe, "retained": c.home})
}

func installerOwned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid() && info.Mode().IsRegular()
}

// install.sh does not create a data directory until init or setup. A
// nonempty directory still needs the full configuration and idle checks.
func emptyHome(home string) (bool, error) {
	if err := instance.CheckDir(home); err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	entries, err := os.ReadDir(home)
	return len(entries) == 0, err
}

// uninstallAt preflights every owned file before stopping the hub. The
// executable is the final removal, after which there is nothing left to undo.
func (c *client) uninstallAt(ctx context.Context, exe string) (err error) {
	executable, err := os.Lstat(exe)
	if err != nil || !installerOwned(executable) {
		return errors.New("expected a regular installed executable owned by this user")
	}
	installed := exe + ".installed"
	receipt, err := os.Lstat(installed)
	if err != nil || !installerOwned(receipt) {
		return errors.New("expected an install.sh marker owned by this user")
	}
	data, err := instance.ReadPrivate(installed)
	if err != nil || string(data) != maintenance.InstallMarker {
		return errors.New("not managed by install.sh; remove the binary via the original installation method")
	}
	installLock, err := maintenance.LockInstallation(exe)
	if err != nil {
		return err
	}
	defer installLock.Unlock()
	fresh, err := emptyHome(c.home)
	if err != nil {
		return err
	}
	var s userService
	var names []string
	var marker []byte
	old := map[string][]byte{}
	prior := map[string]unitState{}
	if c.managed() {
		if runtime.GOOS != "linux" {
			return errors.New("systemd uninstall requires Linux")
		}
		dir, e := unitDir()
		if e != nil {
			return e
		}
		s = userService{home: c.home, exe: exe, dir: dir}
		lock, e := s.lock()
		if e != nil {
			return e
		}
		defer lock.Unlock()
		var r registration
		r, marker, err = s.registration()
		if err != nil {
			return err
		}
		if marker == nil {
			return errors.New("missing systemd registration")
		}
		names = unitNames(len(r.Units) == 3)
		for _, name := range names {
			old[name], err = s.readUnit(r, name)
			if err != nil {
				return err
			}
			prior[name], err = s.inspect(ctx, name, true)
			if err != nil {
				return err
			}
		}
		if prior[updateUnit].active {
			return errors.New("finish the running update before uninstall")
		}
	} else if runtime.GOOS == "linux" {
		dir, e := unitDir()
		if e != nil {
			return e
		}
		for _, name := range unitNames(true) {
			if _, e := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(e) {
				return fmt.Errorf("%s exists without a matching registration; check --home before uninstall", name)
			}
		}
	}

	var tx serviceChanges
	defer tx.finish(&err)
	if fresh {
		if stillEmpty, e := emptyHome(c.home); e != nil || !stillEmpty {
			return errors.New("data directory changed during uninstall")
		}
	} else {
		if err := maintenance.CheckIdle(ctx, c.home); err != nil {
			return err
		}
		if len(names) == 0 {
			stopped, err := c.stopHub(ctx)
			if err != nil {
				return err
			}
			if stopped {
				tx = append(tx, func(ctx context.Context) error {
					_, e := c.startHealth(ctx)
					return e
				})
			}
		} else {
			for _, name := range []string{timerUnit, hubUnit} {
				if prior[name].active {
					if err := tx.change(ctx, name, "stop", "start"); err != nil {
						return err
					}
				}
			}
		}
		l, err := instance.Lock(c.home)
		if err != nil {
			return err
		}
		defer l.Unlock()
		if err := maintenance.CheckIdle(ctx, c.home); err != nil {
			return err
		}
	}
	use, err := maintenance.LockReplacement(exe)
	if err != nil {
		return err
	}
	if use == nil {
		return errors.New("missing installation marker")
	}
	defer use.Unlock()
	if len(names) > 0 {
		for _, name := range []string{timerUnit, hubUnit} {
			if prior[name].enabled {
				if err := tx.change(ctx, name, "disable", "enable"); err != nil {
					return err
				}
			}
		}
		tx = append(tx, reloadUnits)
		for _, name := range names {
			if err := tx.write(filepath.Join(s.dir, name), old[name], nil); err != nil {
				return err
			}
		}
		if err := reloadUnits(ctx); err != nil {
			return err
		}
		if err := tx.write(filepath.Join(c.home, receiptFile), marker, nil); err != nil {
			return err
		}
	}
	if now, e := os.Lstat(installed); e != nil || !os.SameFile(now, receipt) {
		return errors.New("installation marker changed during uninstall")
	}
	if err := tx.write(installed, data, nil); err != nil {
		return err
	}
	now, err := os.Lstat(exe)
	if err != nil || !os.SameFile(now, executable) {
		return fmt.Errorf("installed executable changed during uninstall: %s", exe)
	}
	return os.Remove(exe)
}
