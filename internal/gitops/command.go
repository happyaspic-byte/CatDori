package gitops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Keep repository commands independent from the hub's current checkout and
// secrets. Git still uses the worker user's normal Git configuration, CA
// certificates, SSH agent and credential helpers. Project tests are trusted
// code and need a dedicated OS identity when isolation is required.
func command(ctx context.Context, dir string, git bool, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 3 * time.Second
	isolateProcess(cmd)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "HOME", "USER", "LOGNAME", "PATH", "LANG", "LC_CTYPE", "SHELL",
			"TMP", "TEMP", "TMPDIR", "SYSTEMROOT", "COMSPEC", "PATHEXT", "USERPROFILE",
			"APPDATA", "LOCALAPPDATA", "PROGRAMFILES", "HOMEDRIVE", "HOMEPATH",
			"XDG_CACHE_HOME", "XDG_CONFIG_HOME", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
			"SSL_CERT_FILE", "SSL_CERT_DIR", "GIT_SSL_CAINFO", "CURL_CA_BUNDLE",
			"GOCACHE", "GOMODCACHE", "GOPATH", "GOROOT", "GOTOOLCHAIN", "JAVA_HOME",
			"RUSTUP_HOME", "CARGO_HOME", "VIRTUAL_ENV", "NODE_EXTRA_CA_CERTS":
			cmd.Env = append(cmd.Env, entry)
		case "SSH_AUTH_SOCK":
			if git {
				cmd.Env = append(cmd.Env, entry)
			}
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1")
	if git {
		cmd.Env = append(cmd.Env, "LC_ALL=C")
		if ctx.Value(inspecting{}) != nil {
			// A diagnostic cannot fetch missing objects from a partial clone,
			// refresh the index or invoke a repository fsmonitor hook.
			cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_OPTIONAL_LOCKS=0",
				"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0=false")
		}
	}
	return cmd
}

// Keep even unexpected Git output bounded, including for large repositories.
type gitOutput struct {
	buf  bytes.Buffer
	full bool
}

func (b *gitOutput) Write(data []byte) (int, error) {
	if b.buf.Len()+len(data) > 2<<20 {
		b.full = true
		return len(data), nil
	}
	return b.buf.Write(data)
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := command(ctx, dir, true, "git", args...)
	var output gitOutput
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		// Never include stderr, command arguments or credential-bearing URLs.
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	if output.full {
		return "", fmt.Errorf("git %s: output limit exceeded", args[0])
	}
	return strings.TrimSuffix(output.buf.String(), "\n"), nil
}

// Verify executes the operator's configured argv without shell expansion.
// Recheck the checkout after the process exits, even for passing tests.
// A TestResult is valid only for its recorded commit and configuration.
func (w Worktree) Verify(ctx context.Context, sha string, argv []string) (TestResult, error) {
	r := TestResult{SHA: sha, ExitCode: -1}
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return r, errors.New("a test command is required")
	}
	if err := w.Check(ctx, sha); err != nil {
		return r, err
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	cmd := command(ctx, w.Path, false, argv[0], argv[1:]...)
	digest := sha256.Sum256([]byte(strings.Join(argv, "\x00")))
	r.CommandSHA256 = hex.EncodeToString(digest[:])
	output := sha256.New()
	cmd.Stdout, cmd.Stderr = output, output
	start := time.Now()
	err := cmd.Run()
	r.DurationMS = time.Since(start).Milliseconds()
	r.OutputSHA256 = hex.EncodeToString(output.Sum(nil))
	if cmd.ProcessState != nil {
		r.ExitCode = cmd.ProcessState.ExitCode()
	}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if err != nil {
		return r, fmt.Errorf("verification failed (exit %d): %w", r.ExitCode, err)
	}
	if err := w.Check(ctx, sha); err != nil {
		return r, fmt.Errorf("verification changed checkout: %w", err)
	}
	r.Passed = true
	return r, nil
}

// Status can report a clean checkout even when tracked files marked
// assume-unchanged or skip-worktree differ. Parse record flags without
// retaining the entire index in memory.
type indexFlags struct{ inside, special bool }

func (f *indexFlags) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if !f.inside && p[0] != 'H' {
			f.special = true
		}
		i := bytes.IndexByte(p, 0)
		f.inside = i < 0
		if f.inside {
			break
		}
		p = p[i+1:]
	}
	return n, nil
}

func visibleIndex(ctx context.Context, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := command(ctx, dir, true, "git", "ls-files", "-v", "-z")
	flags := indexFlags{}
	cmd.Stdout = &flags
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("inspect Git index: %w", err)
	}
	if flags.inside || flags.special {
		return errors.New("cannot verify checkout with special index flags")
	}
	return nil
}
