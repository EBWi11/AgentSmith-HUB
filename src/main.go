package main

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/api"
	"AgentSmith-HUB/cluster"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/plugin"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"AgentSmith-HUB/skill"
	"AgentSmith-HUB/upgrade"
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	Version   = "dev"
	BuildTime = "unknown"
	GitCommit = "unknown"
)

func main() {
	acknowledge := upgrade.Bootstrap()
	var (
		cfgRoot   = flag.String("config_root", "", "directory containing config.yaml and component sub dirs (required)")
		isLeader  = flag.Bool("leader", false, "run as cluster leader")
		apiListen = flag.String("api_listen", "0.0.0.0:8080", "API server listen address")
		showVer   = flag.Bool("version", false, "show version")
	)
	flag.Parse()

	if *showVer {
		fmt.Println(Version)
		return
	}

	// config_root is required for both leader and follower
	if *cfgRoot == "" {
		fmt.Println("config_root is required")
		return
	}

	// Load hub config (redis etc.)
	if err := loadHubConfig(*cfgRoot); err != nil {
		logger.Error("load hub config", "error", err)
		return
	}

	// Persist the API listen port in Config so cluster internals (e.g. GetLeaderAPIBaseURL) can use it.
	if _, port, err := net.SplitHostPort(*apiListen); err == nil && port != "" {
		common.Config.APIPort = port
	}

	if *isLeader {
		// Initialize Redis-based sample manager (stores component data samples)
		common.InitRedisSampleManager()
		logger.Info("Starting in leader mode", "config_root", *cfgRoot)
	} else {
		logger.Info("Starting in follower mode", "config_root", *cfgRoot)
	}

	// Init Redis (mandatory). If fails, terminate Hub immediately.
	if err := common.RedisInit(common.Config.Redis, common.Config.RedisPassword); err != nil {
		logger.Error("failed to connect redis, hub will exit", "error", err)
		os.Exit(1)
	}

	// Sync LLM config in cluster: leader writes from config to Redis, followers read from Redis
	if *isLeader {
		if strings.TrimSpace(common.Config.LLMApiKey) != "" {
			_ = api.WriteLLMConfigToRedis(common.Config.LLMApiKey, common.Config.LLMBaseURL, common.Config.LLMModel)
		}
	} else {
		if ak, bu, model, err := api.ReadLLMConfigFromRedis(); err == nil && strings.TrimSpace(ak) != "" {
			common.Config.LLMApiKey = ak
			if bu != "" {
				common.Config.LLMBaseURL = bu
			}
			if model != "" {
				common.Config.LLMModel = model
			}
		}
	}
	plugin.RegisterLLMCallIfConfigured()

	// Detect local IP & init cluster manager
	ip, _ := common.GetLocalIP()
	common.Config.LocalIP = ip

	// Reinitialize logger with Redis error log writing capability and correct NodeID
	logger.InitLoggerWithRedisAndNodeID(ip, func(entry logger.RedisErrorLogEntry) error {
		// Convert logger entry to common entry format
		commonEntry := common.ErrorLogEntry{
			Timestamp: entry.Timestamp,
			Level:     entry.Level,
			Message:   entry.Message,
			Source:    entry.Source,
			NodeID:    entry.NodeID,
			Function:  entry.Function,
			File:      entry.File,
			Line:      entry.Line,
			Error:     entry.Error,
			Details:   entry.Details,
		}
		return common.WriteErrorLogToRedis(commonEntry)
	})

	// Reinitialize plugin logger with Redis error log writing capability and correct NodeID
	logger.InitPluginLoggerWithRedisAndNodeID(ip, func(entry logger.RedisErrorLogEntry) error {
		// Convert logger entry to common entry format
		commonEntry := common.ErrorLogEntry{
			Timestamp: entry.Timestamp,
			Level:     entry.Level,
			Message:   entry.Message,
			Source:    entry.Source,
			NodeID:    entry.NodeID,
			Function:  entry.Function,
			File:      entry.File,
			Line:      entry.Line,
			Error:     entry.Error,
			Details:   entry.Details,
		}
		return common.WriteErrorLogToRedis(commonEntry)
	})

	// Initialize agent tool-call logger with Redis error log writing capability and correct NodeID
	logger.InitAgentLoggerWithRedisAndNodeID(ip, func(entry logger.RedisErrorLogEntry) error {
		commonEntry := common.ErrorLogEntry{
			Timestamp: entry.Timestamp,
			Level:     entry.Level,
			Message:   entry.Message,
			Source:    entry.Source, // "agent"
			NodeID:    entry.NodeID,
			Function:  entry.Function,
			File:      entry.File,
			Line:      entry.Line,
			Error:     entry.Error,
			Details:   entry.Details,
		}
		return common.WriteErrorLogToRedis(commonEntry)
	})

	// Initialize daily statistics manager (tracks real message counts)
	common.InitDailyStatsManager()

	// Initialize new cluster system
	cluster.InitCluster(ip, *isLeader)

	// Keep the new and legacy leader flags aligned for component compatibility.
	common.SetNodeLeadership(*isLeader, ip)
	logger.Info("HUB build", "version", Version, "commit", GitCommit, "built", BuildTime)
	upgrade.Default = upgrade.New(Version, cluster.UpgradePeers)
	shutdownTimeout := shutdownGracePeriod()
	upgrade.Default.Self.ShutdownSeconds = int64(shutdownTimeout.Round(time.Second) / time.Second)

	// Register project command handler with cluster package
	cluster.SetProjectCommandHandler(project.GetProjectCommandHandler().(cluster.ProjectCommandHandler))

	// Init monitors
	common.InitSystemMonitor(ip)

	// Initialize component monitor with 30 second interval
	common.GlobalComponentMonitor = common.NewComponentMonitor(30 * time.Second)
	if err := common.GlobalComponentMonitor.Start(); err != nil {
		logger.Error("Failed to start component monitor", "error", err)
	} else {
		logger.Info("Component monitor started successfully")
	}

	// Start pprof server if enabled
	startPprofServer()

	apiRole := "leader"
	startAPIServer := api.ServerStart

	if *isLeader {
		// Leader mode
		err := cluster.GlobalClusterManager.ObtainLeaderLocker()
		if err != nil {
			logger.Error("Failed to obtain leader locker", "error", err)
			return
		}

		common.Config.Leader = ip
		if err := api.WriteLeaderNodeIDToRedis(ip); err != nil {
			logger.Error("Failed to write leader node ID to Redis", "error", err)
		}
		token, err := readToken(true)
		if err != nil {
			logger.Error("Failed to read or create leader token", "error", err)
			return
		}
		common.Config.Token = token

		// Store leader token in Redis for followers to use (no TTL)
		if err := api.WriteTokenToRedis(token); err != nil {
			logger.Error("Failed to store leader token in Redis", "error", err)
		}

		// Verify Redis connection before loading projects
		// This is critical as projects depend on Redis for state management
		logger.Info("Verifying Redis connection before loading projects...")
		if err := common.RedisPing(); err != nil {
			logger.Error("Redis connection check failed before loading projects, hub will exit", "error", err)
			os.Exit(1)
		}
		logger.Info("Redis connection verified successfully")

		loadLocalComponents()
		loadLocalProjects()

		common.InitClusterSystemManager()
		_ = cluster.GlobalClusterManager.Start()
	} else {
		apiRole = "follower"
		startAPIServer = api.ServerStartFollower

		// Token will be read by follower API server at startup
		cluster.GlobalClusterManager.Start()
	}

	// ========== Graceful shutdown handling ==========
	shutdownCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()
	workerCtx, stopWorker := context.WithCancel(shutdownCtx)
	defer stopWorker()
	upgrade.Default.Ready = func() { acknowledge(); go upgrade.Default.Run(workerCtx) }

	go func() {
		var plan *upgrade.Installation
		select {
		case <-shutdownCtx.Done():
		case p := <-upgrade.Default.Restart:
			plan = &p
		}
		stopWorker()
		started := time.Now()
		logger.Info("Starting graceful shutdown", "upgrade", plan != nil, "timeout", shutdownTimeout.String())

		// One deadline covers all sources, pending work and producer flushes.
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer shutdownCancel()

		var progress project.ShutdownProgress
		shutdownComplete := make(chan struct{})
		var stopFailed bool

		go func() {
			defer close(shutdownComplete)

			if err := progress.StopAllForShutdown(shutdownCtx); err != nil {
				stopFailed = true
				logger.Error("Failed to drain all projects", "error", err, "progress", progress.Snapshot())
			}

			if cluster.GlobalClusterManager != nil {
				cluster.GlobalClusterManager.Stop()
			}

			// Stop component monitor
			if common.GlobalComponentMonitor != nil {
				logger.Info("Stopping component monitor")
				if err := common.GlobalComponentMonitor.Stop(); err != nil {
					logger.Error("Failed to stop component monitor", "error", err)
				} else {
					logger.Info("Component monitor stopped successfully")
				}
			}

			common.StopClusterSystemManager()
			common.StopDailyStatsManager()
			if rsm := common.GetRedisSampleManager(); rsm != nil {
				rsm.Close()
			}
			// Close all samplers to clean up goroutines and resources
			common.CloseAllSamplers()
		}()

		ticker := time.NewTicker(15 * time.Second)
		drained := false
	waitForShutdown:
		for {
			select {
			case <-shutdownComplete:
				drained = !stopFailed && shutdownCtx.Err() == nil
				logger.Info("Shutdown completed", "drained", drained, "elapsed_ms", time.Since(started).Milliseconds())
				break waitForShutdown
			case <-shutdownCtx.Done():
				logger.Error("Shutdown timeout exceeded, forcing exit", "elapsed_ms", time.Since(started).Milliseconds(), "progress", progress.Snapshot())
				break waitForShutdown
			case <-ticker.C:
				logger.Info("Shutdown in progress", "elapsed_ms", time.Since(started).Milliseconds(), "progress", progress.Snapshot())
			}
		}
		ticker.Stop()

		if !drained {
			logger.Error("Shutdown incomplete, some data may not have been delivered", "upgrade", plan != nil, "progress", progress.Snapshot())
		}
		if plan != nil {
			if err := upgrade.Default.Replace(*plan, drained); err != nil {
				logger.Error("HUB upgrade failed", "error", err)
				os.Exit(1)
			}
		}
		if !drained {
			os.Exit(1)
		}
		logger.Info("Hub shutdown complete — bye")
		os.Exit(0)
	}()

	logger.Info("Starting API server", "role", apiRole, "address", *apiListen)
	if err := startAPIServer(*apiListen); err != nil {
		logger.Error("API server exited with error", "role", apiRole, "address", *apiListen, "error", err)
		os.Exit(1)
	}
}

