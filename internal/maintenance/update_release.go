package maintenance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	updateRepo          = "happyaspic-byte/CatDori"
	updateMetadataLimit = 1 << 20
)

var releaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.(0|[1-9][0-9]*))?$`)

type updateAsset struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

type updateRelease struct {
	Tag        string        `json:"tag_name"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []updateAsset `json:"assets"`
}

func validRelease(tag string) bool {
	return len(tag) <= 64 && releaseTag.MatchString(tag)
}

func releaseName() string {
	name := "catdori-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func prepareUpdate(ctx context.Context, executable, version, sourceFile, digest string, client *http.Client) (*PreparedUpdate, error) {
	if version == "" {
		version = "latest"
	}
	if sourceFile != "" && version != "latest" {
		return nil, errors.New("choose either a local file or a release")
	}
	if sourceFile != "" && digest == "" || digest != "" && !validDigest(digest) {
		return nil, errors.New("provide a 64-character SHA-256 digest")
	}
	if version != "latest" && !validRelease(version) {
		return nil, errors.New("expected latest, vX.Y.Z or vX.Y.Z-rc.N")
	}
	return prepareCLI(ctx, executable, func() (updateSource, error) {
		if sourceFile != "" {
			return localUpdate(sourceFile, digest)
		}
		return fetchRelease(ctx, client, version, digest)
	})
}

func releaseClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport, Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) < 5 && req.URL.Scheme == "https" && req.URL.User == nil &&
				via[0].URL.Host != "api.github.com" {
				switch req.URL.Host {
				case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
					return nil
				}
			}
			return errors.New("unexpected release redirect")
		},
	}
}

func updateGET(ctx context.Context, client *http.Client, url string, size int64) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CatDori-updater")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Do not include signed redirect query parameters in CLI output.
		return nil, errors.New("release HTTPS request failed")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("release endpoint returned HTTP %d", resp.StatusCode)
	}
	if size > 0 && resp.ContentLength >= 0 && resp.ContentLength != size {
		resp.Body.Close()
		return nil, errors.New("release asset length mismatch")
	}
	return resp.Body, nil
}

func updateMetadata(ctx context.Context, client *http.Client, url string, size int64) ([]byte, error) {
	body, err := updateGET(ctx, client, url, size)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, updateMetadataLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > updateMetadataLimit || size > 0 && int64(len(b)) != size {
		return nil, errors.New("release metadata length mismatch")
	}
	return b, nil
}

func (r updateRelease) asset(name string, limit int64) (updateAsset, error) {
	var selected updateAsset
	for _, a := range r.Assets {
		if a.Name != name {
			continue
		}
		digest, found := strings.CutPrefix(a.Digest, "sha256:")
		if selected.Name != "" || a.State != "uploaded" || a.Size <= 0 || a.Size > limit || !found || !validDigest(digest) {
			return updateAsset{}, fmt.Errorf("duplicate or invalid release asset %s", name)
		}
		selected = a
		selected.Digest = strings.ToLower(digest)
	}
	if selected.Name == "" {
		return updateAsset{}, fmt.Errorf("missing release asset %s", name)
	}
	return selected, nil
}

// Accept GNU text and binary checksum records with bare filenames.
func releaseChecksum(b []byte, target string) (string, error) {
	seen := make(map[string]string)
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		if len(line) < 67 || !validDigest(line[:64]) || line[64:66] != "  " && line[64:66] != " *" {
			return "", errors.New("invalid SHA256SUMS format")
		}
		name := line[66:]
		if filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, "\\/\x00\t\r ") || seen[name] != "" {
			return "", errors.New("duplicate or invalid SHA256SUMS entry")
		}
		seen[name] = strings.ToLower(line[:64])
	}
	if seen[target] == "" {
		return "", errors.New("missing target from SHA256SUMS")
	}
	return seen[target], nil
}

func fetchRelease(ctx context.Context, client *http.Client, version, pin string) (updateSource, error) {
	endpoint := "https://api.github.com/repos/" + updateRepo + "/releases/"
	if version == "latest" {
		endpoint += "latest"
	} else {
		endpoint += "tags/" + version
	}
	b, err := updateMetadata(ctx, client, endpoint, 0)
	if err != nil {
		return updateSource{}, err
	}
	var r updateRelease
	if json.Unmarshal(b, &r) != nil || r.Draft || !validRelease(r.Tag) ||
		(version == "latest" && (r.Prerelease || strings.Contains(r.Tag, "-rc."))) ||
		(version != "latest" && r.Tag != version) {
		return updateSource{}, errors.New("invalid release metadata or unexpected tag")
	}
	target, err := r.asset(releaseName(), updateLimit)
	if err != nil {
		return updateSource{}, err
	}
	if pin != "" && !strings.EqualFold(pin, target.Digest) {
		return updateSource{}, errors.New("release SHA-256 differs from operator pin")
	}
	manifest, err := r.asset("SHA256SUMS", updateMetadataLimit)
	if err != nil {
		return updateSource{}, err
	}
	// Construct the download URL from fixed names, never from metadata URLs.
	base := "https://github.com/" + updateRepo + "/releases/download/" + r.Tag + "/"
	b, err = updateMetadata(ctx, client, base+manifest.Name, manifest.Size)
	if err != nil {
		return updateSource{}, err
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != manifest.Digest {
		return updateSource{}, errors.New("SHA256SUMS digest mismatch")
	}
	digest, err := releaseChecksum(b, target.Name)
	if err != nil {
		return updateSource{}, err
	}
	if digest != target.Digest {
		return updateSource{}, errors.New("release metadata and SHA256SUMS disagree")
	}
	body, err := updateGET(ctx, client, base+target.Name, target.Size)
	if err != nil {
		return updateSource{}, err
	}
	return updateSource{body, target.Size, digest}, nil
}
