package cli

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/maintenance"
)

// PATH contains only the test fixture. This script emulates user-manager
// replies and enablement, including a failure after a partial state change.
const systemctlFixture = `#!/bin/sh
set -eu
[ "$1" = --user ] || exit 90
shift
name=${2-}
state="$TEST_SYSTEMD"
if [ "$1" = show ]; then
  name="$3"
  unit="$XDG_CONFIG_HOME/systemd/user/$name"
  fragment="$unit"
  if [ "${TEST_SHADOW-}" = "$name" ]; then
    fragment="/etc/systemd/user/$name"
  elif [ ! -f "$unit" ]; then
    printf 'LoadState=not-found\nFragmentPath=\n'
    exit 4
  fi
  active=inactive
  enabled=disabled
  [ "$name" != catdori-update.service ] || enabled=static
  [ ! -f "$state/$name.enabled" ] || enabled=enabled
  [ ! -f "$state/$name.active" ] || active=active
  [ "${TEST_RESTARTING-}" != "$name" ] || active=activating
  printf 'LoadState=loaded\nFragmentPath=%s\nUnitFileState=%s\nActiveState=%s\n' "$fragment" "$enabled" "$active"
  [ "${TEST_OVERRIDE-}" != "$name" ] || printf 'DropInPaths=%s.d/override.conf\n' "$fragment"
  exit 0
fi
printf '%s\n' "$*" >> "$state/actions"
case "$1" in
  enable) : > "$state/$name.enabled" ;;
  disable) /bin/rm -f "$state/$name.enabled" ;;
  start) : > "$state/$name.active" ;;
  stop) /bin/rm -f "$state/$name.active" ;;
  daemon-reload) : ;;
  *) exit 91 ;;
esac
if [ "${TEST_FAIL-}" = "$*" ] && [ ! -f "$state/failed" ]; then
  : > "$state/failed"
  exit 42
fi
`

type serviceTest struct {
	t         *testing.T
	c         *client
	s         userService
	bin, root string
}

func requireService(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func serviceTestDir(t *testing.T) serviceTest {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin space%u$PATH")
	home := filepath.Join(dir, `hub 데이터 %n $HOME "quote" \backslash`)
	config := filepath.Join(dir, "config")
	runtime := filepath.Join(dir, "run")
	for _, path := range []string{bin, config, runtime} {
		requireService(t, os.Mkdir(path, 0700))
	}
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "missing-bus"))
	t.Setenv("PATH", bin)
	t.Setenv("TEST_SYSTEMD", dir)
	requireService(t, os.WriteFile(filepath.Join(bin, "systemctl"), []byte(systemctlFixture), 0700))
	requireService(t, instance.Init(home, "127.0.0.1:8790"))
	u, err := unitDir()
	requireService(t, err)
	exe := filepath.Join(bin, "catdori")
	requireService(t, os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0700))
	requireService(t, os.WriteFile(exe+".installed", []byte("catdori-install-v1\n"), 0600))
	return serviceTest{t: t, c: &client{home: home, json: true, timeout: time.Second}, s: userService{home: home, exe: exe, dir: u}, bin: bin, root: dir}
}

func (f serviceTest) read(path string) []byte {
	f.t.Helper()
	b, err := os.ReadFile(path)
	requireService(f.t, err)
	return b
}

func (f serviceTest) absent(path string) {
	f.t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		f.t.Fatalf("expected absent file %s, got %v", path, err)
	}
}

func (f serviceTest) state(name string, want bool) {
	f.t.Helper()
	_, err := os.Stat(filepath.Join(f.root, name))
	if (err == nil) != want {
		f.t.Fatalf("unexpected %s state, want %v", name, want)
	}
}

func (f serviceTest) assertInstalled() {
	f.t.Helper()
	r, _, err := f.s.registration()
	requireService(f.t, err)
	for _, name := range unitNames(true) {
		b, err := f.s.readUnit(r, name)
		requireService(f.t, err)
		if len(b) == 0 {
			f.t.Fatal("missing unit", name)
		}
	}
	f.state(hubUnit+".enabled", true)
	f.state(timerUnit+".enabled", true)
	f.state(timerUnit+".active", true)
}

