package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/instance"
)

func TestControlAuthenticatesServiceBeforeSendingToken(t *testing.T) {
	var unexpected atomic.Int32
	fake := func(w http.ResponseWriter, r *http.Request) {
		unexpected.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("bearer reached another listener")
		}
		io.WriteString(w, `{"status":"ok"}`)
	}
	public := httptest.NewServer(http.HandlerFunc(fake))
	defer public.Close()
	c := &client{home: filepath.Join(t.TempDir(), "private"), timeout: 3 * time.Second}
	if err := instance.Init(c.home, public.Listener.Addr().String()); err != nil {
		t.Fatal(err)
	}
	health := func() error { _, err := c.request(t.Context(), "GET", "health", nil); return err }
	if err := health(); err == nil {
		t.Fatal("accepted standalone public listener")
	}
	control, err := listenControl(c.home)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	cfg, err := instance.Load(c.home)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Authenticate(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); !ok || r.TLS == nil {
			t.Error("invalid control request")
		}
		requests.Add(1)
		io.WriteString(w, `{"status":"ok"}`)
	})}
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- server.Serve(control) }()
	if err := health(); err != nil {
		t.Fatal(err)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
	// Reuse the original certificate metadata with another TLS endpoint.
	other := httptest.NewTLSServer(http.HandlerFunc(fake))
	defer other.Close()
	name := filepath.Join(c.home, controlFile)
	data, err := instance.ReadPrivate(name)
	if err != nil {
		t.Fatal(err)
	}
	var stale controlEndpoint
	if err := json.Unmarshal(data, &stale); err != nil {
		t.Fatal(err)
	}
	stale.Port = other.Listener.Addr().(*net.TCPAddr).Port
	data, err = json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.WriteFile(name, data); err != nil {
		t.Fatal(err)
	}
	if err := health(); err == nil {
		t.Fatal("accepted another certificate")
	}
	if requests.Load() != 1 || unexpected.Load() != 0 {
		t.Fatal("request reached wrong listener")
	}
}