// shutdownGracePeriod bounds the graceful stop before the process exits. A
// SIGKILL delivered before this deadline can drop data still buffered by running
// projects, so it is generous by default and configurable for large installs.
func shutdownGracePeriod() time.Duration {
	const fallback = 300 * time.Second
	raw := os.Getenv("HUB_SHUTDOWN_TIMEOUT")
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		logger.Warn("Ignoring invalid HUB_SHUTDOWN_TIMEOUT", "value", raw, "default", fallback)
		return fallback
	}
	return d
}

func traverseComponents(dir, suffix string) []string {
	var files []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, suffix) &&
			!strings.HasPrefix(info.Name(), "._") {
			files = append(files, p)
		}
		return nil
	})
	return files
}

func loadLocalComponents() {
	var err error
	// Only leader loads local components
	root := common.Config.ConfigRoot

	// plugins
	for _, f := range traverseComponents(path.Join(root, "plugin"), ".go") {
		name := common.GetFileNameWithoutExt(f)
		if content, err := os.ReadFile(f); err == nil {
			// Update global config map
			common.SetRawConfig("plugin", name, string(content))
		}
		err = plugin.NewPlugin(f, "", name, plugin.YAEGI_PLUGIN)
		if err != nil {
			logger.Error("Failed to load plugin", "file", f, "error", err)
			// Create an error placeholder plugin to show in list
			errorPlugin := &plugin.Plugin{
				Name:   name,
				Path:   f,
				Type:   plugin.YAEGI_PLUGIN,
				Status: common.StatusError,
				Err:    err,
			}
			// Read raw config for display purposes
			if content, readErr := os.ReadFile(f); readErr == nil {
				errorPlugin.Payload = content
			}
			plugin.SetPluginErrorIfAbsent(name, errorPlugin)
		}
	}
	// Load plugin .new files
	for _, f := range traverseComponents(path.Join(root, "plugin"), ".go.new") {
		name := strings.TrimSuffix(common.GetFileNameWithoutExt(f), ".go")
		if content, err := os.ReadFile(f); err != nil {
			logger.Error("Failed to load new plugin", "file", f, "error", err)
		} else {
			plugin.SetPluginNew(name, string(content))
		}
	}

	// inputs
	for _, f := range traverseComponents(path.Join(root, "input"), ".yaml") {
		id := common.GetFileNameWithoutExt(f)
		if content, err := os.ReadFile(f); err == nil {
			// Update global config map
			common.SetRawConfig("input", id, string(content))
		}
		if inp, err := input.NewInput(f, "", id); err != nil {
			logger.Error("Failed to load new input", "file", f, "error", err)
			// Create an error placeholder input to show in list
			errorInput := &input.Input{
				Id:     id,
				Path:   f,
				Status: common.StatusError,
				Err:    err,
			}
			// Read raw config for display purposes
			if content, readErr := os.ReadFile(f); readErr == nil {
				cfg := &input.InputConfig{RawConfig: string(content)}
				errorInput.Config = cfg
			}
			project.SetInput(id, errorInput)
		} else {
			project.SetInput(id, inp)
		}
	}
	// Load input .new files
	for _, f := range traverseComponents(path.Join(root, "input"), ".yaml.new") {
		id := strings.TrimSuffix(common.GetFileNameWithoutExt(f), ".yaml")
		if content, err := os.ReadFile(f); err != nil {
			logger.Error("Failed to load new input", "file", f, "error", err)
		} else {
			project.SetInputNew(id, string(content))
		}
	}

	// outputs
	for _, f := range traverseComponents(path.Join(root, "output"), ".yaml") {
		id := common.GetFileNameWithoutExt(f)
		if content, err := os.ReadFile(f); err == nil {
			// Update global config map
			common.SetRawConfig("output", id, string(content))
		}
		if out, err := output.NewOutput(f, "", id); err != nil {
			logger.Error("Failed to load output", "file", f, "error", err)
			// Create an error placeholder output to show in list
			errorOutput := &output.Output{
				Id:     id,
				Path:   f,
				Status: common.StatusError,
				Err:    err,
			}
			// Read raw config for display purposes
			if content, readErr := os.ReadFile(f); readErr == nil {
				cfg := &output.OutputConfig{RawConfig: string(content)}
				errorOutput.Config = cfg
			}
			project.SetOutput(id, errorOutput)
		} else {
			project.SetOutput(id, out)
		}
	}
	// Load output .new files
	for _, f := range traverseComponents(path.Join(root, "output"), ".yaml.new") {
		id := strings.TrimSuffix(common.GetFileNameWithoutExt(f), ".yaml")
		if content, err := os.ReadFile(f); err != nil {
			logger.Error("Failed to load new output", "file", f, "error", err)
		} else {
			project.SetOutputNew(id, string(content))
		}
	}

	// rulesets
	for _, f := range traverseComponents(path.Join(root, "ruleset"), ".xml") {
		id := common.GetFileNameWithoutExt(f)
		// Validate and publish the same snapshot even if a file changes during startup.
		content, err := os.ReadFile(f)
		if err != nil {
			logger.Error("Failed to read ruleset", "file", f, "error", err)
			project.SetRuleset(id, rules_engine.NewInvalidRuleset(f, "", id, err))
			continue
		}
		raw := string(content)
		common.SetRawConfig("ruleset", id, raw)
		rs, err := rules_engine.NewRuleset("", raw, id)
		if err != nil {
			logger.Error("Failed to load ruleset", "file", f, "error", err)
			rs = rules_engine.NewInvalidRuleset(f, raw, id, err)
		} else {
			rs.Path = f
		}
		project.SetRuleset(id, rs)
	}
	// Load ruleset .new files
	for _, f := range traverseComponents(path.Join(root, "ruleset"), ".xml.new") {
		id := strings.TrimSuffix(common.GetFileNameWithoutExt(f), ".xml")
		if content, err := os.ReadFile(f); err != nil {
			logger.Error("Failed to load new ruleset", "file", f, "error", err)
		} else {
			project.SetRulesetNew(id, string(content))
		}
	}

	// skills (load before agents since agents reference skills)
	for _, f := range traverseComponents(path.Join(root, "skill"), ".yaml") {
		id := common.GetFileNameWithoutExt(f)
		if content, err := os.ReadFile(f); err == nil {
			common.SetRawConfig("skill", id, string(content))
		}
		if s, err := skill.NewSkill(f, "", id); err != nil {
			logger.Error("Failed to load skill", "file", f, "error", err)
			errorSkill := &skill.Skill{
				Id:     id,
				Path:   f,
				Status: common.StatusError,
				Err:    err,
			}
			if content, readErr := os.ReadFile(f); readErr == nil {
				errorSkill.RawConfig = string(content)
			}
			project.SetSkill(id, errorSkill)
		} else {
			project.SetSkill(id, s)
		}
	}
	// Load skill .new files
	for _, f := range traverseComponents(path.Join(root, "skill"), ".yaml.new") {
		id := strings.TrimSuffix(common.GetFileNameWithoutExt(f), ".yaml")
		if content, err := os.ReadFile(f); err != nil {
			logger.Error("Failed to load new skill", "file", f, "error", err)
		} else {
			project.SetSkillNew(id, string(content))
		}
	}

	// agents
	for _, f := range traverseComponents(path.Join(root, "agent"), ".yaml") {
		id := common.GetFileNameWithoutExt(f)
		if content, err := os.ReadFile(f); err == nil {
			common.SetRawConfig("agent", id, string(content))
		}
		if a, err := agent.NewAgent(f, "", id); err != nil {
			logger.Error("Failed to load agent", "file", f, "error", err)
			errorAgent := &agent.Agent{
				Id:     id,
				Path:   f,
				Status: common.StatusError,
				Err:    err,
			}
			if content, readErr := os.ReadFile(f); readErr == nil {
				errorAgent.RawConfig = string(content)
			}
			project.SetAgent(id, errorAgent)
		} else {
			project.SetAgent(id, a)
		}
	}
	// Load agent .new files
	for _, f := range traverseComponents(path.Join(root, "agent"), ".yaml.new") {
		id := strings.TrimSuffix(common.GetFileNameWithoutExt(f), ".yaml")
		if content, err := os.ReadFile(f); err != nil {
			logger.Error("Failed to load new agent", "file", f, "error", err)
		} else {
			project.SetAgentNew(id, string(content))
		}
	}

	logger.Info("Leader finished loading local components")
}

