package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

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

// uninstallAt preflights every owned file before stopping the hub. The
// executable is the final removal, after which there is nothing left to undo.
func (c *client) uninstallAt(ctx context.Context, exe string) (err error) {
	executable, err := os.Lstat(exe)
	if err != nil || !executable.Mode().IsRegular() {
		return errors.New("expected a regular installed executable")
	}
	installed := exe + ".installed"
	data, err := instance.ReadPrivate(installed)
	if err != nil || string(data) != "catdori-install-v1\n" {
		return errors.New("not managed by install.sh; remove the binary via the original installation method")
	}
	if err := instance.CheckDir(c.home); err != nil {
		return err
	}
	installLock, err := maintenance.LockInstallation(exe)
	if err != nil {
		return err
	}
	defer installLock.Unlock()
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
		if _, e := os.Lstat(filepath.Join(dir, hubUnit)); !os.IsNotExist(e) {
			return errors.New("systemd unit exists without a matching registration; check --home before uninstall")
		}
	}

	var tx serviceChanges
	defer tx.finish(&err)
	if len(names) == 0 {
		if err := c.stop(ctx); err != nil {
			return err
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
	if err := c.idle(ctx); err != nil {
		return err
	}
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
	if err := tx.write(installed, data, nil); err != nil {
		return err
	}
	now, err := os.Lstat(exe)
	if err != nil || !os.SameFile(now, executable) {
		return fmt.Errorf("installed executable changed during uninstall: %s", exe)
	}
	return os.Remove(exe)
}
