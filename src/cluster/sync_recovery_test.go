package cluster

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"AgentSmith-HUB/common"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
)

func recoveryFixture(t *testing.T) (*SyncListener, *fakeClusterRedis) {
	t.Helper()
	store := newFakeClusterRedis()
	store.install(t)
	resetProjectStateForTest()
	oldHandler := globalProjectCmdHandler
	common.SetNodeLeadership(false, "follower")
	t.Cleanup(func() {
		globalProjectCmdHandler = oldHandler
		common.SetNodeLeadership(false, "")
		resetProjectStateForTest()
	})
	return &SyncListener{nodeID: "follower", baseVersion: "sess", currentVersion: 1, executionFlagTTL: 30}, store
}

func (store *fakeClusterRedis) putInstruction(t *testing.T, v int64, kind, name, op, content string) {
	t.Helper()
	raw, err := json.Marshal(Instruction{Version: v, ComponentName: name, ComponentType: kind, Operation: op, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.set(fmt.Sprintf("cluster:instruction:%d", v), string(raw), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.set("cluster:leader_version", fmt.Sprintf("sess.%d", v), 0); err != nil {
		t.Fatal(err)
	}
}

func TestFollowerCleanupSkipsStoppedAndRetainsFailedProject(t *testing.T) {
	sl, _ := recoveryFixture(t)
	stopped := &project.Project{Id: "offline", Status: common.StatusStopped}
	project.SetProject(stopped.Id, stopped)
	busy := &project.Project{Id: "busy", Status: common.StatusStopping}
	project.SetProject(busy.Id, busy)
	if err := sl.clearAllLocalComponents(); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("real stop failure not reported: %v", err)
	}
	if got, ok := project.GetProject("busy"); !ok || got != busy {
		t.Fatal("lost reference to stopping project")
	}
	busy.Status = common.StatusStopped
	if err := sl.clearAllLocalComponents(); err != nil {
		t.Fatal(err)
	}
	if len(project.GetAllProjects()) != 0 {
		t.Fatal("stopped projects not cleared")
	}
}

func TestFollowerWaitsForCompleteSnapshotBeforeReset(t *testing.T) {
	sl, store := recoveryFixture(t)
	old := &project.Project{Id: "healthy", Status: common.StatusStopped}
	project.SetProject(old.Id, old)
	store.putInstruction(t, 2, "output", "next", "add", testOutputRaw)
	store.set("cluster:leader_version", "next.2", 0)
	for _, target := range []string{"next.0", "next.2"} {
		if err := sl.SyncInstructions(target); err == nil {
			t.Fatal("accepted incomplete snapshot", target)
		}
		if got, _ := project.GetProject(old.Id); got != old || sl.GetCurrentVersion() != "sess.1" {
			t.Fatal("incomplete snapshot discarded live state")
		}
	}
	store.putInstruction(t, 1, "input", "in", "add", testInputRaw)
	sl.retryAt = time.Time{}
	if err := sl.SyncInstructions("next.2"); err == nil {
		t.Fatal("accepted stale session")
	}
	sl.retryAt = time.Time{}
	store.set("cluster:leader_version", "next.2", 0)
	if err := sl.SyncInstructions("next.2"); err != nil {
		t.Fatal(err)
	}
	if _, ok := project.GetProject(old.Id); ok || sl.GetCurrentVersion() != "next.2" {
		t.Fatal("complete snapshot did not replace old session")
	}
	if _, ok := project.GetOutput("next"); !ok {
		t.Fatal("missing output")
	}
	sl.ResetForFullResync()
	store.del("cluster:instruction:1")
	if err := sl.SyncInstructions("next.2"); err == nil {
		t.Fatal("accepted incomplete forced resync")
	}
	if _, ok := project.GetOutput("next"); !ok {
		t.Fatal("forced resync discarded state before reading snapshot")
	}
}

func TestFollowerRetryBackoffAndRecovery(t *testing.T) {
	sl, store := recoveryFixture(t)
	old := &project.Project{Id: "healthy", Status: common.StatusRunning}
	project.SetProject(old.Id, old)
	store.set("cluster:leader_version", "sess.2", 0)
	for _, delay := range []time.Duration{10, 20, 40, 60, 60} {
		sl.retryAt = time.Time{}
		err := sl.SyncInstructions("sess.2")
		if err == nil || !strings.Contains(err.Error(), "missing instructions") || sl.retryDelay != delay*time.Second {
			t.Fatalf("delay=%s, error=%v", sl.retryDelay, err)
		}
		if !errors.Is(sl.SyncInstructions("sess.2"), errSyncBackoff) {
			t.Fatal("duplicate notification retried early")
		}
		if p, _ := project.GetProject(old.Id); p != old || p.GetStatus() != common.StatusRunning || sl.GetCurrentVersion() != "sess.1" {
			t.Fatal("read failure disrupted a running project")
		}
	}
	store.putInstruction(t, 2, "output", "next", "add", testOutputRaw)
	sl.retryAt = time.Time{}
	if err := sl.SyncInstructions("sess.2"); err != nil {
		t.Fatal(err)
	}
	if sl.GetCurrentVersion() != "sess.2" || sl.retryTarget != "" {
		t.Fatal("recovery did not clear retry state")
	}
}

func TestFollowerCorrectedDefinitionUnblocksPartialBatch(t *testing.T) {
	sl, store := recoveryFixture(t)
	store.putInstruction(t, 2, "input", "one", "add", testInputRaw)
	store.putInstruction(t, 3, "output", "bad", "add", "type: [")
	if err := sl.SyncInstructions("sess.3"); err == nil || !strings.Contains(err.Error(), "v3 add output bad") {
		t.Fatalf("missing cause: %v", err)
	}
	one, ok := project.GetInput("one")
	if !ok || sl.GetCurrentVersion() != "sess.1" {
		t.Fatal("failed batch discarded progress or acknowledged")
	}
	store.putInstruction(t, 4, "output", "bad", "update", testOutputRaw)
	if err := sl.SyncInstructions("sess.4"); err != nil {
		t.Fatal(err)
	}
	if got, _ := project.GetInput("one"); got != one {
		t.Fatal("successful input recreated")
	}
	if _, ok := project.GetOutput("bad"); !ok || sl.GetCurrentVersion() != "sess.4" {
		t.Fatal("correction not applied")
	}
}

func TestFollowerRetryNeverReplaysCompletedCommands(t *testing.T) {
	sl, store := recoveryFixture(t)
	handler := &fakeProjectCommandHandler{}
	globalProjectCmdHandler = handler
	project.SetProject("one", &project.Project{Id: "one", Status: common.StatusStopped})
	project.SetProject("two", &project.Project{Id: "two", Status: common.StatusStopped})
	store.putInstruction(t, 2, "project", "one", "start", "")
	store.putInstruction(t, 3, "project", "one", "stop", "")
	store.putInstruction(t, 4, "project", "missing", "start", "")
	store.putInstruction(t, 5, "project", "two", "restart", "")
	for range 2 {
		sl.retryAt = time.Time{}
		if err := sl.SyncInstructions("sess.5"); err == nil || !strings.Contains(err.Error(), "missing project") {
			t.Fatalf("expected failed command: %v", err)
		}
		if sl.GetCurrentVersion() != "sess.1" {
			t.Fatal("wrong cursor")
		}
	}
	store.putInstruction(t, 6, "project", "missing", "delete", "")
	if err := sl.SyncInstructions("sess.6"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(handler.calls, []string{"stop:one", "restart:two"}) {
		t.Fatalf("replayed or lost commands: %v", handler.calls)
	}
	if sl.GetCurrentVersion() != "sess.6" || sl.pendingSync != nil {
		t.Fatal("did not converge")
	}
}

func TestLeaderSnapshotSkipsStaleProjectIntentions(t *testing.T) {
	_, store := recoveryFixture(t)
	common.SetNodeLeadership(true, "leader")
	common.SetRawConfig("project", "live", testProjectRaw)
	clusterProjectIntentions = func() (map[string]bool, error) { return map[string]bool{"live": true, "deleted": true}, nil }
	im := &InstructionManager{baseVersion: "sess"}
	if err := im.InitializeLeaderInstructions(); err != nil {
		t.Fatal(err)
	}
	raw, err := store.get("cluster:instruction:2")
	var command Instruction
	if err != nil || json.Unmarshal([]byte(raw), &command) != nil || command.ComponentName != "live" || command.Operation != "start" || im.GetCurrentVersion() != "sess.2" {
		t.Fatalf("unexpected snapshot %s: %s %v", im.GetCurrentVersion(), raw, err)
	}
}

func TestFollowerRejectsChangedSessionDuringRead(t *testing.T) {
	sl, store := recoveryFixture(t)
	store.putInstruction(t, 2, "output", "stale", "add", testOutputRaw)
	clusterRedisGet = func(key string) (string, error) {
		value, err := store.get(key)
		if key == "cluster:instruction:2" {
			store.set("cluster:leader_version", "other.2", 0)
		}
		return value, err
	}
	if err := sl.SyncInstructions("sess.2"); !errors.Is(err, errSyncBackoff) {
		t.Fatalf("expected stale notification to be dropped: %v", err)
	}
	if _, ok := project.GetOutput("stale"); ok || sl.GetCurrentVersion() != "sess.1" {
		t.Fatal("applied instructions from the wrong session")
	}
}

func TestFollowerFailedReplacementPreservesExistingDefinition(t *testing.T) {
	sl, store := recoveryFixture(t)
	if err := sl.createComponentInstance("output", "existing", testOutputRaw); err != nil {
		t.Fatal(err)
	}
	before, _ := project.GetOutput("existing")
	store.putInstruction(t, 2, "output", "existing", "update", "type: [")
	if err := sl.SyncInstructions("sess.2"); err == nil {
		t.Fatal("invalid replacement accepted")
	}
	if after, _ := project.GetOutput("existing"); after != before || after == nil {
		t.Fatal("failed update removed working output")
	}
	if raw, _ := common.GetRawConfig("output", "existing"); raw != testOutputRaw {
		t.Fatal("failed update changed raw config")
	}
}

func TestFollowerDeleteReplayPreservesRealStopFailure(t *testing.T) {
	sl, store := recoveryFixture(t)
	for _, kind := range []string{"agent", "skill", "plugin"} {
		if err := sl.deleteComponentInstance(kind, "already-removed"); err != nil {
			t.Fatalf("replayed %s delete: %v", kind, err)
		}
	}
	busy := &project.Project{Id: "busy", Status: common.StatusStopping}
	project.SetProject(busy.Id, busy)
	store.putInstruction(t, 2, "project", busy.Id, "delete", "")
	if err := sl.SyncInstructions("sess.2"); err == nil {
		t.Fatal("stop failure was ignored")
	}
	if got, _ := project.GetProject(busy.Id); got != busy || sl.GetCurrentVersion() != "sess.1" {
		t.Fatal("failed stop was acknowledged")
	}
	busy.Status = common.StatusStopped
	sl.retryAt = time.Time{}
	if err := sl.SyncInstructions("sess.2"); err != nil {
		t.Fatal(err)
	}
	if _, ok := project.GetProject(busy.Id); ok || sl.GetCurrentVersion() != "sess.2" {
		t.Fatal("delete did not converge")
	}
}

// Use real start convergence without writing operation history to Redis.
type unrecordedStartHandler struct{ fakeProjectCommandHandler }

func (h *unrecordedStartHandler) ExecuteCommandWithOptions(id, action string, _ bool) error {
	p, _ := project.GetProject(id)
	return p.StartConverged()
}

const legacyUnknownReference = `<root type="DETECTION">
<rule id="review">
<checklist condition="container_privileged">
<check id="wrong" type="EQU" field="status">ready</check>
</checklist></rule></root>`

func TestFollowerLegacyRulesetSnapshotAndCorrection(t *testing.T) {
	sl, store := recoveryFixture(t)
	t.Cleanup(project.SetProjectConfigStoreForTest(func(string, string) error { return nil }))
	handler := &fakeProjectCommandHandler{}
	globalProjectCmdHandler = handler
	sl.currentVersion = 0
	store.putInstruction(t, 1, "input", "demo", "add", testInputRaw)
	store.putInstruction(t, 2, "output", "demo", "add", "type: print\n")
	store.putInstruction(t, 3, "ruleset", "audit", "add", legacyUnknownReference)
	store.putInstruction(t, 4, "project", "dependent", "add", "content: |\n  INPUT.demo -> RULESET.audit\n  RULESET.audit -> OUTPUT.demo\n")
	store.putInstruction(t, 5, "project", "healthy", "add", testProjectRaw)
	store.putInstruction(t, 6, "project", "healthy", "start", "")
	if err := sl.SyncInstructions("sess.6"); err != nil {
		t.Fatal(err)
	}
	rs, ok := project.GetRuleset("audit")
	if !ok || rs.Status != common.StatusError || !errors.Is(rs.Err, rules_engine.ErrUnknownConditionReference) || rs.RawConfig != legacyUnknownReference {
		t.Fatal("missing error placeholder")
	}
	if !strings.Contains(rs.Err.Error(), `"container_privileged" (rule "review", line 3)`) {
		t.Fatalf("missing location: %v", rs.Err)
	}
	if raw, _ := common.GetRawConfig("ruleset", "audit"); raw != legacyUnknownReference {
		t.Fatal("lost original XML")
	}
	if _, ok := project.GetProject("dependent"); !ok || !slices.Equal(handler.calls, []string{"start:healthy"}) {
		t.Fatalf("unrelated start blocked or dependent project lost: %v", handler.calls)
	}

	// A requested start must fail closed, without acknowledging the cursor.
	globalProjectCmdHandler = &unrecordedStartHandler{}
	store.putInstruction(t, 7, "project", "dependent", "start", "")
	if err := sl.SyncInstructions("sess.7"); !errors.Is(err, rules_engine.ErrUnknownConditionReference) || sl.GetCurrentVersion() != "sess.6" {
		t.Fatalf("unexpected start outcome: %v, cursor %s", err, sl.GetCurrentVersion())
	}
	if p, _ := project.GetProject("dependent"); p.GetStatus() != common.StatusError {
		t.Fatal("invalid ruleset was allowed to run")
	}

	sl.retryAt = time.Time{}
	if err := sl.SyncInstructions("sess.7"); !errors.Is(err, errSyncBackoff) {
		t.Fatalf("retried missing reference without a configuration change: %v", err)
	}

	// Repair on the leader must retry the pending command, not earlier successes.
	globalProjectCmdHandler = handler
	fixed := strings.Replace(legacyUnknownReference, "wrong", "container_privileged", 1)
	store.putInstruction(t, 8, "ruleset", "audit", "push_change", fixed)
	if err := sl.SyncInstructions("sess.8"); err != nil {
		t.Fatal(err)
	}
	rs, ok = project.GetRuleset("audit")
	if !ok || rs.Err != nil || rs.RawConfig != fixed || !slices.Equal(handler.calls, []string{"start:healthy", "start:dependent"}) || sl.GetCurrentVersion() != "sess.8" {
		t.Fatalf("correction did not converge: %v", handler.calls)
	}
}

func TestFollowerDoesNotRelaxLiveOrUnrelatedValidation(t *testing.T) {
	for _, op := range []string{"add", "update", "local_push", "push_change"} {
		t.Run(op, func(t *testing.T) {
			sl, store := recoveryFixture(t)
			fixed := strings.Replace(legacyUnknownReference, "wrong", "container_privileged", 1)
			if err := sl.createComponentInstance("ruleset", "audit", fixed); err != nil {
				t.Fatal(err)
			}
			before, _ := project.GetRuleset("audit")
			store.putInstruction(t, 2, "ruleset", "audit", op, legacyUnknownReference)
			if err := sl.SyncInstructions("sess.2"); !errors.Is(err, rules_engine.ErrUnknownConditionReference) {
				t.Fatalf("unexpected result: %v", err)
			}
			if got, _ := project.GetRuleset("audit"); got != before || sl.GetCurrentVersion() != "sess.1" {
				t.Fatal("replaced working ruleset or acknowledged failed update")
			}
		})
	}
	sl, store := recoveryFixture(t)
	sl.currentVersion = 0
	store.putInstruction(t, 1, "ruleset", "broken", "add", "<root>")
	if err := sl.SyncInstructions("sess.1"); err == nil {
		t.Fatal("accepted malformed XML")
	}
}

func TestFollowerIteratorReferenceRepair(t *testing.T) {
	sl, store := recoveryFixture(t)
	sl.currentVersion = 0
	const guards = `<iterator type="ANY" field="items" variable="it"><check id="item" type="EQU" field="it">yes</check></iterator>`
	raw := `<root type="DETECTION"><rule id="r"><checklist condition="ok">
		<check id="ok" type="EQU" field="ok">true</check>` + guards + guards + `</checklist></rule></root>`
	ambiguous := strings.Replace(raw, `condition="ok"`, `condition="ok or item"`, 1)
	store.putInstruction(t, 1, "ruleset", "legacy", "add", raw)
	store.putInstruction(t, 2, "ruleset", "ambiguous", "add", ambiguous)
	store.putInstruction(t, 3, "output", "healthy", "add", testOutputRaw)
	if err := sl.SyncInstructions("sess.3"); err != nil {
		t.Fatal(err)
	}
	if rs, ok := project.GetRuleset("legacy"); !ok || rs.Err != nil {
		t.Fatal("unreferenced names prevented loading the legacy ruleset")
	}
	if rs, ok := project.GetRuleset("ambiguous"); !ok || !errors.Is(rs.Err, rules_engine.ErrUnknownConditionReference) {
		t.Fatal("ambiguous reference did not remain visible for repair")
	}
	if _, ok := project.GetOutput("healthy"); !ok || sl.GetCurrentVersion() != "sess.3" {
		t.Fatal("unrelated configuration did not synchronize")
	}
	store.putInstruction(t, 4, "ruleset", "ambiguous", "push_change", raw)
	if err := sl.SyncInstructions("sess.4"); err != nil {
		t.Fatal(err)
	}
	if rs, ok := project.GetRuleset("ambiguous"); !ok || rs.Err != nil || sl.GetCurrentVersion() != "sess.4" {
		t.Fatal("repair did not replace placeholder")
	}
}

func TestSyncRulesetCompilerParity(t *testing.T) {
	sl, store := recoveryFixture(t)
	sl.currentVersion = 0
	raw, err := os.ReadFile("../rules_engine/testdata/parity/legacy.xml")
	if err != nil {
		t.Fatal(err)
	}
	store.putInstruction(t, 1, "ruleset", "legacy", "add", string(raw))
	if err := sl.SyncInstructions("sess.1"); err != nil {
		t.Fatal(err)
	}
	previous, ok := project.GetRuleset("legacy")
	if !ok || previous.Err != nil {
		t.Fatal("legacy snapshot failed to load")
	}
	event := map[string]any{"verb": "create", "requestObject": map[string]any{"spec": map[string]any{"initContainers": []any{map[string]any{"securityContext": map[string]any{"privileged": true}}}}}}
	if got := previous.EngineCheck(event); len(got) != 1 {
		t.Fatalf("init container was not detected: %v", got)
	}
	invalid := strings.Replace(string(raw), "60s", "1s", 1)
	store.putInstruction(t, 2, "ruleset", "legacy", "push_change", invalid)
	if err := sl.SyncInstructions("sess.2"); err == nil || sl.GetCurrentVersion() != "sess.1" {
		t.Fatalf("invalid update acknowledged: %v", err)
	}
	if live, _ := project.GetRuleset("legacy"); live != previous {
		t.Fatal("failed update replaced live ruleset")
	}
	store.putInstruction(t, 3, "ruleset", "legacy", "push_change", string(raw))
	if err := sl.SyncInstructions("sess.3"); err != nil || sl.GetCurrentVersion() != "sess.3" {
		t.Fatalf("repair did not converge: %v", err)
	}
}