func loadLocalProjects() {
	root := common.Config.ConfigRoot
	for _, f := range traverseComponents(path.Join(root, "project"), ".yaml") {
		id := common.GetFileNameWithoutExt(f)
		// Read project content for global config map (NewProject will also update it, but we do it here for consistency)
		if content, err := os.ReadFile(f); err == nil {
			// Update global config map
			common.SetRawConfig("project", id, string(content))
		}

		if p, err := project.NewProject(f, "", id, false); err == nil {
			project.SetProject(id, p)

			// Try to restore project status from Redis based on user intention
			userWantsRunning, intentionErr := common.GetProjectUserIntention(id)

			if intentionErr != nil {
				// Redis error occurred - log warning and default to stopped
				logger.Error("Could not retrieve user intention from Redis, defaulting project to stopped",
					"project", p.Id,
					"error", intentionErr)
				p.SetProjectStatus(common.StatusStopped, nil)
			} else if userWantsRunning {
				// User wants project to be running, try to start it with retries
				logger.Info("Restoring project to running state based on user intention", "id", p.Id)

				if startErr := p.StartConverged(); startErr == nil {
					logger.Info("Successfully restored project to running state", "id", p.Id)
					common.RecordProjectOperation(common.OpTypeProjectStart, p.Id, "success", "", map[string]interface{}{
						"triggered_by": "system_restore",
						"node_id":      common.Config.LocalIP,
					})
				} else {
					logger.Error("Failed to start project during restore after convergence attempts",
						"project", p.Id,
						"error", startErr)
					common.RecordProjectOperation(common.OpTypeProjectStart, p.Id, "failed", startErr.Error(), map[string]interface{}{
						"triggered_by": "system_restore",
						"node_id":      common.Config.LocalIP,
					})
				}
			} else {
				p.SetProjectStatus(common.StatusStopped, nil)
				logger.Info("Project not intended to be running by user, defaulting to stopped", "id", p.Id)
			}
		} else {
			logger.Error("Failed to create project", "project", id, "error", err)
			// Create an error placeholder project to show in list
			errorProject := &project.Project{
				Id:     id,
				Status: common.StatusError,
				Err:    err,
			}
			// Read raw config for display purposes
			if content, readErr := os.ReadFile(f); readErr == nil {
				cfg := &project.ProjectConfig{
					RawConfig: string(content),
					Path:      f,
				}
				errorProject.Config = cfg
			}
			project.SetProject(id, errorProject)
		}
	}

	// Load project .new files
	for _, f := range traverseComponents(path.Join(root, "project"), ".yaml.new") {
		id := strings.TrimSuffix(common.GetFileNameWithoutExt(f), ".yaml")
		if content, err := os.ReadFile(f); err != nil {
			logger.Error("Failed to read new project", "project", id, "error", err)
		} else {
			project.SetProjectNew(id, string(content))
		}
	}
	logger.Info("Finished loading and start local projects", "total_projects", project.GetProjectsCount())
}

