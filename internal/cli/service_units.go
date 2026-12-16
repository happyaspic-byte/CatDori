package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/happyaspic-byte/CatDori/internal/instance"
)

const (
	hubUnit     = "catdori.service"
	updateUnit  = "catdori-update.service"
	timerUnit   = "catdori-update.timer"
	receiptFile = "systemd-user"
)

func unitNames(timer bool) []string {
	if timer {
		return []string{hubUnit, updateUnit, timerUnit}
	}
	return []string{hubUnit}
}

func unitDir() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "systemd", "user"), nil
}

func unitMarker(home string) string { return "# Managed by CatDori " + instance.Digest(home) + "\n" }

// Both Environment= and ExecStart= expand specifiers. Environment= does not
// expand dollars. The ':' executable prefix disables variable substitution in
// ExecStart= as well. No shell interprets any of these strings.
func quoteUnit(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(s) + `"`
}

func servicePath(path string) (string, error) {
	if path == "" {
		return "", errors.New("systemd requires a nonempty PATH")
	}
	seen := map[string]bool{}
	var dirs []string
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			return "", errors.New("use only absolute, nonempty directories in PATH before registering systemd")
		}
		if !seen[dir] {
			dirs = append(dirs, dir)
			seen[dir] = true
		}
	}
	return strings.Join(dirs, string(os.PathListSeparator)), nil
}

type userService struct {
	home, exe, dir string
}

func (s userService) units(path string, timer bool) (map[string][]byte, error) {
	for _, v := range []string{s.home, s.exe, s.dir, path} {
		if !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return nil, errors.New("systemd paths must be UTF-8 without control characters")
		}
	}
	if !filepath.IsAbs(s.exe) || strings.ContainsAny(s.exe, "'\"\\") {
		return nil, errors.New("install the systemd executable at an absolute path without quotes or backslashes")
	}
	if !filepath.IsAbs(s.home) || !filepath.IsAbs(s.dir) {
		return nil, errors.New("use absolute data and unit directories")
	}
	path, err := servicePath(path)
	if err != nil {
		return nil, err
	}
	header := unitMarker(s.home)
	environment := "Environment=" + quoteUnit("PATH="+path) + "\nEnvironment=" + quoteUnit("XDG_CONFIG_HOME="+filepath.Dir(filepath.Dir(s.dir))) + "\n"
	run := "ExecStart=" + quoteUnit(":"+s.exe) + " --home " + quoteUnit(s.home)
	// The hub owns its own shutdown. Detached workers may still have durable
	// attempts to finish while the hub is down, so signal only the main PID.
	files := map[string][]byte{hubUnit: []byte(header + `[Unit]
Description=CatDori OMP orchestration hub

[Service]
Type=exec
` + environment + run + ` serve
Restart=on-failure
RestartSec=5s
KillMode=process
TimeoutStopSec=45s
UMask=0077
NoNewPrivileges=yes

[Install]
WantedBy=default.target
`)}
	if timer {
		files[updateUnit] = []byte(header + `[Unit]
Description=Install a verified CatDori release

[Service]
Type=oneshot
UMask=0077
NoNewPrivileges=yes
TimeoutStartSec=20min
ExecCondition=/usr/bin/systemctl --user --quiet is-active catdori.service
` + environment + run + " update --restart\n")
		files[timerUnit] = []byte(header + `[Unit]
Description=Check CatDori releases weekly

[Timer]
Unit=catdori-update.service
OnCalendar=weekly
RandomizedDelaySec=2h
Persistent=true

[Install]
WantedBy=timers.target
`)
	}
	return files, nil
}

// A stale local enablement link can survive after its unit disappears.
// Never let a failed enable followed by a compensating disable remove it.
func (s userService) checkEnablementLink(name string, registered bool) error {
	target := "default.target.wants"
	if name == timerUnit {
		target = "timers.target.wants"
	} else if name != hubUnit {
		return nil
	}
	dir := filepath.Join(s.dir, target)
	if st, err := os.Lstat(dir); err == nil && !st.IsDir() {
		return fmt.Errorf("unmanaged systemd enablement directory %s", dir)
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	path := filepath.Join(dir, name)
	link, err := os.Readlink(path)
	if os.IsNotExist(err) {
		return nil
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(dir, link)
	}
	if err != nil || !registered || filepath.Clean(link) != filepath.Join(s.dir, name) {
		return fmt.Errorf("refusing unmanaged systemd enablement link %s", path)
	}
	return nil
}

// A receipt binds every managed file to this exact executable and data home.
// A comment alone cannot distinguish an edited unit from one we generated.
type registration struct {
	Executable string            `json:"executable"`
	Directory  string            `json:"directory"`
	Units      map[string]string `json:"units"`
}

func (s userService) receipt(units map[string][]byte) ([]byte, error) {
	r := registration{s.exe, s.dir, make(map[string]string, len(units))}
	for name, data := range units {
		r.Units[name] = instance.Digest(string(data))
	}
	return json.Marshal(r)
}

func serviceFile(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 256<<10 || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("refusing unmanaged, linked or nonprivate file %s", path)
	}
	return os.ReadFile(path)
}

func (s userService) registration() (registration, []byte, error) {
	raw, err := serviceFile(filepath.Join(s.home, receiptFile))
	var r registration
	if err != nil || raw == nil {
		return r, raw, err
	}
	invalid := errors.New("systemd registration does not match this installation")
	if json.Unmarshal(raw, &r) != nil || r.Directory != s.dir || r.Executable != s.exe {
		return r, nil, invalid
	}
	names := unitNames(len(r.Units) == 3)
	if len(names) != len(r.Units) {
		return r, nil, invalid
	}
	for _, name := range names {
		if len(r.Units[name]) != 64 {
			return r, nil, invalid
		}
	}
	return r, raw, nil
}

func (s userService) readUnit(r registration, name string) ([]byte, error) {
	path := filepath.Join(s.dir, name)
	old, err := serviceFile(path)
	if err != nil {
		return nil, err
	}
	digest, registered := r.Units[name]
	if !registered && old == nil {
		return nil, nil
	}
	if !registered || !bytes.HasPrefix(old, []byte(unitMarker(s.home))) || digest != instance.Digest(string(old)) {
		return nil, fmt.Errorf("refusing unmanaged, missing or modified unit %s", path)
	}
	return old, nil
}

// replaceServiceFile refuses to overwrite or remove an object that changed
// since preflight. New files use exclusive creation and existing files use
// the same atomic private writer as the instance configuration.
func replaceServiceFile(path string, old, next []byte) error {
	now, err := serviceFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(old, now) {
		return fmt.Errorf("file changed during systemd operation: %s", path)
	}
	if bytes.Equal(old, next) {
		return nil
	}
	if next == nil {
		return os.Remove(path)
	}
	if old != nil {
		return instance.WriteFile(path, next)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(next)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(path)
	}
	return err
}
