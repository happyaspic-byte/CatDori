package maintenance

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// All endpoints are served in memory. Tests never contact GitHub or a CDN.
type updateTransport func(*http.Request) (*http.Response, error)

func (rt updateTransport) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

type releaseSimulation struct {
	version          string
	meta             updateRelease
	manifest, binary []byte
	chunked          bool
}

func newReleaseSimulation(binary []byte, version string) *releaseSimulation {
	r := &releaseSimulation{binary: binary, version: version}
	r.meta.Tag = version
	if version == "latest" {
		r.meta.Tag = "v1.2.3"
	}
	r.meta.Prerelease = strings.Contains(r.meta.Tag, "-rc.")
	r.manifest = []byte(updateSum(binary) + "  " + releaseName() + "\n")
	r.meta.Assets = []updateAsset{
		{Name: releaseName(), State: "uploaded", Size: int64(len(binary)), Digest: "sha256:" + updateSum(binary)},
		{Name: "SHA256SUMS", State: "uploaded", Size: int64(len(r.manifest)), Digest: "sha256:" + updateSum(r.manifest)},
	}
	return r
}

func (s *releaseSimulation) client(t *testing.T) *http.Client {
	t.Helper()
	const repo = "happyaspic-byte/CatDori"
	info := "https://api.github.com/repos/" + repo + "/releases/"
	if s.version == "latest" {
		info += "latest"
	} else {
		info += "tags/" + s.version
	}
	base := "https://github.com/" + repo + "/releases/download/" + s.meta.Tag + "/"
	const cdn = "https://release-assets.githubusercontent.com/a/file?signature=test"
	return releaseClient(updateTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.Header.Get("Accept-Encoding") != "identity" || req.Header.Get("Authorization") != "" {
			t.Fatal("unexpected release request headers")
		}
		var data []byte
		switch req.URL.String() {
		case info:
			data, _ = json.Marshal(s.meta)
		case base + "SHA256SUMS":
			data = s.manifest
		case base + releaseName():
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {cdn}}, Body: http.NoBody}, nil
		case cdn:
			data = s.binary
		default:
			t.Fatalf("unexpected request %s", req.URL)
		}
		size := int64(len(data))
		if s.chunked {
			size = -1
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: size}, nil
	}))
}

func TestUpdateReleasePolicy(t *testing.T) {
	for _, version := range []string{"1.0.1", "v1.2", "v0.01.1", "v1.0.0-rc", "v1.0.0-beta.1", "v1.0.0/../../", "v1.0.0\n", "https://example.invalid", "v" + strings.Repeat("1", 100) + ".1.1"} {
		if validRelease(version) {
			t.Errorf("accepted invalid release %q", version)
		}
	}
	for _, version := range []string{"v1.0.0-rc.1", "v0.2.0", "v10.20.22"} {
		if !validRelease(version) {
			t.Errorf("rejected release %q", version)
		}
	}
	for name, change := range map[string]func(*releaseSimulation){
		"draft":                func(s *releaseSimulation) { s.meta.Draft = true },
		"latest prerelease":    func(s *releaseSimulation) { s.meta.Prerelease = true },
		"latest rc":            func(s *releaseSimulation) { s.meta.Tag += "-rc.1" },
		"mismatched pin":       func(s *releaseSimulation) { s.version = "v2.3.4" },
		"invalid returned tag": func(s *releaseSimulation) { s.meta.Tag = "../test" },
		"missing target":       func(s *releaseSimulation) { s.meta.Assets[0].Name = "other" },
		"missing manifest":     func(s *releaseSimulation) { s.meta.Assets = s.meta.Assets[:1] },
		"duplicate asset":      func(s *releaseSimulation) { s.meta.Assets = append(s.meta.Assets, s.meta.Assets[0]) },
		"unavailable":          func(s *releaseSimulation) { s.meta.Assets[0].State = "pending" },
		"missing digest":       func(s *releaseSimulation) { s.meta.Assets[0].Digest = "" },
		"wrong algorithm":      func(s *releaseSimulation) { s.meta.Assets[1].Digest = "sha512:" + updateSum(s.manifest) },
		"oversized":            func(s *releaseSimulation) { s.meta.Assets[0].Size = updateLimit + 1 },
		"length mismatch":      func(s *releaseSimulation) { s.meta.Assets[0].Size++ },
		"invalid manifest":     func(s *releaseSimulation) { s.manifest[0] = 'g' },
		"metadata mismatch":    func(s *releaseSimulation) { s.meta.Assets[0].Digest = "sha256:" + updateSum(nil) },
		"bad checksums": func(s *releaseSimulation) {
			s.manifest[0] = 'g'
			s.meta.Assets[1].Digest = "sha256:" + updateSum(s.manifest)
		},
		"truncated manifest": func(s *releaseSimulation) { s.manifest = s.manifest[1:]; s.chunked = true },
	} {
		t.Run(name, func(t *testing.T) {
			sim := newReleaseSimulation([]byte("data"), "latest")
			change(sim)
			src, err := fetchRelease(t.Context(), sim.client(t), sim.version, "")
			if err == nil {
				src.Close()
				t.Fatal("invalid release accepted")
			}
		})
	}
	sim := newReleaseSimulation([]byte("data"), "latest")
	if _, err := fetchRelease(t.Context(), sim.client(t), sim.version, updateSum(nil)); err == nil {
		t.Fatal("operator digest mismatch ignored")
	}
}

func TestUpdateRedirectPolicy(t *testing.T) {
	for _, destination := range []string{"http://github.com/a", "https://github.com:8443/a", "https://github.com.example.com/a", "https://untrusted@github.com/a", "https://api.github.com/a"} {
		calls := 0
		c := releaseClient(updateTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {destination + "?sensitive=1"}}, Body: http.NoBody}, nil
		}))
		_, err := updateGET(t.Context(), c, "https://github.com/x", 0)
		if err == nil || calls != 1 || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("unsafe redirect %q (%d requests, %v)", destination, calls, err)
		}
	}
}

func TestUpdateManifest(t *testing.T) {
	sum := updateSum([]byte("content"))
	line := sum + "  catdori-linux-arm64\n"
	target := releaseName()
	for _, separator := range []string{"  ", " *"} {
		got, err := releaseChecksum([]byte(sum+separator+target+"\r\n"), target)
		if err != nil || got != sum {
			t.Fatalf("checksum: %v %s", err, got)
		}
	}
	for _, data := range []string{"", line + line, line + sum + "  ../x\n", line + sum + "  bad\\name\n", sum + "  other\n", sum + " x\n", "not valid\n"} {
		if _, err := releaseChecksum([]byte(data), "catdori-linux-arm64"); err == nil {
			t.Fatalf("invalid manifest accepted: %q", data)
		}
	}
}

func TestUpdateMetadataBound(t *testing.T) {
	for _, status := range []int{200, 404, 429, 500} {
		client := releaseClient(updateTransport(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", updateMetadataLimit+1))), ContentLength: -1}, nil
		}))
		if _, err := updateMetadata(t.Context(), client, "https://api.github.com/test", 0); err == nil {
			t.Errorf("unexpected metadata success with status %d", status)
		}
	}
}
