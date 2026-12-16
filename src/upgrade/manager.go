package upgrade

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"AgentSmith-HUB/common"
	"AgentSmith-HUB/logger"
	"github.com/redis/go-redis/v9"
	"golang.org/x/mod/semver"
)

const jobKey = "hub:upgrade:job"
const preparePhase = "Verifying downloads"
const installPhase = "Restarting"

var Default *Manager

type Node struct {
	ID              string `json:"id"`
	Version         string `json:"version"`
	Block           string `json:"block,omitempty"`
	Leader          bool   `json:"leader"`
	ShutdownSeconds int64  `json:"shutdown_seconds,omitempty"`
}
type Job struct {
	ID         string `json:"id"`
	Target     string `json:"target"`
	Scope      string `json:"scope"`
	Leader     string `json:"leader"`
	Nodes      []Node `json:"nodes"`
	Index      int    `json:"index"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	Deadline   int64  `json:"deadline"`
	FailedNode string `json:"failed_node,omitempty"`
}
type Status struct {
	Self      Node      `json:"self"`
	Nodes     []Node    `json:"nodes"`
	Latest    string    `json:"latest"`
	Available bool      `json:"available"`
	Pending   bool      `json:"pending,omitempty"`
	Error     string    `json:"error,omitempty"`
	Job       *Job      `json:"job,omitempty"`
	Progress  *progress `json:"progress,omitempty"`
}

type Manager struct {
	transition sync.Mutex
	Self       Node
	Ready      func()
	Peers      func() []Node
	db         *redis.Client
	src        *source
	root       string
	// Only the worker goroutine mutates staging state. Ownership of the directory
	// passes to main via Restart when the coordinator selects this node.
	Restart  chan Installation
	prepared string
	stage    string
	failure  string
}

func New(version string, peers func() []Node) *Manager {
	exe, _ := os.Executable()
	root := filepath.Dir(exe)
	self := Node{ID: common.GetNodeID(), Leader: common.IsCurrentNodeLeader(), Version: version}
	switch {
	case os.Getenv("HUB_DEPLOYMENT") == "image" || exists("/.dockerenv") || exists("/run/.containerenv") || os.Getenv("KUBERNETES_SERVICE_HOST") != "":
		self.Block = "Container deployment. Pull the new image and recreate the container."
	case runtime.GOOS != "linux" || (runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64") || !isRelease(version) || filepath.Base(exe) != binary || installedVersion(root) != version:
		self.Block = "In-place upgrades require an official Linux release installation."
	}
	return &Manager{Self: self, Peers: peers, db: common.GetRedisClient(), src: github(), root: root, Restart: make(chan Installation)}
}
func exists(file string) bool { _, err := os.Stat(file); return err == nil }

func (m *Manager) nodes() []Node {
	var nodes []Node
	if m.Self.Leader {
		nodes = m.Peers()
		slices.SortFunc(nodes, func(a, b Node) int { return strings.Compare(a.ID, b.ID) })
	}
	return append(nodes, m.Self)
}

func (m *Manager) Status(ctx context.Context, fresh bool) (Status, error) {
	j, err := m.job(ctx)
	if err != nil {
		return Status{}, err
	}
	st := Status{Self: m.Self, Nodes: m.nodes(), Job: j}
	if j != nil && j.Status == "running" {
		st.Latest = j.Target
		st.Progress = m.progress(ctx, j)
		return st, nil
	}
	r, err := m.src.latest(ctx, fresh)
	if errors.Is(err, errReleasePending) {
		st.Pending = true
		return st, nil
	}
	if err != nil {
		st.Error = err.Error()
		return st, nil
	}
	st.Latest = r.Tag
	for i, n := range st.Nodes {
		if semver.Compare(n.Version, r.Tag) > 0 && isRelease(n.Version) {
			st.Nodes[i].Block = "Installed version is newer than this release."
		}
		if isRelease(n.Version) && semver.Compare(n.Version, r.Tag) < 0 {
			st.Available = true
		}
	}
	return st, nil
}

// A rollout always covers the whole cluster; there is no per-node or
// leader-only scope. Confirmed node IDs still fence a stale membership view.
func (m *Manager) Start(ctx context.Context, target, scope string, confirmed []string) (*Job, error) {
	if !m.Self.Leader || !common.IsCurrentNodeLeader() {
		return nil, errors.New("leader required")
	}
	if scope != "cluster" {
		return nil, errors.New("only whole-cluster upgrades are supported")
	}
	if !isRelease(target) {
		return nil, errors.New("invalid upgrade target")
	}
	r, err := m.src.latest(ctx, true)
	if err != nil {
		return nil, err
	}
	if r.Tag != target {
		return nil, errors.New("release changed; check again")
	}
	nodes := m.nodes()
	j := &Job{ID: rand.Text(), Leader: m.Self.ID, Target: target, Scope: scope, Status: "running", Message: preparePhase, Index: -1, Deadline: time.Now().Add(7 * time.Minute).Unix()}
	for _, n := range nodes {
		if !isRelease(n.Version) || semver.Compare(n.Version, target) > 0 {
			return nil, fmt.Errorf("unknown or newer version on %s", n.ID)
		}
		if n.Version == target {
			continue
		}
		if n.Block != "" {
			return nil, fmt.Errorf("%s: %s", n.ID, n.Block)
		}
		j.Nodes = append(j.Nodes, n)
	}
	if len(j.Nodes) == 0 {
		return nil, errors.New("already up to date")
	}
	if len(j.Nodes) != len(confirmed) {
		return nil, errors.New("node list changed; check again")
	}
	for i, n := range j.Nodes {
		if n.ID != confirmed[i] {
			return nil, errors.New("node list changed; check again")
		}
	}
	if err = m.save(ctx, nil, j); err != nil {
		return nil, err
	}
	return j, nil
}

func (m *Manager) job(ctx context.Context) (*Job, error) {
	raw, err := m.db.Get(ctx, jobKey).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j Job
	if err = json.Unmarshal(raw, &j); err != nil {
		return nil, err
	}
	if j.ID == "" || len(j.Nodes) == 0 || j.Index < -1 || j.Index >= len(j.Nodes) || !isRelease(j.Target) {
		return nil, errors.New("invalid upgrade state")
	}
	return &j, nil
}

func (j Job) node() string {
	if j.Index < 0 {
		return j.Leader
	}
	return j.Nodes[j.Index].ID
}

// WATCH fences concurrent starts and stale workers. Publish the transition
// and its Operations History entry in the same Redis transaction.
func (m *Manager) save(ctx context.Context, old, next *Job) error {
	m.transition.Lock()
	defer m.transition.Unlock()
	if !common.IsCurrentNodeLeader() {
		return errors.New("leader changed")
	}
	record := common.OperationRecord{Type: "upgrade", Timestamp: time.Now(), ComponentType: "hub", ComponentID: next.Target, Status: next.Status, Details: map[string]any{
		"job_id": next.ID, "scope": next.Scope, "node_id": next.node(), "message": next.Message, "nodes": next.Nodes, "executed_by": m.Self.ID,
	}}
	if next.Status == "failed" {
		if next.FailedNode != "" {
			record.Details["node_id"] = next.FailedNode
		}
		record.Error = next.Message
	}
	raw, _ := json.Marshal(next)
	event, _ := json.Marshal(record)
	return m.db.Watch(ctx, func(tx *redis.Tx) error {
		val, err := tx.Get(ctx, jobKey).Bytes()
		if err != nil && err != redis.Nil {
			return err
		}
		var current Job
		if len(val) > 0 {
			if err = json.Unmarshal(val, &current); err != nil {
				return err
			}
		}
		if old == nil {
			if current.Status == "running" {
				return errors.New("another upgrade is in progress")
			}
		} else if current.ID != old.ID || current.Index != old.Index || current.Status != "running" {
			return errors.New("upgrade changed")
		}
		if err = appendLog(m.root, event); err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.Set(ctx, jobKey, raw, 31*24*time.Hour)
			p.LPush(ctx, "cluster:ops_history", event)
			p.LTrim(ctx, "cluster:ops_history", 0, 9999)
			p.Expire(ctx, "cluster:ops_history", 31*24*time.Hour)
			return nil
		})
		return err
	}, jobKey)
}

func appendLog(root string, event []byte) error {
	dir := filepath.Join(root, "logs")
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "upgrades.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write(append(event, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (m *Manager) discardStage() {
	if m.stage != "" {
		if err := os.RemoveAll(m.stage); err != nil {
			logger.Error("remove staged upgrade", "error", err)
		}
	}
	m.prepared, m.stage, m.failure = "", "", ""
}

func (m *Manager) Run(ctx context.Context) {
	defer m.discardStage()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := m.tick(ctx); errors.Is(err, context.Canceled) {
			return
		} else if err != nil && ctx.Err() == nil {
			logger.Error("upgrade worker", "error", err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (m *Manager) tick(ctx context.Context) error {
	j, err := m.job(ctx)
	if err != nil {
		return err
	}
	if m.prepared != "" && (j == nil || j.Status != "running" || j.ID != m.prepared) {
		m.discardStage()
	}
	if j == nil || j.Status != "running" {
		return nil
	}
	if time.Now().Unix() >= j.Deadline {
		m.discardStage()
		if m.Self.Leader {
			return m.finish(ctx, j, "Upgrade timed out on "+j.node())
		}
		return nil
	}
	if m.Self.Leader && j.Leader != m.Self.ID {
		return m.finish(ctx, j, "Leader changed during upgrade")
	}
	for _, n := range j.Nodes {
		if n.ID == m.Self.ID && (j.Index < 0 || j.node() == n.ID) {
			if err = m.participate(ctx, j, n); err != nil {
				return err
			}
			break
		}
	}
	if m.Self.Leader {
		return m.advance(ctx, j)
	}
	return nil
}

func (j Job) ack(id string) string { return fmt.Sprintf("hub:upgrade:%s:%d:%s", j.ID, j.Index, id) }

func (m *Manager) participate(ctx context.Context, j *Job, n Node) error {
	var failure string
	switch {
	case m.Self.Leader != n.Leader:
		failure = "node role changed"
	case j.Index < 0:
		if m.prepared != j.ID {
			m.prepared = j.ID
			if m.Self.Block != "" || m.Self.Version != n.Version || semver.Compare(m.Self.Version, j.Target) >= 0 {
				m.failure = "node is not eligible for this release"
			} else {
				prep, cancel := context.WithDeadline(ctx, time.Unix(j.Deadline, 0))
				defer cancel()
				r, err := m.src.latest(prep, !m.Self.Leader)
				if err == nil && r.Tag != j.Target {
					err = errors.New("GitHub release changed")
				}
				if err == nil {
					err = checkLayout(m.root, m.Self.Version)
				}
				if err == nil {
					m.stage, err = m.src.prepare(prep, m.root, r, m.reporter(prep, j))
				}
				if err != nil {
					m.failure = err.Error()
				}
			}
		}
		failure = m.failure
	case m.Self.Version == j.Target:
		// Only a fresh process that has bound its API can acknowledge a restart.
	case m.stage == "" || m.prepared != j.ID:
		failure = "previous version still running; restart interrupted or rolled back"
	default:
		plan := Installation{Root: m.root, Stage: m.stage, Target: j.Target, Previous: n.Version, JobID: j.ID}
		select {
		case m.Restart <- plan:
			m.stage = ""
			return context.Canceled
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if failure == "" {
		failure = "ok"
	}
	return m.db.Set(ctx, j.ack(n.ID), failure, 10*time.Minute).Err()
}

func (m *Manager) finish(ctx context.Context, j *Job, failure string) error {
	done := *j
	done.Status, done.Message = "success", "All selected nodes are running "+j.Target
	if failure != "" {
		done.Status, done.Message = "failed", failure
	}
	return m.save(ctx, j, &done)
}

func (m *Manager) advance(ctx context.Context, j *Job) error {
	var keys []string
	for i, n := range j.Nodes {
		if j.Index < 0 || j.Index == i {
			keys = append(keys, j.ack(n.ID))
		}
	}
	replies, err := m.db.MGet(ctx, keys...).Result()
	if err != nil {
		return err
	}
	ready := true
	for i, v := range replies {
		if v == nil {
			ready = false
			continue
		}
		if v != "ok" {
			id := j.node()
			if j.Index < 0 {
				id = j.Nodes[i].ID
			}
			j.FailedNode = id
			return m.finish(ctx, j, fmt.Sprintf("%s: %v", id, v))
		}
	}
	if !ready {
		return nil
	}
	// A follower starts serving before its asynchronous full sync completes.
	// Require a fresh target-version heartbeat and a synchronized instruction
	// cursor before disrupting another node, including after the leader reboots.
	if j.Index >= 0 && j.Scope == "cluster" {
		peers := m.Peers()
		for _, n := range j.Nodes[:j.Index+1] {
			if !n.Leader && !slices.ContainsFunc(peers, func(peer Node) bool {
				return peer.ID == n.ID && peer.Version == j.Target && peer.Block == ""
			}) {
				return nil
			}
		}
	}
	next := *j
	next.Index++
	if next.Index == len(j.Nodes) {
		return m.finish(ctx, j, "")
	}
	next.Message = fmt.Sprintf("%s %s (%d/%d)", installPhase, next.node(), next.Index+1, len(next.Nodes))
	// Reserve startup, watchdog and sync time after this node's drain budget.
	// Older nodes omit it and keep the original four-minute deadline.
	next.Deadline = time.Now().Unix() + max(240, next.Nodes[next.Index].ShutdownSeconds+150)
	return m.save(ctx, j, &next)
}
