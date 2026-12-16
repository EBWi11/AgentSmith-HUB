package upgrade

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

type Commit struct {
	SHA   string `json:"sha"`
	Title string `json:"title"`
}

type Changes struct {
	Base    string   `json:"base"`
	Target  string   `json:"target"`
	Commits []Commit `json:"commits"`
}

type changeCache struct {
	mu      sync.Mutex
	last    Changes
	expires time.Time
}

// Changes runs separately from polling and installation. During a rollout use
// the original node versions even after individual followers have restarted.
func (m *Manager) Changes(ctx context.Context, scope string) (Changes, error) {
	j, err := m.job(ctx)
	if err != nil {
		return Changes{}, err
	}
	var target string
	var nodes []Node
	if j != nil && j.Status == "running" {
		target, nodes = j.Target, j.Nodes
	} else {
		r, err := m.src.latest(ctx, false)
		if err != nil {
			return Changes{}, err
		}
		target = r.Tag
		if scope == "leader" {
			nodes = []Node{m.Self}
		} else {
			nodes = m.nodes()
		}
	}
	base := target
	for _, n := range nodes {
		if isRelease(n.Version) && semver.Compare(n.Version, base) < 0 {
			base = n.Version
		}
	}
	if base == target {
		return Changes{}, nil
	}
	cache := &m.src.changes
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.last.Base == base && cache.last.Target == target && time.Now().Before(cache.expires) {
		return cache.last, nil
	}
	changes := Changes{Base: base, Target: target, Commits: m.src.compare(ctx, base, target)}
	ttl := 15 * time.Minute
	if changes.Commits == nil {
		// Keep the comparison link usable when GitHub is rate limited.
		ttl = time.Minute
	}
	cache.last, cache.expires = changes, time.Now().Add(ttl)
	return changes, nil
}

type comparePage struct {
	Total   int `json:"total_commits"`
	Commits []struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	} `json:"commits"`
}

func (s *source) compare(ctx context.Context, base, target string) []Commit {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	url := "https://api.github.com/repos/" + repo + "/compare/" + base + "..." + target
	// Compare the endpoints directly, including commits from all skipped tags.
	// GitHub returns paged comparisons oldest first. Never cache a partial range.
	commits := make([]Commit, 0)
	seen := make(map[string]bool)
	total := -1
	for page := 1; ; page++ {
		res, err := s.request(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", url, page))
		if err != nil {
			return nil
		}
		data := comparePage{Total: -1}
		err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&data)
		res.Body.Close()
		if err != nil || data.Total < 0 || data.Commits == nil {
			return nil
		}
		if page == 1 {
			total = data.Total
		}
		if data.Total != total || len(data.Commits) != min(100, total-len(commits)) {
			return nil
		}
		for _, c := range data.Commits {
			if len(c.SHA) != 40 || seen[c.SHA] {
				return nil
			}
			if _, err := hex.DecodeString(c.SHA); err != nil {
				return nil
			}
			seen[c.SHA] = true
			title, _, _ := strings.Cut(strings.TrimSpace(c.Commit.Message), "\n")
			if title == "" {
				title = "(no subject)"
			}
			commits = append(commits, Commit{SHA: c.SHA, Title: strings.TrimSpace(title)})
		}
		if len(commits) == total {
			slices.Reverse(commits)
			return commits
		}
	}
}
