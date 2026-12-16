// Package upgrade installs only versioned AgentSmith-HUB GitHub releases.
package upgrade

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

const (
	repo        = "EBWi11/AgentSmith-HUB"
	latestURL   = "https://api.github.com/repos/" + repo + "/releases/latest"
	binary      = "agentsmith-hub"
	maxArchive  = 512 << 20
	maxChecksum = 1024
)

var files = []string{"web", "lib/librure.so", "VERSION", binary}

// The release workflow publishes these separately. Wait for both architectures
// so a mixed cluster can prepare the same release on every node.
var requiredAssets = []string{
	binary + "-amd64.tar.gz", binary + "-amd64.tar.gz.sha256",
	binary + "-arm64.tar.gz", binary + "-arm64.tar.gz.sha256",
}

var errReleasePending = errors.New("release packages are not ready yet")

type asset struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}
type release struct {
	Tag        string  `json:"tag_name"`
	Assets     []asset `json:"assets"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
}

func (r release) assetURL(name string) string {
	return "https://github.com/" + repo + "/releases/download/" + r.Tag + "/" + name
}

func (r release) uploaded(name string) (asset, error) {
	for _, a := range r.Assets {
		if a.Name != name || a.State != "uploaded" || a.Size <= 0 {
			continue
		}
		if a.Size > maxArchive || (strings.HasSuffix(name, ".sha256") && a.Size > maxChecksum) {
			return asset{}, fmt.Errorf("invalid size for %s", name)
		}
		return a, nil
	}
	return asset{}, errReleasePending
}

type source struct {
	client  *http.Client
	changes changeCache
	mu      sync.Mutex
	cached  release
	err     error
	expires time.Time
}

func github() *source {
	return &source{client: &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		host := req.URL.Hostname()
		if len(via) > 5 || req.URL.Scheme != "https" || (host != "github.com" && !strings.HasSuffix(host, ".githubusercontent.com")) {
			return errors.New("unexpected release redirect")
		}
		return nil
	}}}
}

var rateLimited = errors.New("GitHub API rate limited")

// The public latest-release redirect works even when a shared egress IP
// exhausts the unauthenticated API quota. Only trust this repository's tag.
func (s *source) latestRedirect(ctx context.Context) (release, error) {
	const base = "https://github.com/" + repo + "/releases/"
	client := *s.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, base+"latest", nil)
	res, err := client.Do(req)
	if err != nil {
		return release{}, rateLimited
	}
	defer res.Body.Close()
	tag, ok := strings.CutPrefix(res.Header.Get("Location"), base+"tag/")
	if res.StatusCode != http.StatusFound || !ok || !isRelease(tag) {
		return release{}, rateLimited
	}
	// A tag redirect alone says nothing about the upload. Probe the files
	// concurrently within the same discovery timeout, without downloading them.
	r := release{Tag: tag, Assets: make([]asset, len(requiredAssets))}
	var wg sync.WaitGroup
	errs := make([]error, len(requiredAssets))
	for i, name := range requiredAssets {
		wg.Go(func() {
			resp, err := s.request(ctx, http.MethodHead, r.assetURL(name))
			if err != nil {
				errs[i] = err
				return
			}
			resp.Body.Close()
			r.Assets[i] = asset{Name: name, State: "uploaded", Size: resp.ContentLength}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return release{}, err
		}
	}
	return r, nil
}

func (s *source) request(ctx context.Context, method, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "AgentSmith-HUB")
	res, err := s.client.Do(req)
	if err != nil {
		// Do not record signed CDN URLs or proxy credentials.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("GitHub connection failed")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		if url == latestURL && (res.StatusCode == 403 || res.StatusCode == 429) {
			return nil, rateLimited
		}
		if method == http.MethodHead && res.StatusCode == http.StatusNotFound {
			return nil, errReleasePending
		}
		return nil, fmt.Errorf("GitHub returned HTTP %d", res.StatusCode)
	}
	return res, nil
}

func isRelease(v string) bool {
	return semver.IsValid(v) && v == semver.Canonical(v) && !strings.HasSuffix(v, "-dev")
}

func (s *source) latest(ctx context.Context, fresh bool) (release, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !fresh && time.Now().Before(s.expires) {
		return s.cached, s.err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := s.request(ctx, http.MethodGet, latestURL)
	var r release
	if errors.Is(err, rateLimited) {
		r, err = s.latestRedirect(ctx)
	} else if err == nil {
		defer res.Body.Close()
		if json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&r) != nil || !isRelease(r.Tag) || r.Draft || r.Prerelease {
			err = errors.New("invalid GitHub release")
		}
	}
	if err == nil {
		for _, name := range requiredAssets {
			if _, err = r.uploaded(name); err != nil {
				break
			}
		}
	}
	ttl := 15 * time.Minute
	if err != nil {
		ttl = time.Minute
		r = release{}
	}
	s.cached, s.err, s.expires = r, err, time.Now().Add(ttl)
	return r, err
}

func (s *source) download(ctx context.Context, r release, dest *os.File, report func(transfer)) error {
	name := binary + "-" + runtime.GOARCH + ".tar.gz"
	archive, err := r.uploaded(name)
	if err != nil {
		return err
	}
	url := r.assetURL(name)
	res, err := s.request(ctx, http.MethodGet, url+".sha256")
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxChecksum+1))
	res.Body.Close()
	fields := strings.Fields(string(b))
	if err != nil || len(b) > maxChecksum || len(fields) != 2 || len(fields[0]) != 64 || fields[1] != name {
		return errors.New("invalid checksum file")
	}
	res, err = s.request(ctx, http.MethodGet, url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.ContentLength > 0 && archive.Size != res.ContentLength {
		return errors.New("unexpected release size")
	}
	hash := sha256.New()
	meter := &downloadMeter{report: report, transfer: transfer{Total: archive.Size}}
	meter.publish()
	n, err := io.Copy(io.MultiWriter(dest, hash, meter), io.LimitReader(res.Body, maxArchive+1))
	if err != nil {
		return err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if n != archive.Size || digest != fields[0] || (archive.Digest != "" && archive.Digest != "sha256:"+digest) {
		return errors.New("release size or SHA-256 mismatch")
	}
	meter.Total = n
	meter.publish()
	return dest.Sync()
}

// Extract into a private directory on the installation filesystem. Never unpack
// config, scripts or links from the archive over a running installation.
func extract(src io.Reader, dir string) error {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gz.Close()
	limit := &io.LimitedReader{R: gz, N: 1 << 30}
	tr := tar.NewReader(limit)
	for i := 0; ; i++ {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		rel, ok := strings.CutPrefix(name, binary+"/")
		if i > 20000 || path.Clean(name) != name || (!ok && name != binary) || strings.Contains(name, "\\") {
			return errors.New("invalid archive path")
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return errors.New("unexpected archive entry")
		}
		if rel != binary && rel != "VERSION" && rel != "lib/librure.so" && !strings.HasPrefix(rel, "web/") {
			continue
		}
		target := filepath.Join(dir, rel)
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if rel == binary {
			mode = 0755
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return errors.Join(err, closeErr)
		}
	}
	if _, err = io.Copy(io.Discard, limit); err != nil {
		return err
	}
	if limit.N <= 0 {
		return errors.New("expanded release exceeds 1 GiB")
	}
	for _, file := range []string{binary, "lib/librure.so", "web/index.html", "VERSION"} {
		info, err := os.Lstat(filepath.Join(dir, file))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("missing or invalid %s", file)
		}
	}
	return nil
}

func installedVersion(root string) string {
	f, err := os.Open(filepath.Join(root, "VERSION"))
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 256))
	return strings.TrimSpace(string(b))
}

func (s *source) prepare(ctx context.Context, root string, r release, report func(transfer)) (string, error) {
	dir, err := os.MkdirTemp(root, ".hub-upgrade-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	archive := filepath.Join(dir, "package.tar.gz")
	f, err := os.OpenFile(archive, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// Keep the archive only as an open local file. Unlink before streaming so
	// even termination during download cannot leave an installer behind.
	if err = os.Remove(archive); err != nil {
		return "", fmt.Errorf("unlink temporary installer: %w", err)
	}
	if err = s.download(ctx, r, f, report); err != nil {
		return "", err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return "", err
	}
	if err = extract(f, dir); err != nil {
		return "", err
	}
	if installedVersion(dir) != r.Tag {
		return "", errors.New("archive VERSION does not match release tag")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, binary), "-version")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Join(dir, "lib"))
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != r.Tag {
		return "", errors.New("candidate failed -version check")
	}
	keep = true
	return dir, nil
}