func TestSystemdOfflineVerify(t *testing.T) {
	parser, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("systemd-analyze unavailable")
	}
	f := serviceTestDir(t)
	requireService(t, f.s.register(t.Context(), true))
	f.assertInstalled()
	args := []string{"--user", "--man=no", "verify"}
	for _, name := range unitNames(true) {
		args = append(args, filepath.Join(f.s.dir, name))
	}
	cmd := exec.CommandContext(t.Context(), parser, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("offline parser rejected generated unit: %v %s", err, out)
	}
}

func TestSystemdPathAndAutostart(t *testing.T) {
	f := serviceTestDir(t)
	t.Setenv("PATH", f.bin+":"+f.bin)
	t.Setenv("OPERATOR_TOKEN", "must-never-be-copied")
	requireService(t, f.s.register(t.Context(), true))
	f.assertInstalled()
	f.state(hubUnit+".active", false)
	for _, name := range unitNames(true) {
		data := string(f.read(filepath.Join(f.s.dir, name)))
		if !strings.HasPrefix(data, unitMarker(f.s.home)) || strings.Contains(data, "must-never-be-copied") {
			t.Fatal("unit ownership or environment leak")
		}
		var want []string
		switch name {
		case hubUnit:
			want = []string{"WantedBy=default.target", "Restart=on-failure", "KillMode=process", "TimeoutStopSec=45s", "serve"}
		case updateUnit:
			want = []string{"Type=oneshot", "TimeoutStartSec=20min", "ExecCondition=/usr/bin/systemctl --user --quiet is-active catdori.service", "update --restart"}
		case timerUnit:
			want = []string{"Persistent=true", "OnCalendar=weekly", "WantedBy=timers.target", "Unit=" + updateUnit}
		}
		if name != timerUnit {
			want = append(want, `ExecStart=":`, `bin space%%u$PATH/catdori"`, `hub 데이터 %%n $HOME \"quote\" \\backslash`, "UMask=0077", "NoNewPrivileges=yes")
			if !strings.Contains(data, "Environment="+quoteUnit("PATH="+f.bin)+"\n") || strings.Contains(data, "$$PATH") {
				t.Fatal("PATH escaping changed literal values")
			}
		}
		for _, fragment := range want {
			if !strings.Contains(data, fragment) {
				t.Fatalf("missing %q in %s", fragment, data)
			}
		}
	}
	// Re-registering without the optional flag must not remove a timer.
	requireService(t, f.s.register(t.Context(), false))
	f.assertInstalled()
	actions := string(f.read(filepath.Join(f.root, "actions")))
	if strings.Count(actions, "enable "+hubUnit+"\n") != 1 || strings.Count(actions, "start "+timerUnit+"\n") != 1 {
		t.Fatal(actions)
	}
}

func TestSystemdInvalidPaths(t *testing.T) {
	f := serviceTestDir(t)
	for _, path := range []string{"", "relative", "/bin:", "/bin:./tools", "/bin\nStart=bad", "/unsafe\tpath"} {
		if _, err := f.s.units(path, true); err == nil {
			t.Fatalf("invalid PATH accepted: %q", path)
		}
	}
	for _, exe := range []string{"relative", `/bin/quote"`, `/bin/back\slash`, "/bin/apostrophe'", "/bin/newline\n"} {
		s := f.s
		s.exe = exe
		if _, err := s.units(f.bin, true); err == nil {
			t.Fatalf("invalid executable accepted: %q", exe)
		}
	}
}

