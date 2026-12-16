package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"AgentSmith-HUB/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

const oldTag = "v0.1.9-beta.9"
const newTag = "v0.1.9-beta.10"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func layout(t *testing.T, dir, version string) {
	for name, data := range map[string]string{"VERSION": version, "web/index.html": version, binary: "#!/bin/sh\necho " + version + "\n", "lib/librure.so": version, "config/config.yaml": "keep", "web/config.json": "runtime"} {
		file := filepath.Join(dir, name)
		must(t, os.MkdirAll(filepath.Dir(file), 0755))
		must(t, os.WriteFile(file, []byte(data), 0755))
	}
}

func tarball(t *testing.T, version, extra string) []byte {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	w := tar.NewWriter(z)
	contents := map[string]string{"VERSION": version, "lib/librure.so": "lib", "web/index.html": "new", "config/config.yaml": "should not replace", binary: "#!/bin/sh\necho " + newTag + "\n"}
	if extra != "" {
		contents[extra] = "x"
	}
	for name, body := range contents {
		h := &tar.Header{Name: binary + "/" + name, Size: int64(len(body)), Mode: 0644, Typeflag: tar.TypeReg}
		if name == "web/link" {
			h.Typeflag = tar.TypeSymlink
			h.Linkname = "../external"
			h.Size = 0
			body = ""
		}
		must(t, w.WriteHeader(h))
		_, err := io.WriteString(w, body)
		must(t, err)
	}
	must(t, w.Close())
	must(t, z.Close())
	return buf.Bytes()
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeRelease(t *testing.T, tag, extra string) *source {
	data := tarball(t, tag, extra)
	name := binary + "-" + runtime.GOARCH + ".tar.gz"
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	metadata, err := json.Marshal(release{Tag: newTag, Assets: []asset{{Name: name, Size: int64(len(data)), Digest: "sha256:" + sum}, {Name: name + ".sha256"}}})
	must(t, err)
	if extra == "bad checksum" {
		sum = strings.Repeat("0", 64)
	}
	s := github()
	s.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var result []byte
		switch {
		case req.URL.String() == latestURL:
			result = metadata
		case strings.HasSuffix(req.URL.Path, "/"+newTag+"/"+name):
			result = data
		case strings.HasSuffix(req.URL.Path, "/"+newTag+"/"+name+".sha256"):
			result = []byte(sum + "  " + name + "\n")
		default:
			return nil, errors.New("unknown destination")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(result))}, nil
	})
	return s
}

func TestRejectInvalidReleases(t *testing.T) {
	for _, v := range []string{"dev", "v1.2", "v1.2.3-dev", "v1.2.3/../../x", "v0.1.9-beta.01"} {
		if isRelease(v) {
			t.Fatal(v)
		}
	}
	for _, bad := range []string{"bad checksum", "../escape", "web/../../outside", "web/link", "wrong version"} {
		t.Run(bad, func(t *testing.T) {
			tag := newTag
			if bad == "wrong version" {
				tag = oldTag
			}
			s := fakeRelease(t, tag, bad)
			r, err := s.latest(t.Context(), false)
			must(t, err)
			root := t.TempDir()
			if _, err = s.prepare(t.Context(), root, r, nil); err == nil {
				t.Fatal("accepted invalid release")
			}
			list, err := os.ReadDir(root)
			must(t, err)
			if len(list) != 0 {
				t.Fatal("residual files", list)
			}
		})
	}
}

func testCluster(t *testing.T) (*Manager, *Manager) {
	common.SetClusterState(true, "L")
	t.Cleanup(func() { common.SetClusterState(false, "") })
	s := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: s.Addr()})
	t.Cleanup(func() { db.Close() })
	node := func(id string) *Manager {
		root := t.TempDir()
		layout(t, root, oldTag)
		return &Manager{Self: Node{ID: id, Version: oldTag, Leader: id == "L"}, db: db, root: root, src: fakeRelease(t, newTag, ""), Restart: make(chan Installation, 1)}
	}
	l, f := node("L"), node("F")
	l.Peers = func() []Node { return []Node{f.Self} }
	return l, f
}

