package maintenance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func updateSum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func writeUpdateFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func readUpdateFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Compile a tiny isolated command at the production import path. This exercises
// real Go build metadata without downloading packages or depending on the UI.
func updateBuilds(t *testing.T) ([]byte, []byte) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "catdori"), 0700); err != nil {
		t.Fatal(err)
	}
	writeUpdateFile(t, filepath.Join(dir, "go.mod"), []byte("module github.com/happyaspic-byte/CatDori\n\ngo 1.25\n"), 0600)
	writeUpdateFile(t, filepath.Join(dir, "cmd", "catdori", "main.go"), []byte("package main\nvar version string\nfunc main(){println(version)}\n"), 0600)
	build := func(label string) []byte {
		name := filepath.Join(dir, label+".exe")
		cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -buildid= -X main.version="+label, "-o", name, "./cmd/catdori")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=", "GOPROXY=off", "GOWORK=off", "CGO_ENABLED=0")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture build: %v %s", err, output)
		}
		return readUpdateFile(t, name)
	}
	return build("before"), build("after")
}

func updateInstallation(t *testing.T, data []byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	name := "catdori"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	writeUpdateFile(t, path, data, 0700)
	return path, filepath.Join(dir, "."+name+".updates")
}

func checkInstalled(t *testing.T, path, label string, data []byte) {
	t.Helper()
	if !bytes.Equal(readUpdateFile(t, path), data) {
		t.Fatalf("installed bytes differ from %s", label)
	}
	out, err := exec.Command(path).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != label {
		t.Fatalf("installed fixture failed: %v %s", err, out)
	}
}

func TestInstallationUse(t *testing.T) {
	exe, dir := updateInstallation(t, []byte("fixture"))
	portable := func() {
		t.Helper()
		if l, err := LockHub(exe); err != nil || l != nil {
			t.Fatalf("standalone startup acquired a lock or failed: %v, %v", l, err)
		}
	}
	portable()
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("standalone startup created installation state")
	}
	writeUpdateFile(t, exe+".installed", []byte("other installer"), 0600)
	portable()
	writeUpdateFile(t, exe+".installed", []byte("catdori-install-v1\n"), 0600)
	hub := func() func() {
		t.Helper()
		l, err := LockHub(exe)
		if err != nil || l == nil {
			t.Fatalf("acquire shared installation lock: %v", err)
		}
		return func() {
			if err := l.Unlock(); err != nil {
				t.Fatal(err)
			}
		}
	}
	first, second := hub(), hub()
	first()
	prepared, err := LockInstallation(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Unlock()
	if _, err := LockReplacement(exe); err == nil {
		t.Fatal("one live hub still holds the installation")
	}
	second()
	change, err := LockReplacement(exe)
	if err != nil || change == nil {
		t.Fatalf("acquire exclusive installation lock: %v", err)
	}
	if _, err := LockHub(exe); err == nil {
		t.Fatal("hub started during replacement")
	}
	if err := os.Remove(exe + ".installed"); err != nil {
		t.Fatal(err)
	}
	if _, err := LockHub(exe); err == nil {
		t.Fatal("hub started during marker removal")
	}
	if err := change.Unlock(); err != nil {
		t.Fatal(err)
	}
	portable() // A later standalone binary may reuse the installation path.
	writeUpdateFile(t, exe+".installed", []byte("catdori-install-v1\n"), 0600)
	restarted := hub() // Startup may overlap the preparation lock during restart.
	restarted()
}