// readToken reads token from environment variable first, then from .token file, or creates one when create==true.
func readToken(create bool) (string, error) {
	// First check environment variable
	if envToken := os.Getenv("AGENTSMITH_TOKEN"); envToken != "" {
		logger.Info("Using token from environment variable")
		return strings.TrimSpace(envToken), nil
	}

	// Fallback to file-based token
	tokenPath := common.GetConfigPath(".token")
	if data, err := os.ReadFile(tokenPath); err == nil {
		return strings.TrimSpace(string(data)), nil
	} else if create {
		token := common.NewUUID()
		if err := os.WriteFile(tokenPath, []byte(token), 0600); err != nil {
			return "", err
		}
		return token, nil
	}
	return "", fmt.Errorf("token file not found")
}

// loadHubConfig loads config.yaml inside given root directory into common.Config.
func loadHubConfig(root string) error {
	// Initialize config
	common.Config = &common.HubConfig{}

	// Try to load from config file first
	cfgFile := filepath.Join(root, "config.yaml")
	if data, err := os.ReadFile(cfgFile); err == nil {
		if err := yaml.Unmarshal(data, &common.Config); err != nil {
			logger.Error("Failed to parse config.yaml", "error", err)
		}
	}

	// Override with environment variables if set
	if envRedis := os.Getenv("REDIS_HOST"); envRedis != "" {
		common.Config.Redis = envRedis
		logger.Info("Using Redis host from environment variable", "host", envRedis)
	}

	if envRedisPort := os.Getenv("REDIS_PORT"); envRedisPort != "" {
		// If REDIS_HOST is set, append port to it
		if common.Config.Redis == "" {
			common.Config.Redis = "localhost:" + envRedisPort
		} else {
			// Extract host from current Redis config and append new port
			if strings.Contains(common.Config.Redis, ":") {
				host := strings.Split(common.Config.Redis, ":")[0]
				common.Config.Redis = host + ":" + envRedisPort
			} else {
				common.Config.Redis = common.Config.Redis + ":" + envRedisPort
			}
		}
		logger.Info("Using Redis port from environment variable", "port", envRedisPort)
	}

	if envRedisPassword := os.Getenv("REDIS_PASSWORD"); envRedisPassword != "" {
		common.Config.RedisPassword = envRedisPassword
		logger.Info("Using Redis password from environment variable")
	}

	// Override SIMD configuration with environment variable if set
	if envSIMDEnabled := os.Getenv("SIMD_ENABLED"); envSIMDEnabled != "" {
		simdEnabled := strings.ToLower(envSIMDEnabled) == "true" || envSIMDEnabled == "1"
		common.Config.SIMDEnabled = simdEnabled
		logger.Info("Using SIMD enabled from environment variable", "enabled", simdEnabled)
	}

	// OIDC/OAuth2 environment overrides
	if v := os.Getenv("OIDC_ENABLED"); v != "" {
		common.Config.OIDCEnabled = strings.ToLower(v) == "true" || v == "1"
		logger.Info("Using OIDC enabled from environment variable", "enabled", common.Config.OIDCEnabled)
	}
	if v := os.Getenv("OIDC_ISSUER"); v != "" {
		common.Config.OIDCIssuer = v
		logger.Info("Using OIDC issuer from environment variable")
	}
	if v := os.Getenv("OIDC_CLIENT_ID"); v != "" {
		common.Config.OIDCClientID = v
		logger.Info("Using OIDC client_id from environment variable")
	}
	if v := os.Getenv("OIDC_USERNAME_CLAIM"); v != "" {
		common.Config.OIDCUsernameClaim = v
	}
	if v := os.Getenv("OIDC_ALLOWED_USERS"); v != "" {
		parts := strings.Split(v, ",")
		allowed := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				allowed = append(allowed, p)
			}
		}
		common.Config.OIDCAllowedUsers = allowed
	}
	if v := os.Getenv("OIDC_REDIRECT_URI"); v != "" {
		common.Config.OIDCRedirectURI = v
	}
	if v := os.Getenv("OIDC_SCOPE"); v != "" {
		common.Config.OIDCScope = v
	}

	// Set OIDC defaults and validations during config parsing
	if common.Config.OIDCEnabled {
		if common.Config.OIDCScope == "" {
			common.Config.OIDCScope = "openid profile email"
		}
		if common.Config.OIDCUsernameClaim == "" {
			common.Config.OIDCUsernameClaim = "preferred_username"
		}
		// issuer and client_id are required when OIDC is enabled
		if strings.TrimSpace(common.Config.OIDCIssuer) == "" {
			return fmt.Errorf("OIDC is enabled but OIDC_ISSUER (oidc_issuer) is not set")
		}
		if strings.TrimSpace(common.Config.OIDCClientID) == "" {
			return fmt.Errorf("OIDC is enabled but OIDC_CLIENT_ID (oidc_client_id) is not set")
		}
		// redirect_uri is required when OIDC is enabled
		if strings.TrimSpace(common.Config.OIDCRedirectURI) == "" {
			return fmt.Errorf("OIDC is enabled but OIDC_REDIRECT_URI (oidc_redirect_uri) is not set")
		}
	}

	// Set LLM environment override
	if v := os.Getenv("LLM_API_KEY"); v != "" {
		common.Config.LLMApiKey = v
	}
	if v := os.Getenv("LLM_BASE_URL"); v != "" {
		common.Config.LLMBaseURL = v
	}
	if v := os.Getenv("LLM_MODEL"); v != "" {
		common.Config.LLMModel = v
	}

	//Set config root
	common.Config.ConfigRoot = root

	// Validate Redis configuration
	if common.Config.Redis == "" {
		return fmt.Errorf("Redis host not configured. Please set REDIS_HOST environment variable or configure in config.yaml")
	}

	logger.Info("Final Redis configuration", "host", common.Config.Redis, "password_set", common.Config.RedisPassword != "")
	logger.Info("SIMD configuration", "enabled", common.Config.SIMDEnabled)

	return nil
}

