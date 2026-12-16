package cluster

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/plugin"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"AgentSmith-HUB/skill"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// SyncListener handles sync commands for followers
type SyncListener struct {
	nodeID           string
	stopChan         chan struct{}
	currentVersion   int64
	baseVersion      string
	executionFlagTTL time.Duration // Redis expiration in seconds
	mu               sync.RWMutex
	// syncMu serializes reconciliation. Heartbeats only need mu to read
	// the last acknowledged version, even during slow project restarts.
	syncMu        sync.Mutex
	pendingSync   *followerSyncBatch
	resetRequired bool
	retryTarget   string
	retryAt       time.Time
	retryDelay    time.Duration
}

// Only the acknowledged cursor is visible to heartbeats. Keep partial work
// under syncMu so retries never replay a successful delete, init or restart.
type followerSyncBatch struct {
	blockedVersion int64
	version        int64
	plans          map[string]*projectRefreshPlan
	commands       []deferredProjectCommand
	done           map[int64]bool
	refreshed      map[string]int64
	total          int
}

func newFollowerSyncBatch() *followerSyncBatch {
	return &followerSyncBatch{done: make(map[int64]bool), refreshed: make(map[string]int64)}
}

type projectRefreshPlan struct {
	projectName string
	version     int64
	source      string
	restart     bool
	rulesets    map[string]struct{}
	agents      map[string]struct{}
}

type deferredProjectCommand struct {
	projectName string
	operation   string
	version     int64
}

type projectRuntimeRefresher interface {
	Restart(recordOperation bool, triggeredBy string) error
	HotReloadRuleset(rulesetID string, triggeredBy string) error
	HotReloadAgent(agentID string, triggeredBy string) error
}

var GlobalSyncListener *SyncListener
var errSyncBackoff = errors.New("waiting to retry follower sync")

// InitSyncListener initializes the sync listener
func InitSyncListener(nodeID string) {
	GlobalSyncListener = &SyncListener{
		nodeID:           nodeID,
		stopChan:         make(chan struct{}),
		currentVersion:   0,  // Default to 0 for new followers
		executionFlagTTL: 30, // 30 seconds TTL for execution flags (reduced from 75s for faster recovery)
		baseVersion:      "0",
	}
}

func instructionComponentOrder(operation, componentType string) int {
	switch operation {
	case "delete":
		// Reverse the dependency order for destructive batches so referenced
		// projects/agents disappear before their templates are removed.
		order := map[string]int{
			"project": 0,
			"agent":   1,
			"skill":   2,
			"ruleset": 3,
			"plugin":  4,
			"output":  5,
			"input":   5,
		}
		if v, ok := order[componentType]; ok {
			return v
		}
	default:
		order := map[string]int{
			"skill":   0,
			"plugin":  1,
			"input":   2,
			"output":  2,
			"ruleset": 2,
			"agent":   3,
			"project": 4,
		}
		if v, ok := order[componentType]; ok {
			return v
		}
	}
	return 100
}

func sortInstructionsForExecution(instructions []Instruction) {
	slices.SortStableFunc(instructions, func(a, b Instruction) int {
		// Dependency ordering must not reverse the lifecycle history of the
		// same component (for example delete followed by add).
		if a.ComponentType == b.ComponentType && a.ComponentName == b.ComponentName {
			return int(a.Version) - int(b.Version)
		}
		oa := instructionComponentOrder(a.Operation, a.ComponentType)
		ob := instructionComponentOrder(b.Operation, b.ComponentType)
		if oa != ob {
			return oa - ob
		}
		return int(a.Version) - int(b.Version)
	})
}

func (sl *SyncListener) GetCurrentVersion() string {
	sl.mu.RLock()
	defer sl.mu.RUnlock()

	return fmt.Sprintf("%s.%d", sl.baseVersion, sl.currentVersion)
}

// getCurrentVersionUnsafe returns version string without locking (must be called with lock held)
func (sl *SyncListener) getCurrentVersionUnsafe() string {
	return fmt.Sprintf("%s.%d", sl.baseVersion, sl.currentVersion)
}