func TestRollingUpgrade(t *testing.T) {
	l, f := testCluster(t)
	ctx := t.Context()
	status, err := l.Status(ctx, false)
	must(t, err)
	if !status.Available {
		t.Fatal("beta.10 should follow beta.9")
	}
	if _, err = f.Start(ctx, newTag, "leader", []string{"F"}); err == nil {
		t.Fatal("follower accepted write")
	}
	if _, err = l.Start(ctx, newTag, "cluster", []string{"L"}); err == nil {
		t.Fatal("accepted changed membership")
	}
	if _, err = l.Start(ctx, oldTag, "leader", []string{"L"}); err == nil {
		t.Fatal("accepted stale release")
	}
	_, err = l.Start(ctx, newTag, "cluster", []string{"F", "L"})
	must(t, err)
	if _, err = l.Start(ctx, newTag, "leader", []string{"L"}); err == nil {
		t.Fatal("accepted parallel upgrade")
	}
	must(t, l.tick(ctx))
	j, err := l.job(ctx)
	must(t, err)
	if l.stage == "" || exists(filepath.Join(l.stage, "package.tar.gz")) {
		t.Fatal("archive retained after preparation")
	}
	if j.Index != -1 {
		t.Fatal("must wait for all downloads")
	}
	status, err = l.Status(ctx, false)
	must(t, err)
	if p := status.Progress; p == nil || p.Total != 0 || p.Downloaded == 0 || p.Verified != 1 {
		t.Fatalf("absent follower size must not imply 100%%: %+v", p)
	}
	must(t, f.tick(ctx))
	status, err = l.Status(ctx, false)
	must(t, err)
	if p := status.Progress; p == nil || p.Total == 0 || p.Total != p.Downloaded || p.Verified != 2 {
		t.Fatalf("incomplete download counters: %+v", p)
	}
	must(t, l.tick(ctx))
	restart := func(m *Manager) {
		t.Helper()
		if !errors.Is(m.tick(ctx), context.Canceled) {
			t.Fatal("expected restart", m.Self.ID)
		}
		p := <-m.Restart
		must(t, p.swap())
		b, err := os.ReadFile(filepath.Join(p.Root, "config/config.yaml"))
		must(t, err)
		runtimeConfig, readErr := os.ReadFile(filepath.Join(p.Root, "web/config.json"))
		if string(b) != "keep" || readErr != nil || string(runtimeConfig) != "runtime" {
			t.Fatal("config overwritten")
		}
		m.Self.Version = installedVersion(m.root)
		m.prepared = ""
		must(t, m.tick(ctx))
	}
	restart(f)
	f.Self.Block = "Waiting for configuration sync"
	must(t, l.tick(ctx))
	j, err = l.job(ctx)
	must(t, err)
	if j.Index != 0 {
		t.Fatal("advanced before follower synced")
	}
	status, err = l.Status(ctx, false)
	must(t, err)
	if status.Progress == nil || !status.Progress.Syncing || status.Job.Status != "running" {
		t.Fatal("missing post-restart sync state")
	}
	f.Self.Block = ""
	must(t, l.tick(ctx))
	restart(l)
	j, err = l.job(ctx)
	must(t, err)
	if j.Status != "success" || l.Self.Version != newTag || f.Self.Version != newTag {
		t.Fatal(j)
	}
	history, err := l.db.LRange(ctx, "cluster:ops_history", 0, -1).Result()
	must(t, err)
	log, err := os.ReadFile(filepath.Join(l.root, "logs/upgrades.jsonl"))
	must(t, err)
	if len(history) != 4 || !bytes.Contains(log, []byte(history[0])) || !strings.Contains(history[0], j.ID) {
		t.Fatal("missing history", history)
	}
	status, err = l.Status(ctx, false)
	must(t, err)
	if status.Available || status.Progress != nil {
		t.Fatal("already up to date")
	}
}

func TestDownloadUpdatesAreAdvisory(t *testing.T) {
	ctx := t.Context()
	l, f := testCluster(t)
	j, err := l.Start(ctx, newTag, "cluster", []string{"F", "L"})
	must(t, err)
	l.reporter(ctx, j)(transfer{Downloaded: 10, Total: 20})
	f.reporter(ctx, j)(transfer{Downloaded: 5, Total: 80})
	if p := l.progress(ctx, j); p.Downloaded != 15 || p.Total != 100 || p.Verified != 0 {
		t.Fatalf("expected byte-weighted download progress: %+v", p)
	}
	f.reporter(ctx, j)(transfer{Downloaded: 80, Total: 80})
	l.reporter(ctx, j)(transfer{Downloaded: 20, Total: 20})
	must(t, l.advance(ctx, j))
	s, err := l.Status(ctx, false)
	must(t, err)
	if s.Job.Index != -1 || s.Progress.Verified != 0 {
		t.Fatal("download progress must never authorize restarts")
	}
	if l.db.LLen(ctx, "cluster:ops_history").Val() != 1 {
		t.Fatal("byte updates polluted Operations History")
	}
}

func TestFailedPreparationAndRetry(t *testing.T) {
	l, f := testCluster(t)
	ctx := t.Context()
	f.src = fakeRelease(t, newTag, "bad checksum")
	_, err := l.Start(ctx, newTag, "cluster", []string{"F", "L"})
	must(t, err)
	must(t, f.tick(ctx))
	must(t, l.tick(ctx))
	j, err := l.job(ctx)
	must(t, err)
	if j.Status != "failed" || !strings.Contains(j.Message, "SHA-256") || len(l.Restart)+len(f.Restart) != 0 {
		t.Fatal(j)
	}
	_, err = l.Start(ctx, newTag, "leader", []string{"L"})
	must(t, err)
	must(t, l.tick(ctx))
	j, err = l.job(ctx)
	must(t, err)
	if j.Index != 0 || j.node() != "L" {
		t.Fatal(j)
	}
	// Simulate a return to the old executable after failed startup.
	dir := l.stage
	l.discardStage()
	if exists(dir) {
		t.Fatal("discarded release was not removed")
	}
	must(t, l.tick(ctx))
	j, err = l.job(ctx)
	must(t, err)
	if j.Status != "failed" || !strings.Contains(j.Message, "rolled back") {
		t.Fatal(j)
	}
}