// startPprofServer starts the pprof HTTP server if enabled in configuration
func startPprofServer() {
	if !common.Config.PprofEnable {
		logger.Debug("pprof server disabled in configuration")
		return
	}

	port := common.Config.PprofPort
	if port == "" {
		port = "0.0.0.0:6060" // Default pprof address
	} else if !strings.Contains(port, ":") {
		// If only port number is provided, prepend 0.0.0.0:
		port = "0.0.0.0:" + port
	}

	pprofAddr := port

	go func() {
		logger.Info("Starting pprof server", "address", pprofAddr,
			"endpoints", []string{
				fmt.Sprintf("http://%s/debug/pprof/", pprofAddr),
				fmt.Sprintf("http://%s/debug/pprof/goroutine", pprofAddr),
				fmt.Sprintf("http://%s/debug/pprof/heap", pprofAddr),
				fmt.Sprintf("http://%s/debug/pprof/profile", pprofAddr),
				fmt.Sprintf("http://%s/debug/pprof/trace", pprofAddr),
			})

		// Create a simple HTTP server for pprof
		server := &http.Server{
			Addr:    pprofAddr,
			Handler: http.DefaultServeMux, // pprof handlers are registered to DefaultServeMux
		}

		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("pprof server failed", "error", err, "address", pprofAddr)
		}
	}()

	logger.Info("pprof server enabled", "address", pprofAddr,
		"help", "Access performance profiles at http://"+pprofAddr+"/debug/pprof/")
}