// ResetForFullResync resets follower state to trigger full resync
// Called when follower is kicked out by leader due to slow sync
func (sl *SyncListener) ResetForFullResync() {
	sl.syncMu.Lock()
	defer sl.syncMu.Unlock()
	logger.Info("Resetting follower for full resync", "old_version", sl.GetCurrentVersion())
	// Advertise the reset immediately, but keep serving until we have read
	// the complete replacement snapshot.
	sl.pendingSync = nil
	sl.resetRequired = true
	sl.retryTarget = ""
	sl.mu.Lock()
	sl.currentVersion = 0
	sl.mu.Unlock()
}

// Start starts the sync listener (follower only)
func (sl *SyncListener) Start() {
	if common.IsCurrentNodeLeader() {
		return
	}

	go sl.listenSyncCommands()
}

// listenSyncCommands listens for sync commands from leader
func (sl *SyncListener) listenSyncCommands() {
	// Retry loop with exponential backoff for Redis connection failures
	retryCount := 0
	maxRetryDelay := 30 * time.Second

	for {
		select {
		case <-sl.stopChan:
			return
		default:
		}

		client := common.GetRedisClient()
		if client == nil {
			logger.Error("Redis client not available for sync listener")
			retryDelay := time.Duration(1<<uint(retryCount)) * time.Second
			if retryDelay > maxRetryDelay {
				retryDelay = maxRetryDelay
			}
			time.Sleep(retryDelay)
			retryCount++
			continue
		}

		pubsub := client.Subscribe(context.Background(), "cluster:sync_command")
		retryCount = 0 // Reset retry count on successful connection

		// Listen for messages
		ch := pubsub.ChannelWithSubscriptions()
		disconnected := false

		for !disconnected {
			select {
			case event, ok := <-ch:
				if !ok {
					// Channel closed, need to reconnect
					logger.Error("Sync command pub/sub channel closed, reconnecting...")
					disconnected = true
					break
				}

				// Announce only once Redis confirms the subscription. Otherwise
				// the leader's first targeted sync can arrive before we listen.
				if sub, ok := event.(*redis.Subscription); ok && sub.Kind == "subscribe" {
					GlobalHeartbeatManager.requestHeartbeat()
					continue
				}
				msg, ok := event.(*redis.Message)
				if !ok {
					continue
				}
				var syncCmd map[string]interface{}
				if err := json.Unmarshal([]byte(msg.Payload), &syncCmd); err != nil {
					logger.Error("Failed to unmarshal sync command", "error", err)
					continue
				}

				// Check if command is for this node
				// Commands without node_id are broadcast commands (like publish_complete)
				if nodeID, ok := syncCmd["node_id"].(string); ok && nodeID != sl.nodeID {
					continue
				}

				// Handle sync command
				sl.handleSyncCommand(syncCmd)

			case <-sl.stopChan:
				pubsub.Close()
				return
			}
		}

		// Clean up before reconnecting
		pubsub.Close()
		time.Sleep(2 * time.Second)
	}
}

// handleSyncCommand handles a sync command
func (sl *SyncListener) handleSyncCommand(syncCmd map[string]interface{}) {
	action, _ := syncCmd["action"].(string)
	leaderVersion, _ := syncCmd["leader_version"].(string)

	// Handle both publish_complete and sync commands
	if action != "publish_complete" && action != "sync" {
		return
	}

	// Check if sync is needed
	if sl.GetCurrentVersion() == leaderVersion {
		return
	}

	if err := sl.SyncInstructions(leaderVersion); errors.Is(err, errSyncBackoff) {
		return
	} else if err != nil {
		logger.Error("Failed to sync instructions", "node_id", sl.nodeID, "current_version", sl.GetCurrentVersion(), "target_version", leaderVersion, "error", err)
	} else if action == "sync" && sl.GetCurrentVersion() == leaderVersion {
		GlobalHeartbeatManager.requestHeartbeat()
	}
}

