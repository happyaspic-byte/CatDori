//go:build linux

// Package workertest provides an isolated loopback OpenSSH server for integration tests.
package workertest

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Opt-in end-to-end SSH test with a private, temporary loopback-only sshd.
// It never touches the user's SSH configuration, authorized_keys or services.
type SSH struct {
	Alias                                  string
	t                                      *testing.T
	dir, daemon, addr, client, public, key string
	cmd                                    *exec.Cmd
	log                                    bytes.Buffer
}

func (s *SSH) Start() {
	s.t.Helper()
	s.log.Reset()
	s.cmd = exec.Command(s.daemon, "-D", "-e", "-f", filepath.Join(s.dir, "sshd_config"))
	s.cmd.Stderr = &s.log
	must(s.t, s.cmd.Start())
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(s.dir, "pid")); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	s.Stop()
	s.t.Fatalf("sshd startup failed: %s", s.log.String())
}

func (s *SSH) Stop() {
	if s.cmd != nil {
		s.cmd.Process.Signal(syscall.SIGTERM)
		s.cmd.Wait()
		s.cmd = nil
	}
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const Host = "fixture"

// Only forward directories needed by these runtimes and keep their order.
// The npm OMP directory can also contain a placeholder bun, and a working
// Bun installation can in turn have a different omp alongside it.
func runtimePath() string {
	selected := map[string]bool{}
	for _, name := range []string{"node", "bun", "omp"} {
		if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
			selected[filepath.Dir(path)] = true
		}
	}
	var dirs []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = filepath.Clean(dir)
		if selected[dir] {
			dirs = append(dirs, dir)
			delete(selected, dir)
		}
	}
	return strings.Join(append(dirs, "/usr/bin", "/bin"), ":")
}

// NewSSH starts an isolated worker and installs its client config for this
// test process and children. agentDir may only refer to the disposable
// omptest provider profile. Never supply a real user profile here.
func NewSSH(t *testing.T, exe, root, state, agentDir string) *SSH {
	t.Helper()
	if os.Getenv("CATDORI_SSH_TEST") != "1" {
		t.Skip("set CATDORI_SSH_TEST=1 to run unprivileged loopback OpenSSH")
	}
	if os.Geteuid() == 0 {
		t.Skip("requires a non-root test account")
	}
	account, err := user.Current()
	must(t, err)
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		sshd = "/usr/sbin/sshd"
	}
	ssh, err := exec.LookPath("ssh")
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(dir, 0700))
	if !regexp.MustCompile(`^[a-zA-Z0-9/_.-]+$`).MatchString(dir) {
		t.Skip("OpenSSH fixture requires a simple temporary path")
	}
	s := &SSH{t: t, dir: dir, daemon: sshd, Alias: Host}
	t.Cleanup(s.Stop)
	hostKey, clientKey := filepath.Join(dir, "host"), filepath.Join(dir, "client")
	for _, path := range []string{hostKey, clientKey} {
		must(t, exec.CommandContext(t.Context(), "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", path).Run())
	}
	host, err := os.ReadFile(hostKey + ".pub")
	must(t, err)
	key, err := os.ReadFile(clientKey + ".pub")
	must(t, err)
	s.key = string(key)
	s.public = string(host)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	must(t, ln.Close())
	s.addr = "[127.0.0.1]:" + port
	put := func(name, body string, perm os.FileMode) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), perm))
	}
	// StrictModes would reject all paths under a shared /tmp. Instead, this
	// isolated fixture uses a newly created owner-only directory, one fresh
	// key with forced command and no shell, password, tty or forwarding.
	put("authorized", fmt.Sprintf("restrict,command=\"%s/entry\" %s", dir, key), 0600)
	put("sshd_config", fmt.Sprintf(`ListenAddress 127.0.0.1
Port %s
HostKey %s
AuthorizedKeysFile %s/authorized
PidFile %s/pid
AllowUsers %s
StrictModes no
MaxStartups 32
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
AuthenticationMethods publickey
PermitRootLogin no
PermitTTY no
DisableForwarding yes
UsePAM no
`, port, hostKey, dir, dir, account.Username), 0600)
	put("known_hosts", s.addr+" "+s.public, 0600)
	s.client = filepath.Join(dir, "client_config")
	put("client_config", fmt.Sprintf(`Host fixture
    User %s
    HostName 127.0.0.1
    Port %s
    IdentityFile %s
    IdentitiesOnly yes
    IdentityAgent none
    UserKnownHostsFile %s/known_hosts
    GlobalKnownHostsFile none
`, account.Username, port, clientKey, dir), 0600)
	// Only the runtime path and the disposable provider profile travel to
	// the fixture. Never copy credentials, arbitrary environment or SSH keys.
	bin := runtimePath()
	profile := "export HOME=" + shQuote(t.TempDir()) + "\n"
	if pi := agentDir; pi != "" {
		// The remote login does not inherit the local fixture's environment.
		profile += "export PI_CODING_AGENT_DIR=" + shQuote(pi) + " PI_NO_UPDATE=1 AWS_EC2_METADATA_DISABLED=true\n"
	}
	agent := shQuote(exe) + " worker-agent --root " + shQuote(root)
	put("entry", fmt.Sprintf(`#!/bin/sh
set -eu
export PATH=%s CATDORI_WORKER_STATE=%s
%sif [ -f '%s/drop' ]; then
    mv '%s/drop' '%s/dropped'
    %s >/dev/null
    exit 1
fi
exec %s
`, shQuote(bin), shQuote(state), profile, dir, dir, dir, agent, agent), 0700)
	put("ssh", "#!/bin/sh\nexec "+shQuote(ssh)+" -F "+shQuote(s.client)+" \"$@\"\n", 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	s.Start()
	return s
}

func (s *SSH) ChangeHostKey(change bool) {
	s.t.Helper()
	key := s.public
	if change {
		key = s.key
	}
	must(s.t, os.WriteFile(filepath.Join(s.dir, "known_hosts"), []byte(s.addr+" "+key), 0600))
}

func (s *SSH) DropNextReply() {
	s.t.Helper()
	must(s.t, os.WriteFile(filepath.Join(s.dir, "drop"), nil, 0600))
}

// NewSSHCluster starts one isolated loopback server and worker ledger per
// checkout root. The hub's private client configuration selects each server
// by its unique alias. All fixtures share only the disposable model profile.
func NewSSHCluster(t *testing.T, exe string, roots []string, agentDir string) []*SSH {
	t.Helper()
	dir := t.TempDir()
	original := os.Getenv("PATH")
	ssh, err := exec.LookPath("ssh")
	must(t, err)
	var config strings.Builder
	var servers []*SSH
	for i, root := range roots {
		// Resolve each client's ssh from the original PATH, never through
		// an earlier fixture's wrapper.
		t.Setenv("PATH", original)
		s := NewSSH(t, exe, root, filepath.Join(t.TempDir(), "state"), agentDir)
		s.Alias = fmt.Sprintf("node%d", i)
		settings, err := os.ReadFile(s.client)
		must(t, err)
		config.WriteString(strings.Replace(string(settings), "Host "+Host+"\n", "Host "+s.Alias+"\n", 1))
		servers = append(servers, s)
	}
	path := filepath.Join(dir, "ssh_config")
	must(t, os.WriteFile(path, []byte(config.String()), 0600))
	script := "#!/bin/sh\nexec " + shQuote(ssh) + " -F " + shQuote(path) + " \"$@\"\n"
	must(t, os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0700))
	t.Setenv("PATH", dir+":"+original)
	return servers
}
