package cluster

import (
	"strings"
	"sync"
	"testing"
	"time"

	"AgentSmith-HUB/common"
)

// A stalled worker or a saturated queue must surface as an error. Blocking the
// publisher forever would hang the HTTP request and leak its goroutine.
func TestPublishInstructionTimesOutWhenQueueIsFull(t *testing.T) {
	defer common.SetNodeLeadership(false, "")
	common.SetNodeLeadership(true, "instruction-timeout-test")

	restore := instructionPublishTimeout
	instructionPublishTimeout = 50 * time.Millisecond
	defer func() { instructionPublishTimeout = restore }()

	im := &InstructionManager{queue: make(chan *PendingInstruction)}
	start := time.Now()

	err := im.PublishInstruction("probe", "ruleset", "", "add", nil, nil)

	if err == nil {
		t.Fatal("expected an error when the queue never accepts the instruction")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("publisher blocked for %s, expected the configured timeout", elapsed)
	}
	if !strings.Contains(err.Error(), "queue is full") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPublishInstructionTimesOutWithoutWorker(t *testing.T) {
	defer common.SetNodeLeadership(false, "")
	common.SetNodeLeadership(true, "instruction-timeout-test")

	restore := instructionPublishTimeout
	instructionPublishTimeout = 50 * time.Millisecond
	defer func() { instructionPublishTimeout = restore }()

	im := &InstructionManager{queue: make(chan *PendingInstruction, 1)}
	start := time.Now()

	err := im.PublishInstruction("probe", "ruleset", "", "add", nil, nil)

	if err == nil {
		t.Fatal("expected an error when no worker consumes the queue")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("publisher blocked for %s, expected the configured timeout", elapsed)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("unexpected error: %v", err)
	}
	if lateErr := im.processPending(<-im.queue); lateErr == nil || !strings.Contains(lateErr.Error(), "expired") {
		t.Fatalf("worker attempted to process a canceled instruction: %v", lateErr)
	}
}

func TestPublishInstructionWaitsForClaimedInstruction(t *testing.T) {
	store := newFakeClusterRedis()
	store.install(t)
	common.SetNodeLeadership(true, "instruction-timeout-test")
	t.Cleanup(func() { common.SetNodeLeadership(false, "") })

	restore := instructionPublishTimeout
	instructionPublishTimeout = 250 * time.Millisecond
	t.Cleanup(func() { instructionPublishTimeout = restore })

	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	store.setHook = func(key, _ string, _ int) error {
		if key == "cluster:instruction:1" {
			close(started)
			<-release
		}
		return nil
	}
	im := &InstructionManager{
		baseVersion: "sess", maxInstructions: 100,
		queue: make(chan *PendingInstruction, 1), workerStopped: make(chan struct{}),
	}
	im.startWorker()
	t.Cleanup(func() {
		unblock()
		close(im.queue)
		<-im.workerStopped
	})
	result := make(chan error, 1)
	go func() { result <- im.PublishInstruction("probe", "project", "", "stop", nil, nil) }()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("worker did not claim the instruction: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("instruction did not reach Redis")
	}
	select {
	case err := <-result:
		t.Fatalf("claimed instruction returned before its outcome: %v", err)
	case <-time.After(2 * instructionPublishTimeout):
	}
	unblock()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("publisher did not receive the committed result")
	}
}

func TestPublishInstructionKeepsCommittedResultOnNotificationPanic(t *testing.T) {
	store := newFakeClusterRedis()
	store.install(t)
	common.SetNodeLeadership(true, "instruction-notification-test")
	t.Cleanup(func() { common.SetNodeLeadership(false, "") })
	clusterRedisPublish = func(string, interface{}) error { panic("notification failed") }
	im := &InstructionManager{baseVersion: "sess"}
	pending := &PendingInstruction{ComponentName: "probe", ComponentType: "project", Operation: "stop"}
	if err := im.processPending(pending); err != nil {
		t.Fatalf("committed instruction reported failure: %v", err)
	}
	if version, err := store.get("cluster:leader_version"); err != nil || version != "sess.1" {
		t.Fatalf("leader version = %q, err = %v", version, err)
	}
}

// A panicking instruction must be reported to its publisher so the shared
// worker keeps consuming later instructions.
func TestRecoverInstructionPanicConvertsToError(t *testing.T) {
	var err error

	func() {
		defer recoverInstructionPanic(&err, &PendingInstruction{
			ComponentName: "probe",
			ComponentType: "ruleset",
			Operation:     "add",
		})
		panic("boom")
	}()

	if err == nil {
		t.Fatal("panic was not converted into an error result")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRecoverInstructionPanicIgnoresNormalReturn(t *testing.T) {
	var err error

	func() {
		defer recoverInstructionPanic(&err, &PendingInstruction{})
	}()

	if err != nil {
		t.Fatalf("normal return must not produce an error, got %v", err)
	}
}