func (sl *SyncListener) SyncInstructions(toVersion string) (result error) {
	sl.syncMu.Lock()
	defer sl.syncMu.Unlock()

	base, number, ok := strings.Cut(toVersion, ".")
	endVersion, err := strconv.ParseInt(number, 10, 64)
	if !ok || base == "" || err != nil || endVersion < 0 {
		return fmt.Errorf("invalid target version: %s", toVersion)
	}
	// A zero cursor is the leader's compaction fence, never a snapshot.
	// The next heartbeat requests the published cursor without blocking Pub/Sub.
	if endVersion == 0 {
		return errSyncBackoff
	}
	sl.mu.RLock()
	startVersion := sl.currentVersion
	reset := sl.resetRequired || sl.baseVersion != base
	sl.mu.RUnlock()
	if reset {
		startVersion = 0
	} else if endVersion <= startVersion {
		return nil
	} else if sl.pendingSync != nil && (endVersion < sl.pendingSync.version || endVersion == sl.pendingSync.blockedVersion) {
		return errSyncBackoff
	}

	// Heartbeats keep requesting an unacknowledged cursor. Back off only
	// that cursor, never a new configuration or a new leader session.
	if sl.retryTarget == toVersion && time.Now().Before(sl.retryAt) {
		return errSyncBackoff
	}
	defer func() {
		if errors.Is(result, errSyncBackoff) {
			return
		}
		if result == nil {
			sl.retryTarget = ""
			return
		}
		if sl.retryTarget != toVersion {
			sl.retryDelay = 10 * time.Second
		} else {
			sl.retryDelay = min(time.Minute, 2*sl.retryDelay)
		}
		sl.retryTarget = toVersion
		sl.retryAt = time.Now().Add(sl.retryDelay)
	}()

	if err := confirmLeaderVersion(toVersion); err != nil {
		return err
	}

	// Resume transient hot-reload waits without reapplying components.
	if pending := sl.pendingSync; !reset && pending != nil && pending.plans != nil {
		if err := sl.finishSyncBatch(pending); err != nil {
			return err
		}
		startVersion = pending.version
		if startVersion == endVersion {
			return nil
		}
	}

	instructions, err := sl.readInstructions(startVersion, endVersion)
	if err != nil {
		return err
	}
	if err := confirmLeaderVersion(toVersion); err != nil {
		return err
	}
	if reset {
		if err := sl.clearAllLocalComponents(); err != nil {
			return err
		}
		sl.pendingSync = nil
		sl.resetRequired = false
		sl.mu.Lock()
		sl.baseVersion, sl.currentVersion = base, 0
		sl.mu.Unlock()
	}

	batch := sl.pendingSync
	if batch == nil {
		batch = newFollowerSyncBatch()
		sl.pendingSync = batch
	}

	batch.version = endVersion
	batch.total = len(instructions)
	// Resolve the winner before filtering successful commands. Otherwise an
	// earlier start can reappear on retry after a successful stop.
	batch.commands = buildDeferredProjectCommands(instructions)
	batch.commands = slices.DeleteFunc(batch.commands, func(c deferredProjectCommand) bool {
		return batch.done[c.version]
	})
	instructions = slices.DeleteFunc(instructions, func(i Instruction) bool {
		return i.ComponentType == "project" && PROJECT_OPERATION[i.Operation]
	})
	plans := buildProjectRefreshPlans(instructions)
	for _, cmd := range batch.commands {
		delete(plans, cmd.projectName)
	}
	sortInstructionsForExecution(instructions)
	for index, instruction := range instructions {
		if batch.done[instruction.Version] {
			continue
		}
		if err := sl.applyInstruction(instruction); err != nil {
			// An invalid historical definition must not prevent its corrected
			// replacement from being applied. Never bypass a failed deletion.
			if supersededDefinition(instruction, instructions[index+1:]) {
				batch.done[instruction.Version] = true
				continue
			}
			// Older snapshots may contain a ruleset rejected by the leader's
			// loader but retained for editing. Mirror that error on cold replay
			// only. A requested start must still validate before we acknowledge.
			if startVersion == 0 && instruction.Operation == "add" && instruction.ComponentType == "ruleset" &&
				errors.Is(err, rules_engine.ErrUnknownConditionReference) {
				name := instruction.ComponentName
				if _, exists := project.GetRuleset(name); !exists {
					project.SetRuleset(name, rules_engine.NewInvalidRuleset("", instruction.Content, name, err))
					common.SetRawConfig("ruleset", name, instruction.Content)
					logger.Error("Follower retained invalid ruleset for repair", "ruleset", name, "version", instruction.Version, "error", err)
					batch.done[instruction.Version] = true
					continue
				}
			}
			return fmt.Errorf("failed instructions: v%d %s %s %s: %w", instruction.Version, instruction.Operation, instruction.ComponentType, instruction.ComponentName, err)
		}
		batch.done[instruction.Version] = true
	}
	batch.plans = plans
	return sl.finishSyncBatch(batch)
}