func TestSystemdRegistrationPreflight(t *testing.T) {
	for _, scenario := range []string{"foreign", "link", "shadow", "lock", "unmanaged receipt", "stale enablement"} {
		t.Run(scenario, func(t *testing.T) {
			f := serviceTestDir(t)
			requireService(t, os.MkdirAll(f.s.dir, 0700))
			foreign := filepath.Join(f.s.dir, timerUnit)
			switch scenario {
			case "foreign":
				requireService(t, os.WriteFile(foreign, []byte("user-owned"), 0600))
			case "link":
				requireService(t, os.Symlink(f.s.exe, foreign))
			case "shadow":
				t.Setenv("TEST_SHADOW", timerUnit)
			case "lock":
				l, err := f.s.lock()
				requireService(t, err)
				defer l.Unlock()
			case "stale enablement":
				target := filepath.Join(f.s.dir, "default.target.wants")
				requireService(t, os.Mkdir(target, 0700))
				requireService(t, os.Symlink(filepath.Join(f.root, "external"), filepath.Join(target, hubUnit)))
			case "unmanaged receipt":
				requireService(t, instance.WriteFile(filepath.Join(f.s.home, receiptFile), []byte("unmanaged")))
			}
			if err := f.s.register(t.Context(), true); err == nil {
				t.Fatal("unsafe registration succeeded")
			}
			f.absent(filepath.Join(f.s.dir, hubUnit))
			f.absent(filepath.Join(f.s.dir, updateUnit))
			f.absent(filepath.Join(f.root, "actions"))
			if scenario == "foreign" && string(f.read(foreign)) != "user-owned" {
				t.Fatal("foreign unit overwritten")
			}
		})
	}
}

func TestSystemdFailureCompensation(t *testing.T) {
	for _, action := range []string{"daemon-reload", "enable " + hubUnit, "enable " + timerUnit, "start " + timerUnit} {
		t.Run(action, func(t *testing.T) {
			f := serviceTestDir(t)
			t.Setenv("TEST_FAIL", action)
			if err := f.s.register(t.Context(), true); err == nil {
				t.Fatal("manager failure ignored")
			}
			for _, name := range unitNames(true) {
				f.absent(filepath.Join(f.s.dir, name))
				f.state(name+".active", false)
				f.state(name+".enabled", false)
			}
			f.absent(filepath.Join(f.s.home, receiptFile))
			requireService(t, f.s.register(t.Context(), true))
			f.assertInstalled()
		})
	}

	t.Run("keep prior registration", func(t *testing.T) {
		f := serviceTestDir(t)
		requireService(t, f.s.register(t.Context(), false))
		path := filepath.Join(f.s.dir, hubUnit)
		old := f.read(path)
		marker := filepath.Join(f.s.home, receiptFile)
		receipt := f.read(marker)
		t.Setenv("PATH", f.bin+":/extra/tools")
		t.Setenv("TEST_FAIL", "start "+timerUnit)
		if err := f.s.register(t.Context(), true); err == nil {
			t.Fatal("failed upgrade unexpectedly succeeded")
		}
		f.state(hubUnit+".enabled", true)
		f.absent(filepath.Join(f.s.dir, timerUnit))
		if !bytes.Equal(old, f.read(path)) || !bytes.Equal(receipt, f.read(marker)) {
			t.Fatal("existing registration changed")
		}
	})
}

