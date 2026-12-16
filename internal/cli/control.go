package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/instance"
)

// Each running instance publishes its ephemeral TLS certificate in its private
// directory. The CLI verifies it before sending a bearer token. Taking over an
// idle dashboard port or reusing the port of a crashed hub cannot impersonate it.
type controlEndpoint struct {
	Port int    `json:"port"`
	Cert []byte `json:"certificate"`
}

const controlFile = "control.json"

func listenControl(home string) (net.Listener, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(controlEndpoint{Port: ln.Addr().(*net.TCPAddr).Port, Cert: der})
	if err == nil {
		err = instance.WriteFile(filepath.Join(home, controlFile), data)
	}
	if err != nil {
		ln.Close()
		return nil, err
	}
	return tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}), nil
}

func (c *client) controlClient() (*http.Client, string, error) {
	data, err := instance.ReadPrivate(filepath.Join(c.home, controlFile))
	if err != nil {
		return nil, "", errors.New("local hub endpoint unavailable; run catdori start or check the private data directory")
	}
	var ep controlEndpoint
	if err := json.Unmarshal(data, &ep); err != nil || ep.Port < 1 || ep.Port > 65535 {
		return nil, "", errors.New("invalid local hub endpoint")
	}
	cert, err := x509.ParseCertificate(ep.Cert)
	if err != nil {
		return nil, "", err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}}
	api := &http.Client{Timeout: c.timeout, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return api, "https://127.0.0.1:" + strconv.Itoa(ep.Port) + "/api/v1/", nil
}