func supersededDefinition(old Instruction, later []Instruction) bool {
	if !CUD_OPERATION[old.Operation] || old.Operation == "delete" {
		return false
	}
	// Do not mask failure to stop a live project. Only an invalid project
	// definition can be replaced without completing that stop.
	if old.ComponentType == "project" && project.Verify("", old.Content) == nil {
		return false
	}
	return slices.ContainsFunc(later, func(next Instruction) bool {
		return next.Version > old.Version && next.ComponentType == old.ComponentType &&
			next.ComponentName == old.ComponentName && CUD_OPERATION[next.Operation]
	})
}

// Numbered keys are reused across leader sessions. Check the cursor
// before processing a notification and again after reading the batch.
func confirmLeaderVersion(target string) error {
	current, err := clusterRedisGet("cluster:leader_version")
	if err != nil {
		return fmt.Errorf("cannot confirm leader snapshot %s: %w", target, err)
	}
	if current != target {
		return errSyncBackoff
	}
	return nil
}

// Read the entire range before touching live components. Missing keys or a
// Redis outage cannot be repaired by deleting a healthy local registry.
func (sl *SyncListener) readInstructions(start, end int64) ([]Instruction, error) {
	if err := sl.SetFollowerExecutionFlag(sl.nodeID); err != nil {
		return nil, err
	}
	defer func() {
		if err := sl.ClearFollowerExecutionFlag(sl.nodeID); err != nil {
			logger.Error("Failed to clear execution flag", "error", err)
		}
	}()
	var instructions []Instruction
	for i := start; i < end; i++ {
		version := i + 1
		data, err := clusterRedisGet(fmt.Sprintf("cluster:instruction:%d", version))
		if err != nil {
			return nil, fmt.Errorf("missing instructions: v%d: %w", version, err)
		}
		if data == GetDeletedIntentionsString() {
			continue
		}
		var instruction Instruction
		if err := json.Unmarshal([]byte(data), &instruction); err != nil {
			return nil, fmt.Errorf("invalid instruction v%d: %w", version, err)
		}
		if instruction.ComponentType == "DELETE" {
			continue
		}
		if instruction.Version != version {
			return nil, fmt.Errorf("instruction v%d contains version %d", version, instruction.Version)
		}
		instructions = append(instructions, instruction)
	}
	return instructions, nil
}

func (sl *SyncListener) finishSyncBatch(batch *followerSyncBatch) error {
	if err := sl.executeProjectRefreshPlans(batch); err != nil {
		if !errors.Is(err, project.ErrReloadBusy) && !errors.Is(err, project.ErrRestartInProgress) {
			batch.plans = nil
		}
		return fmt.Errorf("failed instructions: %w", err)
	}
	batch.plans = nil
	if err := sl.executeDeferredProjectCommands(batch); err != nil {
		return fmt.Errorf("failed instructions: %w", err)
	}
	sl.pendingSync = nil
	sl.mu.Lock()
	sl.currentVersion = batch.version
	version := sl.getCurrentVersionUnsafe()
	sl.mu.Unlock()
	logger.Info("Follower sync completed", "version", version, "instruction_count", batch.total)
	return nil
}

func (sl *SyncListener) ClearFollowerExecutionFlag(nodeID string) error {
	key := fmt.Sprintf("cluster:execution_flag:%s", nodeID)
	return clusterRedisDel(key)
}

// SetFollowerExecutionFlag sets/refreshes a flag indicating follower is executing instructions
func (sl *SyncListener) SetFollowerExecutionFlag(nodeID string) error {
	key := fmt.Sprintf("cluster:execution_flag:%s", nodeID)
	_, err := clusterRedisSet(key, "executing", int(sl.executionFlagTTL))
	if err != nil {
		return fmt.Errorf("failed to set execution flag: %w", err)
	}
	return nil
}