func TestSystemdUninstall(t *testing.T) {
	for _, failure := range []string{"", "disable " + hubUnit, "daemon-reload", "tampered", "wrong executable", "busy update", "update lock"} {
		t.Run(failure, func(t *testing.T) {
			f := serviceTestDir(t)
			requireService(t, f.s.register(t.Context(), true))
			requireService(t, os.WriteFile(filepath.Join(f.root, hubUnit+".active"), nil, 0600))
			data := f.read(filepath.Join(f.s.home, "config.json"))
			exe := f.s.exe
			switch failure {
			case "tampered":
				path := filepath.Join(f.s.dir, updateUnit)
				requireService(t, os.WriteFile(path, append(f.read(path), []byte("# operator edit\n")...), 0600))
			case "wrong executable":
				exe = filepath.Join(f.root, "different")
				requireService(t, os.WriteFile(exe, []byte("other"), 0700))
				requireService(t, os.WriteFile(exe+".installed", []byte("catdori-install-v1\n"), 0600))
			case "update lock":
				lock, err := maintenance.LockInstallation(exe)
				requireService(t, err)
				defer lock.Unlock()
			case "busy update":
				requireService(t, os.WriteFile(filepath.Join(f.root, updateUnit+".active"), nil, 0600))
			default:
				t.Setenv("TEST_FAIL", failure)
			}
			err := f.c.uninstallAt(t.Context(), exe)
			if !bytes.Equal(data, f.read(filepath.Join(f.s.home, "config.json"))) {
				t.Fatal("data removed during uninstall")
			}
			if failure == "" {
				requireService(t, err)
				for _, name := range unitNames(true) {
					f.absent(filepath.Join(f.s.dir, name))
					f.state(name+".enabled", false)
					f.state(name+".active", false)
				}
				f.absent(exe)
				f.absent(exe + ".installed")
				f.absent(filepath.Join(f.s.home, receiptFile))
			} else {
				if err == nil {
					t.Fatal("unsafe uninstall succeeded")
				}
				f.read(exe)
				f.read(exe + ".installed")
				f.state(hubUnit+".active", true)
				if failure != "tampered" {
					f.assertInstalled()
				}
			}
		})
	}
}

func TestUninstallMissingHomeRefusesOrphanedUnits(t *testing.T) {
	for _, unit := range unitNames(true) {
		t.Run(unit, func(t *testing.T) {
			f := serviceTestDir(t)
			f.c.home = filepath.Join(f.root, "missing")
			requireService(t, os.MkdirAll(f.s.dir, 0700))
			path := filepath.Join(f.s.dir, unit)
			requireService(t, os.WriteFile(path, []byte("existing unit"), 0600))
			if err := f.c.uninstallAt(t.Context(), f.s.exe); err == nil {
				t.Fatal("uninstalled despite an unaccounted systemd unit")
			}
			f.read(f.s.exe)
			f.read(path)
		})
	}
}

func TestSystemdUninstallLeavesBusyServiceRunning(t *testing.T) {
	f := serviceTestDir(t)
	requireService(t, f.s.register(t.Context(), false))
	requireService(t, os.WriteFile(filepath.Join(f.root, hubUnit+".active"), nil, 0600))
	db, err := hub.OpenDB(t.Context(), f.s.home)
	requireService(t, err)
	defer db.Close()
	_, err = db.Exec("INSERT INTO records(kind,id,parent,data) VALUES ('active','attempt','task','{}')")
	requireService(t, err)
	if err = f.c.uninstallAt(t.Context(), f.s.exe); err == nil || !strings.Contains(err.Error(), "active worker") {
		t.Fatalf("expected busy installation, got %v", err)
	}
	if strings.Contains(string(f.read(filepath.Join(f.root, "actions"))), "stop "+hubUnit) {
		t.Fatal("interrupted a running hub before checking worker activity")
	}
	f.state(hubUnit+".active", true)
	f.read(f.s.exe)
}

func TestSystemdControlOwnership(t *testing.T) {
	f := serviceTestDir(t)
	requireService(t, f.c.register(t.Context(), false))
	if !f.c.managed() {
		t.Fatal("registration missing")
	}
	requireService(t, f.c.system(t.Context(), "start"))
	f.state(hubUnit+".active", true)
	for _, key := range []string{"TEST_SHADOW", "TEST_OVERRIDE"} {
		t.Setenv(key, hubUnit)
		if err := f.c.system(t.Context(), "stop"); err == nil {
			t.Fatal("unmanaged service controlled")
		}
		f.state(hubUnit+".active", true)
		t.Setenv(key, "")
	}
	t.Setenv("TEST_RESTARTING", hubUnit)
	requireService(t, f.c.system(t.Context(), "stop"))
	f.state(hubUnit+".active", false)
	if err := os.Remove(filepath.Join(f.s.home, receiptFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := f.c.system(t.Context(), "start"); err == nil {
		t.Fatal("managed service controlled without receipt")
	}
}
