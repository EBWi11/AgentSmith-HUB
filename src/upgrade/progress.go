package upgrade

import (
	"context"
	"encoding/json"
	"time"
)

type transfer struct {
	Downloaded int64 `json:"downloaded"`
	Total      int64 `json:"total"`
}

type progress struct {
	transfer
	Verified int  `json:"verified"`
	Syncing  bool `json:"syncing"`
}

// The meter observes the same stream as SHA-256. Only publish at the
// boundaries and once per second in between, independently of chunk size.
type downloadMeter struct {
	transfer
	last   time.Time
	report func(transfer)
}

func (m *downloadMeter) publish() {
	if m.report != nil {
		m.report(m.transfer)
	}
	m.last = time.Now()
}

func (m *downloadMeter) Write(p []byte) (int, error) {
	m.Downloaded += int64(len(p))
	if time.Since(m.last) >= time.Second {
		m.publish()
	}
	return len(p), nil
}

// Keep telemetry separate from the job and acknowledgements. A missed
// update cannot advance or abort a rollout, even in a mixed-version cluster.
func (j Job) downloadKey(id string) string { return "hub:upgrade:download:" + j.ID + ":" + id }

func (m *Manager) reporter(ctx context.Context, j *Job) func(transfer) {
	key := j.downloadKey(m.Self.ID)
	return func(t transfer) {
		ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		data, _ := json.Marshal(t)
		_ = m.db.Set(ctx, key, data, 10*time.Minute).Err()
	}
}

func (m *Manager) progress(ctx context.Context, j *Job) *progress {
	if j.Index >= 0 {
		// A new process may already be serving its API while the leader
		// still waits for the followers to catch up.
		ack, _ := m.db.Get(ctx, j.ack(j.node())).Result()
		return &progress{Verified: len(j.Nodes), Syncing: ack == "ok"}
	}
	keys := make([]string, 0, len(j.Nodes)*2)
	for _, n := range j.Nodes {
		keys = append(keys, j.downloadKey(n.ID), j.ack(n.ID))
	}
	values, err := m.db.MGet(ctx, keys...).Result()
	if err != nil {
		return nil
	}
	var p progress
	known := true
	for i := 0; i < len(values); i += 2 {
		if values[i+1] == "ok" {
			p.Verified++
		}
		var t transfer
		raw, _ := values[i].(string)
		if json.Unmarshal([]byte(raw), &t) != nil || t.Downloaded < 0 || t.Downloaded > maxArchive || t.Total > maxArchive {
			known = false
			continue
		}
		p.Downloaded += t.Downloaded
		p.Total += t.Total
		known = known && t.Total > 0 && t.Downloaded <= t.Total
	}
	// A partial denominator would overstate progress or jump backwards.
	if !known {
		p.Total = 0
	}
	return &p
}