func extractAffectedProjectsAndSource(instruction Instruction) ([]string, string) {
	affectedProjects := []string{}
	source := ""
	if len(instruction.Dependencies) > 0 {
		affectedProjects = append(affectedProjects, instruction.Dependencies...)
	}
	if instruction.Metadata != nil {
		if projects, exists := instruction.Metadata["affected_projects"]; exists {
			if projectList, ok := projects.([]interface{}); ok {
				for _, p := range projectList {
					if projectStr, ok := p.(string); ok {
						exists := false
						for _, existing := range affectedProjects {
							if existing == projectStr {
								exists = true
								break
							}
						}
						if !exists {
							affectedProjects = append(affectedProjects, projectStr)
						}
					}
				}
			}
		}
		if s, exists := instruction.Metadata["source"]; exists {
			if sourceStr, ok := s.(string); ok {
				source = sourceStr
			}
		}
	}
	return affectedProjects, source
}

func shouldQueueProjectRefresh(instruction Instruction) bool {
	switch instruction.Operation {
	case "start", "stop", "restart":
		return false
	case "add", "delete":
		return instruction.ComponentType != "project"
	case "update", "push_change", "local_push":
		return true
	default:
		return false
	}
}

func buildProjectRefreshPlans(instructions []Instruction) map[string]*projectRefreshPlan {
	explicitProjectOps := make(map[string]struct{})
	for _, instruction := range instructions {
		if instruction.ComponentType == "project" && PROJECT_OPERATION[instruction.Operation] {
			explicitProjectOps[instruction.ComponentName] = struct{}{}
		}
	}

	plans := make(map[string]*projectRefreshPlan)
	for _, instruction := range instructions {
		if !shouldQueueProjectRefresh(instruction) {
			continue
		}

		affectedProjects, source := extractAffectedProjectsAndSource(instruction)
		for _, projectName := range affectedProjects {
			if _, hasExplicitOp := explicitProjectOps[projectName]; hasExplicitOp {
				continue
			}

			plan, exists := plans[projectName]
			if !exists {
				plan = &projectRefreshPlan{
					projectName: projectName,
					source:      source,
					rulesets:    make(map[string]struct{}),
					agents:      make(map[string]struct{}),
				}
				plans[projectName] = plan
			}
			plan.version = max(plan.version, instruction.Version)
			if source != "" {
				plan.source = source
			}

			if instruction.ComponentType == "ruleset" && !plan.restart {
				plan.rulesets[instruction.ComponentName] = struct{}{}
				continue
			}
			if instruction.ComponentType == "agent" && !plan.restart {
				plan.agents[instruction.ComponentName] = struct{}{}
				continue
			}

			plan.restart = true
			clear(plan.rulesets)
			clear(plan.agents)
		}
	}

	return plans
}

func buildDeferredProjectCommands(instructions []Instruction) []deferredProjectCommand {
	latestDeleteVersion := make(map[string]int64)
	latestCommandByProject := make(map[string]deferredProjectCommand)

	for _, instruction := range instructions {
		if instruction.ComponentType != "project" {
			continue
		}

		if instruction.Operation == "delete" {
			if instruction.Version > latestDeleteVersion[instruction.ComponentName] {
				latestDeleteVersion[instruction.ComponentName] = instruction.Version
			}
			continue
		}

		if !PROJECT_OPERATION[instruction.Operation] {
			continue
		}

		current, exists := latestCommandByProject[instruction.ComponentName]
		if !exists || instruction.Version > current.version {
			latestCommandByProject[instruction.ComponentName] = deferredProjectCommand{
				projectName: instruction.ComponentName,
				operation:   instruction.Operation,
				version:     instruction.Version,
			}
		}
	}

	commands := make([]deferredProjectCommand, 0, len(latestCommandByProject))
	for _, command := range latestCommandByProject {
		if deleteVersion := latestDeleteVersion[command.projectName]; deleteVersion > command.version {
			continue
		}
		commands = append(commands, command)
	}

	slices.SortStableFunc(commands, func(a, b deferredProjectCommand) int {
		if a.version == b.version {
			return strings.Compare(a.projectName, b.projectName)
		}
		if a.version < b.version {
			return -1
		}
		return 1
	})

	return commands
}