func TestPartialSwap(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, ".hub-upgrade-test")
	layout(t, root, oldTag)
	layout(t, stage, newTag)
	p := Installation{Root: root, Stage: stage, Target: newTag, Previous: oldTag}
	must(t, os.MkdirAll(filepath.Join(p.backup(), "VERSION"), 0700))
	if p.swap() == nil {
		t.Fatal("expected failure")
	}
	must(t, os.Remove(filepath.Join(p.backup(), "VERSION")))
	must(t, p.restore())
	for _, f := range []string{"VERSION", "lib/librure.so", "web/index.html"} {
		b, err := os.ReadFile(filepath.Join(root, f))
		must(t, err)
		if string(b) != oldTag {
			t.Fatal(f)
		}
	}
}

func TestGuardMustAcknowledgeStartup(t *testing.T) {
	if err := startGuard(exec.Command("sh", "-c", "exit 127")); err == nil {
		t.Fatal("accepted a watchdog that exited before the handshake")
	}
}

// Execute the real exec/pipe/watchdog handshake in a disposable installation.
// The failing candidate exits before acknowledging startup.
func TestUpgradeProcess(t *testing.T) {
	if root := os.Getenv("HUB_TEST_UPGRADE_DIR"); root != "" {
		ready := Bootstrap()
		if installedVersion(root) == newTag {
			if os.Getenv("HUB_TEST_FAIL") == "true" {
				os.Exit(2)
			}
			ready()
		} else if !exists(filepath.Join(root, "logs/upgrades.jsonl")) {
			p := Installation{Root: root, Stage: filepath.Join(root, ".hub-upgrade-test"), Target: newTag, Previous: oldTag, JobID: "test"}
			must(t, p.swap())
			t.Fatal(p.launchGuard())
		}
		must(t, os.WriteFile(filepath.Join(root, "result"), []byte(installedVersion(root)), 0600))
		return
	}
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			root := t.TempDir()
			exe, err := os.Executable()
			must(t, err)
			content, err := os.ReadFile(exe)
			must(t, err)
			var library []byte
			if runtime.GOOS == "linux" {
				// The watchdog uses the previous release's library path.
				// Both executable fixtures must have a real matching ELF library.
				library, err = os.ReadFile(filepath.Join("../../lib/linux", runtime.GOARCH, "librure.so"))
				must(t, err)
			}
			for dir, version := range map[string]string{root: oldTag, filepath.Join(root, ".hub-upgrade-test"): newTag} {
				layout(t, dir, version)
				must(t, os.WriteFile(filepath.Join(dir, binary), content, 0755))
				if library != nil {
					must(t, os.WriteFile(filepath.Join(dir, "lib/librure.so"), library, 0755))
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, filepath.Join(root, binary), "-test.run=^TestUpgradeProcess$")
			cmd.Env = append(os.Environ(), "HUB_TEST_UPGRADE_DIR="+root, fmt.Sprintf("HUB_TEST_FAIL=%t", fail))
			if library != nil {
				cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH="+filepath.Join(root, "lib"))
			}
			cmd.Dir = root
			cmd.WaitDelay = 10 * time.Second
			out, err := cmd.CombinedOutput()
			want := newTag
			if fail {
				want = oldTag
			}
			b, readErr := os.ReadFile(filepath.Join(root, "result"))
			if readErr != nil || string(b) != want || exists(filepath.Join(root, ".hub-upgrade-test")) || (!fail && err != nil) {
				t.Fatalf("result %q want %s err=%v %v %s", b, want, readErr, err, out)
			}
		})
	}
}

func TestRateLimitedReleaseDiscovery(t *testing.T) {
	for _, location := range []string{"https://github.com/" + repo + "/releases/tag/" + newTag, "https://example.com/tag/" + newTag, "https://github.com/" + repo + "/releases/tag/../bad"} {
		src := fakeRelease(t, newTag, "")
		orig := src.client.Transport
		src.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() == latestURL {
				return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
			}
			if req.Method == "HEAD" {
				return &http.Response{StatusCode: 302, Body: http.NoBody, Header: http.Header{"Location": []string{location}}}, nil
			}
			return orig.RoundTrip(req)
		})
		r, err := src.latest(t.Context(), true)
		if location != "https://github.com/"+repo+"/releases/tag/"+newTag {
			if err == nil {
				t.Fatal("untrusted tag", location)
			}
			continue
		}
		must(t, err)
		if r.Tag != newTag || !r.redirectOnly {
			t.Fatal(r)
		}
		_, err = src.prepare(t.Context(), t.TempDir(), r, nil)
		must(t, err)
	}
}