func TestUpdateAndRollback(t *testing.T) {
	before, after := updateBuilds(t)
	newDigest := updateSum(after)
	source := filepath.Join(t.TempDir(), "local")
	writeUpdateFile(t, source, after, 0600)
	t.Run("local idempotent install and one rollback", func(t *testing.T) {
		exe, state := updateInstallation(t, before)
		for i := 0; i < 2; i++ {
			if err := Update(t.Context(), exe, "latest", source, strings.ToUpper(newDigest)); err != nil {
				t.Fatal(err)
			}
			checkInstalled(t, exe, "after", after)
		}
		receipt := filepath.Join(state, newDigest+".rollback")
		if got := readUpdateFile(t, receipt); !bytes.Equal(got, append([]byte(updateSum(before)+"\n"), before...)) {
			t.Fatal("rollback receipt does not bind old bytes")
		}
		if err := Rollback(exe); err != nil {
			t.Fatal(err)
		}
		checkInstalled(t, exe, "before", before)
		if err := Rollback(exe); err == nil {
			t.Fatal("a rollback must not toggle versions")
		}
		if _, err := os.Stat(receipt); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("obsolete rollback file left behind")
		}
	})
	t.Run("prepare then stop before apply", func(t *testing.T) {
		exe, _ := updateInstallation(t, before)
		p, err := PrepareUpdate(t.Context(), exe, "", source, newDigest)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		if !p.Changed() {
			t.Fatal("different build classified as unchanged")
		}
		checkInstalled(t, exe, "before", before)
		if err := Update(t.Context(), exe, "", source, newDigest); err == nil {
			t.Fatal("prepared installation did not hold the update lock")
		}
		if err := p.Apply(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := p.Apply(t.Context()); err == nil {
			t.Fatal("applied twice")
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if err := Rollback(exe); err != nil {
			t.Fatal(err)
		}
		checkInstalled(t, exe, "before", before)
	})
	t.Run("recheck staged and installed files", func(t *testing.T) {
		for _, part := range []string{"candidate", "installed", "canceled"} {
			t.Run(part, func(t *testing.T) {
				exe, state := updateInstallation(t, before)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				p, err := PrepareUpdate(ctx, exe, "", source, newDigest)
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				switch part {
				case "candidate":
					writeUpdateFile(t, p.candidate, before, 0700)
				case "installed":
					writeUpdateFile(t, exe+".new", before, 0700)
					if err := os.Rename(exe+".new", exe); err != nil {
						t.Fatal(err)
					}
				case "canceled":
					cancel()
				}
				if err := p.Apply(ctx); err == nil {
					t.Fatal("unexpectedly installed")
				}
				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
				if err := p.Apply(t.Context()); err == nil {
					t.Fatal("closed update accepted")
				}
				files, err := os.ReadDir(state)
				if err != nil || len(files) != 1 || files[0].Name() != "lock" {
					t.Fatalf("staged files remained %v %v", files, err)
				}
				checkInstalled(t, exe, "before", before)
			})
		}
	})
	t.Run("recover staged files after interruption", func(t *testing.T) {
		exe, state := updateInstallation(t, before)
		if err := Update(t.Context(), exe, "", source, newDigest); err != nil {
			t.Fatal(err)
		}
		unrelated := filepath.Join(state, "operator-note")
		writeUpdateFile(t, unrelated, []byte("keep"), 0600)
		stale := []string{".candidate-1234", ".previous-12345", updateSum(before) + ".rollback"}
		for _, name := range stale {
			writeUpdateFile(t, filepath.Join(state, name), []byte("stale"), 0600)
		}
		p, err := PrepareUpdate(t.Context(), exe, "", source, newDigest)
		if err != nil {
			t.Fatal(err)
		}
		if p.Changed() {
			t.Fatal("identical build marked as change")
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		for _, name := range stale {
			if _, err := os.Lstat(filepath.Join(state, name)); !os.IsNotExist(err) {
				t.Fatalf("stale file retained %s", name)
			}
		}
		if got := string(readUpdateFile(t, unrelated)); got != "keep" {
			t.Fatal("unrelated file changed")
		}
		if err := Rollback(exe); err != nil {
			t.Fatal(err)
		}
		checkInstalled(t, exe, "before", before)
	})
	t.Run("release simulation and offline rollback", func(t *testing.T) {
		for _, version := range []string{"latest", "v1.2.3", "v1.2.3-rc.2"} {
			exe, _ := updateInstallation(t, before)
			sim := newReleaseSimulation(after, version)
			p, err := prepareUpdate(t.Context(), exe, version, "", newDigest, sim.client(t))
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(p.Apply(t.Context()), p.Close()); err != nil {
				t.Fatal(err)
			}
			checkInstalled(t, exe, "after", after)
			if err := Rollback(exe); err != nil {
				t.Fatal(err)
			}
			checkInstalled(t, exe, "before", before)
		}
	})
	t.Run("tampered or truncated download", func(t *testing.T) {
		exe, _ := updateInstallation(t, before)
		for _, bad := range [][]byte{append([]byte{0}, after[1:]...), after[1:], append(bytes.Clone(after), 0)} {
			sim := newReleaseSimulation(after, "latest")
			sim.binary = bad
			sim.chunked = true
			if p, err := prepareUpdate(t.Context(), exe, "latest", "", "", sim.client(t)); err == nil {
				p.Close()
				t.Fatal("incorrect binary accepted")
			}
		}
		checkInstalled(t, exe, "before", before)
	})
	t.Run("invalid local input", func(t *testing.T) {
		exe, state := updateInstallation(t, before)
		for _, args := range [][3]string{{"", source, ""}, {"", source, "zz"}, {"", source, strings.Repeat("f", 64)}, {"v1.2.3", source, newDigest}, {"", filepath.Dir(source), newDigest}, {"", exe + ".missing", newDigest}} {
			if err := Update(t.Context(), exe, args[0], args[1], args[2]); err == nil {
				t.Fatalf("accepted %q", args)
			}
		}
		foreign := bytes.ReplaceAll(after, []byte("GOARCH="+runtime.GOARCH), []byte("GOARCH="+strings.Repeat("x", len(runtime.GOARCH))))
		wrongCommand := bytes.ReplaceAll(after, []byte(commandPath), []byte(strings.Repeat("x", len(commandPath))))
		for _, data := range [][]byte{nil, []byte("invalid program"), foreign, wrongCommand} {
			path := filepath.Join(t.TempDir(), "test")
			writeUpdateFile(t, path, data, 0600)
			if err := Update(t.Context(), exe, "", path, updateSum(data)); err == nil {
				t.Fatal("invalid binary accepted despite correct digest")
			}
		}
		checkInstalled(t, exe, "before", before)
		files, err := os.ReadDir(state)
		if err != nil || len(files) != 1 || files[0].Name() != "lock" {
			t.Fatalf("unexpected staged files %v %v", files, err)
		}
	})
	t.Run("corrupt backup and mismatched current", func(t *testing.T) {
		exe, state := updateInstallation(t, before)
		if err := Update(t.Context(), exe, "", source, newDigest); err != nil {
			t.Fatal(err)
		}
		receipt := filepath.Join(state, newDigest+".rollback")
		valid := readUpdateFile(t, receipt)
		for _, invalid := range [][]byte{valid[:20], valid[:len(valid)-1], append([]byte("z"), valid[1:]...)} {
			writeUpdateFile(t, receipt, invalid, 0600)
			if err := Rollback(exe); err == nil {
				t.Fatal("invalid backup accepted")
			}
		}
		checkInstalled(t, exe, "after", after)
		writeUpdateFile(t, receipt, valid, 0600)
		writeUpdateFile(t, exe+".extern", before, 0700)
		if err := os.Rename(exe+".extern", exe); err != nil {
			t.Fatal(err)
		}
		if err := Rollback(exe); err == nil {
			t.Fatal("rollback applied to another build")
		}
		if got := readUpdateFile(t, receipt); !bytes.Equal(got, valid) {
			t.Fatal("unmatched recovery record lost during failed rollback")
		}
	})
	t.Run("lock and cancellation", func(t *testing.T) {
		exe, state := updateInstallation(t, before)
		l, err := updateLock(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := Update(t.Context(), exe, "", source, newDigest); err == nil || !strings.Contains(err.Error(), "another CatDori") {
			t.Fatalf("concurrent update lock: %v", err)
		}
		if err := l.Unlock(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, err = prepareCLI(ctx, exe, func() (updateSource, error) {
			cancel()
			return localUpdate(source, newDigest)
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("mid-update cancellation %v", err)
		}
		if err := Update(ctx, exe, "", source, newDigest); !errors.Is(err, context.Canceled) {
			t.Fatalf("preflight cancellation %v", err)
		}
		checkInstalled(t, exe, "before", before)
	})
	if runtime.GOOS != "windows" {
		t.Run("links and permissions", func(t *testing.T) {
			exe, state := updateInstallation(t, before)
			for _, item := range []struct{ from, to string }{{t.TempDir(), state}, {exe, exe + ".link"}, {source, source + ".link"}} {
				if err := os.Symlink(item.from, item.to); err != nil {
					t.Fatal(err)
				}
				target, path := exe, source
				if item.from == source {
					path = item.to
				}
				if item.from == exe {
					target = item.to
				}
				if err := Update(t.Context(), target, "", path, newDigest); err == nil {
					t.Fatal("update via symlink succeeded")
				}
				if err := os.Remove(item.to); err != nil {
					t.Fatal(err)
				}
			}
			for _, mode := range []os.FileMode{0600, 0720, 0702} {
				if err := os.Chmod(exe, mode); err != nil {
					t.Fatal(err)
				}
				if err := Update(t.Context(), exe, "", source, newDigest); err == nil {
					t.Fatal("unsafe executable mode accepted")
				}
			}
			if err := os.Chmod(exe, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(state, 0755); err != nil {
				t.Fatal(err)
			}
			if err := Update(t.Context(), exe, "", source, newDigest); err == nil {
				t.Fatal("public rollback directory accepted")
			}
			checkInstalled(t, exe, "before", before)
		})
	}
}

func TestUpdateInvalidSize(t *testing.T) {
	_, err := stageCLI(t.TempDir(), updateSource{io.NopCloser(strings.NewReader("")), updateLimit + 1, strings.Repeat("a", 64)}, 0700)
	if err == nil {
		t.Fatal("oversized binary accepted")
	}
}