func (sl *SyncListener) executeProjectRefreshPlans(batch *followerSyncBatch) error {
	plans := batch.plans
	projectNames := make([]string, 0, len(plans))
	for projectName := range plans {
		projectNames = append(projectNames, projectName)
	}
	slices.Sort(projectNames)

	for _, projectName := range projectNames {
		plan := plans[projectName]
		if v, ok := batch.refreshed[projectName]; ok && plan.version <= v {
			continue
		}
		proj, exists := project.GetProject(plan.projectName)
		if !exists {
			logger.Error("Follower: Project to refresh not found", "project", plan.projectName)
			delete(plans, projectName)
			continue
		}
		if err := executeProjectRefreshPlan(plan, proj); err != nil {
			return err
		}
		delete(plans, projectName)
		batch.refreshed[projectName] = plan.version
	}
	return nil
}

func executeProjectRefreshPlan(plan *projectRefreshPlan, proj projectRuntimeRefresher) error {
	triggerSource := plan.source
	if triggerSource == "" {
		triggerSource = "cluster_sync"
	}

	if plan.restart || (len(plan.rulesets) == 0 && len(plan.agents) == 0) {
		if err := proj.Restart(false, triggerSource); err != nil {
			return fmt.Errorf("failed to restart affected project %s: %w", plan.projectName, err)
		}
		return nil
	}

	rulesetIDs := make([]string, 0, len(plan.rulesets))
	for rulesetID := range plan.rulesets {
		rulesetIDs = append(rulesetIDs, rulesetID)
	}
	slices.Sort(rulesetIDs)

	for _, rulesetID := range rulesetIDs {
		if err := proj.HotReloadRuleset(rulesetID, triggerSource); err != nil {
			if errors.Is(err, project.ErrReloadBusy) {
				return err
			}
			logger.Error("Follower: ruleset hot reload failed, falling back to project restart",
				"project", plan.projectName,
				"ruleset", rulesetID,
				"error", err)
			if restartErr := proj.Restart(false, triggerSource+"_fallback"); restartErr != nil {
				return fmt.Errorf("failed to fallback restart affected project %s after ruleset hot reload error: %w", plan.projectName, restartErr)
			}
			// A full restart loaded every updated component in this plan.
			return nil
		}
	}

	agentIDs := make([]string, 0, len(plan.agents))
	for agentID := range plan.agents {
		agentIDs = append(agentIDs, agentID)
	}
	slices.Sort(agentIDs)
	for _, agentID := range agentIDs {
		if err := proj.HotReloadAgent(agentID, triggerSource); err != nil {
			if errors.Is(err, project.ErrReloadBusy) {
				return err
			}
			logger.Error("Follower: agent hot reload failed, falling back to project restart",
				"project", plan.projectName,
				"agent", agentID,
				"error", err)
			if restartErr := proj.Restart(false, triggerSource+"_fallback"); restartErr != nil {
				return fmt.Errorf("failed to fallback restart affected project %s after agent hot reload error: %w", plan.projectName, restartErr)
			}
			return nil
		}
	}
	return nil
}

func (sl *SyncListener) executeDeferredProjectCommands(batch *followerSyncBatch) error {
	if len(batch.commands) == 0 {
		return nil
	}
	if globalProjectCmdHandler == nil {
		return fmt.Errorf("project command handler not initialized")
	}

	var failures error
	onlyInvalidReferences := true
	for _, command := range batch.commands {
		if _, exists := project.GetProject(command.projectName); !exists {
			onlyInvalidReferences = false
			failures = errors.Join(failures, fmt.Errorf("deferred project command v%d %s %s references missing project",
				command.version, command.operation, command.projectName))
			continue
		}
		if err := globalProjectCmdHandler.ExecuteCommandWithOptions(command.projectName, command.operation, true); err != nil {
			if !errors.Is(err, rules_engine.ErrUnknownConditionReference) {
				onlyInvalidReferences = false
			}
			failures = errors.Join(failures, fmt.Errorf("failed to execute deferred project command v%d %s %s: %w",
				command.version, command.operation, command.projectName, err))
			continue
		}
		batch.done[command.version] = true
		batch.refreshed[command.projectName] = batch.version
	}
	// A missing ID needs new configuration. Keep the cursor unacknowledged
	// but don't repeat deterministic start failures on every heartbeat.
	if failures != nil && onlyInvalidReferences {
		batch.blockedVersion = batch.version
	}
	return failures
}

