package instance

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPrivateInitialization(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hub")
	if err := Init(dir, "0.0.0.0:1234"); err == nil {
		t.Fatal("public listener accepted")
	}
	if err := Init(dir, "127.0.0.1:7737"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "admin.token")
	secret, err := ReadPrivate(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := Init(dir, "127.0.0.1:9900"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Authenticate(strings.TrimSpace(string(secret))); !ok || cfg.Listen != "127.0.0.1:7737" {
		t.Fatal("non-idempotent init")
	}
	if _, ok := cfg.Authenticate("wrong"); ok {
		t.Fatal("bad token")
	}
	l, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Unlock()
	if _, err = Lock(dir); err == nil {
		t.Fatal("acquired concurrent lock")
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = ReadPrivate(file); err == nil {
			t.Fatal("unprotected credentials accepted")
		}
	}
}
