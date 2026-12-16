// Package instance manages private installation files and process identity.
package instance

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/gofrs/flock"
	"github.com/happyaspic-byte/CatDori/internal/messaging"
)

// Version is injected at build time. Never label development binaries as stable.
var Version = "dev"

type Account struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Digest string `json:"digest"`
}

type Config struct {
	Listen       string           `json:"listen"`
	OMP          string           `json:"omp,omitempty"`
	SuperkitPath string           `json:"superkit_path,omitempty"`
	Users        []Account        `json:"users"`
	Messaging    messaging.Config `json:"messaging"`
	GitHubToken  string           `json:"github_token,omitempty"`
}

func DefaultHome() string {
	if dir := os.Getenv("CATDORI_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".catdori")
}
func Token() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func Digest(token string) string {
	d := sha256.Sum256([]byte(token))
	return hex.EncodeToString(d[:])
}
func (c Config) Authenticate(token string) (Account, bool) {
	var match Account
	hash := Digest(token)
	for _, a := range c.Users {
		if subtle.ConstantTimeCompare([]byte(a.Digest), []byte(hash)) == 1 {
			match = a
		}
	}
	return match, match.Name != "" && len(token) >= 32
}
func (c Config) Validate() error {
	h, p, e := net.SplitHostPort(c.Listen)
	port, err := strconv.ParseUint(p, 10, 16)
	if e != nil || !net.ParseIP(h).IsLoopback() || err != nil || port == 0 {
		return errors.New("listen must be a loopback IP and port; use a TLS reverse proxy for remote access")
	}
	admin := false
	seen := map[string]bool{}
	for _, u := range c.Users {
		b, err := hex.DecodeString(u.Digest)
		if err != nil || len(b) != 32 || strings.TrimSpace(u.Name) == "" || seen[u.Name] || seen[u.Digest] {
			return errors.New("invalid or duplicate account")
		}
		seen[u.Name] = true
		seen[u.Digest] = true
		switch u.Role {
		case "admin":
			admin = true
		case "operator", "viewer":
		default:
			return fmt.Errorf("invalid role for %q", u.Name)
		}
	}
	if !admin {
		return errors.New("at least one administrator required")
	}
	return c.Messaging.Validate()
}
func CheckDir(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
		return errors.New("use an absolute, private data directory")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return errors.New("data directory must be private (0700) and not a symlink")
	}
	return nil
}
func Lock(dir string) (*flock.Flock, error) {
	if err := CheckDir(dir); err != nil {
		return nil, err
	}
	f := flock.New(filepath.Join(dir, "instance.lock"))
	ok, err := f.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("CatDori is running or maintenance in progress")
	}
	return f, nil
}

// WriteFile atomically installs a private file in an existing directory.
func WriteFile(name string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), name); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		d, e := os.Open(filepath.Dir(name))
		if e != nil {
			return e
		}
		defer d.Close()
		return d.Sync()
	}
	return nil
}

// RestoreJournal exists only while the offline restore transaction is
// replacing private files. A crash leaves it in place until recovery runs.
const RestoreJournal = ".restore-in-progress"

func checkRestore(dir string) error {
	_, err := os.Lstat(filepath.Join(dir, RestoreJournal))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("restore interrupted or in progress. Stop CatDori and rerun restore before starting")
}

func Init(dir, listen string) error {
	if err := checkRestore(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := CheckDir(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, "config.json")); err == nil {
		_, err = Load(dir)
		return err
	} else if !os.IsNotExist(err) {
		return err
	}
	l, err := Lock(dir)
	if err != nil {
		return err
	}
	defer l.Unlock()
	if _, err = os.Lstat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
		return errors.New("config already exists")
	}
	path := filepath.Join(dir, "admin.token")
	token := Token()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errors.New("admin.token already exists; keep it and restore its matching config")
	}
	c := Config{Listen: listen, Users: []Account{{"admin", "admin", Digest(token)}}}
	if err := c.Validate(); err != nil {
		return err
	}
	if err := WriteFile(path, []byte(token+"\n")); err != nil {
		return err
	}
	if err := Save(dir, c); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}
func ReadPrivate(name string) ([]byte, error) {
	st, e := os.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("use a private regular file (0600) for %s", name)
	}
	return os.ReadFile(name)
}
func Load(dir string) (Config, error) {
	var c Config
	if err := checkRestore(dir); err != nil {
		return c, err
	}
	if err := CheckDir(dir); err != nil {
		return c, err
	}
	b, err := ReadPrivate(filepath.Join(dir, "config.json"))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, errors.New("invalid config.json")
	}
	return c, c.Validate()
}
func Save(dir string, c Config) error {
	if err := checkRestore(dir); err != nil {
		return err
	}
	if err := c.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(filepath.Join(dir, "config.json"), append(b, '\n'))
}