// applyInstruction applies a single instruction snapshot read during Phase 1.
func (sl *SyncListener) applyInstruction(instruction Instruction) error {
	switch instruction.Operation {
	case "add":
		if err := sl.createComponentInstance(instruction.ComponentType, instruction.ComponentName, instruction.Content); err != nil {
			clusterRecordComponentAdd(instruction.ComponentType, instruction.ComponentName, instruction.Content, "failed", err.Error())
			return err
		}
		clusterRecordComponentAdd(instruction.ComponentType, instruction.ComponentName, instruction.Content, "success", "")
	case "delete":
		if err := sl.deleteComponentInstance(instruction.ComponentType, instruction.ComponentName); err != nil {
			return err
		}
	case "update":
		if err := sl.updateComponentInstance(instruction.ComponentType, instruction.ComponentName, instruction.Content); err != nil {
			clusterRecordComponentUpdate(instruction.ComponentType, instruction.ComponentName, instruction.Content, "failed", err.Error())
			return err
		}
	case "local_push":
		if instruction.ComponentType == "project" {
			if err := sl.updateComponentInstance(instruction.ComponentType, instruction.ComponentName, instruction.Content); err != nil {
				clusterRecordLocalPush(instruction.ComponentType, instruction.ComponentName, instruction.Content, "failed", err.Error())
				return err
			}
			break
		}
		if err := sl.createComponentInstance(instruction.ComponentType, instruction.ComponentName, instruction.Content); err != nil {
			clusterRecordLocalPush(instruction.ComponentType, instruction.ComponentName, instruction.Content, "failed", err.Error())
			return err
		}
	case "push_change":
		if instruction.ComponentType == "project" {
			if err := sl.updateComponentInstance(instruction.ComponentType, instruction.ComponentName, instruction.Content); err != nil {
				clusterRecordChangePush(instruction.ComponentType, instruction.ComponentName, "", instruction.Content, "", "failed", err.Error())
				return err
			}
			break
		}
		if err := sl.createComponentInstance(instruction.ComponentType, instruction.ComponentName, instruction.Content); err != nil {
			clusterRecordChangePush(instruction.ComponentType, instruction.ComponentName, "", instruction.Content, "", "failed", err.Error())
			return err
		}
	default:
		return fmt.Errorf("unknown operation: %s", instruction.Operation)
	}

	return nil
}

// Keep references on a real stop failure so a retry can finish cleanup.
func (sl *SyncListener) clearAllLocalComponents() error {
	logger.Info("Follower resetting all components", "node_id", sl.nodeID)
	common.ProjectOperationMu.Lock()
	defer common.ProjectOperationMu.Unlock()
	projects := project.GetAllProjects()
	for _, proj := range projects {
		if proj.GetStatus() == common.StatusStopped {
			continue
		}
		if err := proj.Stop(false); err != nil {
			return fmt.Errorf("failed to stop project %s during cleanup: %w", proj.Id, err)
		}
	}

	for id := range projects {
		project.DeleteProject(id)
	}
	for id := range project.GetAllAgents() {
		project.DeleteAgent(id)
	}
	for id := range project.GetAllSkills() {
		project.DeleteSkill(id)
	}
	for id := range project.GetAllInputs() {
		project.DeleteInput(id)
	}
	for id := range project.GetAllOutputs() {
		project.DeleteOutput(id)
	}
	for id := range project.GetAllRulesets() {
		project.DeleteRuleset(id)
	}
	plugin.ResetManagedPluginsForResync()
	common.ClearAllRawConfigsForAllTypes()

	logger.Info("Follower reset complete")
	return nil
}

// createComponentInstance creates actual component instances from configuration
func (sl *SyncListener) createComponentInstance(componentType, componentName, content string) error {
	switch componentType {
	case "input":
		// Import the input package at the top if not already imported
		inp, err := input.NewInput("", content, componentName)
		if err != nil {
			return fmt.Errorf("failed to create input instance %s: %w", componentName, err)
		}
		project.SetInput(componentName, inp)

	case "output":
		// Import the output package at the top if not already imported
		out, err := output.NewOutput("", content, componentName)
		if err != nil {
			return fmt.Errorf("failed to create output instance %s: %w", componentName, err)
		}
		project.SetOutput(componentName, out)

	case "ruleset":
		// Import the rules_engine package at the top if not already imported
		rs, err := rules_engine.NewRuleset("", content, componentName)
		if err != nil {
			return fmt.Errorf("failed to create ruleset instance %s: %w", componentName, err)
		}
		project.SetRuleset(componentName, rs)

	case "project":
		// For projects, we create the project instance
		proj, err := project.NewProject("", content, componentName, false)
		if err != nil {
			return fmt.Errorf("failed to create project instance %s: %w", componentName, err)
		}
		project.SetProject(componentName, proj)

	case "plugin":
		err := plugin.NewPlugin("", content, componentName, plugin.YAEGI_PLUGIN)
		if err != nil {
			return fmt.Errorf("failed to create plugin instance %s: %w", componentName, err)
		}

	case "skill":
		s, err := skill.NewSkill("", content, componentName)
		if err != nil {
			return fmt.Errorf("failed to create skill instance %s: %w", componentName, err)
		}
		project.SetSkill(componentName, s)

	case "agent":
		a, err := agent.NewAgent("", content, componentName)
		if err != nil {
			return fmt.Errorf("failed to create agent instance %s: %w", componentName, err)
		}
		project.SetAgent(componentName, a)

	default:
		return fmt.Errorf("unsupported component type: %s", componentType)
	}

	common.SetRawConfig(componentType, componentName, content)
	return nil
}

// deleteComponentInstance deletes actual component instances
func (sl *SyncListener) deleteComponentInstance(componentType, componentName string) error {
	switch componentType {
	case "input":
		project.DeleteInput(componentName)
		logger.Debug("Deleted input instance", "name", componentName)

	case "output":
		project.DeleteOutput(componentName)
		logger.Debug("Deleted output instance", "name", componentName)

	case "ruleset":
		project.DeleteRuleset(componentName)
		logger.Debug("Deleted ruleset instance", "name", componentName)

	case "project":
		common.ProjectOperationMu.Lock()
		defer common.ProjectOperationMu.Unlock()
		if proj, exists := project.GetProject(componentName); exists && proj.GetStatus() != common.StatusStopped {
			if err := proj.Stop(false); err != nil {
				return fmt.Errorf("stop project %s before deletion: %w", componentName, err)
			}
		}
		project.DeleteProject(componentName)
		logger.Debug("Deleted project instance", "name", componentName)

	case "plugin":
		if _, ok := plugin.GetPlugin(componentName); !ok {
			if _, staged := plugin.GetPluginNew(componentName); !staged {
				break
			}
		}
		if _, err := project.SafeDeletePluginComponent(componentName); err != nil {
			return fmt.Errorf("failed to delete plugin %s: %w", componentName, err)
		}
		logger.Debug("Deleted plugin instance", "name", componentName)

	case "skill":
		if _, ok := project.GetSkill(componentName); !ok {
			if _, staged := project.GetSkillNew(componentName); !staged {
				break
			}
		}
		if _, err := project.SafeDeleteSkillComponent(componentName); err != nil {
			return fmt.Errorf("failed to delete skill %s: %w", componentName, err)
		}
		logger.Debug("Deleted skill instance", "name", componentName)

	case "agent":
		if _, ok := project.GetAgent(componentName); !ok {
			if _, staged := project.GetAgentNew(componentName); !staged {
				break
			}
		}
		if _, err := project.SafeDeleteAgentComponent(componentName); err != nil {
			return fmt.Errorf("failed to delete agent %s: %w", componentName, err)
		}
		logger.Debug("Deleted agent instance", "name", componentName)

	default:
		return fmt.Errorf("unsupported component type: %s", componentType)
	}

	common.DeleteRawConfig(componentType, componentName)
	return nil
}

// updateComponentInstance updates existing component instances with new configuration
func (sl *SyncListener) updateComponentInstance(componentType, componentName, content string) error {
	// Component constructors publish only after validation. A project also
	// owns a live runtime which must stop before it can be replaced.
	if componentType == "project" {
		if err := project.Verify("", content); err != nil {
			return err
		}
		if err := sl.deleteComponentInstance(componentType, componentName); err != nil {
			return err
		}
	}
	return sl.createComponentInstance(componentType, componentName, content)
}

// Stop stops the sync listener
func (sl *SyncListener) Stop() {
	close(sl.stopChan)
	_ = sl.ClearFollowerExecutionFlag(sl.nodeID)
}
