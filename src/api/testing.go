package api

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/input"
	"AgentSmith-HUB/local_plugin"
	"AgentSmith-HUB/local_plugin/add_rule"
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/output"
	"AgentSmith-HUB/plugin"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"gopkg.in/yaml.v3"
)

const (
	projectTestProcessingTimeout = 90 * time.Second
	projectTestCleanupTimeout    = 5 * time.Second
)

// Helper function to return appropriate error format for ruleset APIs
func rulesetErrorResponse(isContentMode bool, success bool, errorMsg string) map[string]interface{} {
	if isContentMode {
		// /test-ruleset-content format
		return map[string]interface{}{
			"success": success,
			"error":   errorMsg,
			"results": []interface{}{},
		}
	} else {
		// /test-ruleset format (original)
		return map[string]interface{}{
			"success": success,
			"error":   errorMsg,
			"result":  nil,
		}
	}
}

func buildPluginTestArgs(data map[string]interface{}) ([]interface{}, error) {
	if len(data) == 0 {
		return nil, nil
	}

	maxIndex := -1
	indexes := make(map[int]struct{}, len(data))
	for key := range data {
		index, err := strconv.Atoi(key)
		if err != nil {
			return nil, fmt.Errorf("invalid argument index %q", key)
		}
		if index < 0 {
			return nil, fmt.Errorf("argument index must be non-negative: %d", index)
		}
		indexes[index] = struct{}{}
		if index > maxIndex {
			maxIndex = index
		}
	}

	if maxIndex+1 != len(indexes) {
		return nil, fmt.Errorf("argument indexes must be contiguous starting at 0")
	}

	args := make([]interface{}, maxIndex+1)
	for key, value := range data {
		index, _ := strconv.Atoi(key)
		args[index] = value
	}
	return args, nil
}

func testRuleset(c echo.Context) error {
	id := c.Param("id")
	var req struct {
		componentTestEvents
		Content string `json:"content,omitempty"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, rulesetErrorResponse(req.Content != "", false, "Invalid request body: "+err.Error()))
	}

	testEvents, err := req.events()
	if err != nil {
		return c.JSON(http.StatusBadRequest, rulesetErrorResponse(req.Content != "", false, err.Error()))
	}

	content := req.Content
	var isTemp bool
	if content == "" {
		if id == "" {
			return c.JSON(http.StatusBadRequest, rulesetErrorResponse(true, false, "Either ruleset ID or content must be provided"))
		}
		var status int
		content, isTemp, status, err = loadTestConfig("ruleset", id)
		if err != nil {
			return c.JSON(status, rulesetErrorResponse(false, false, err.Error()))
		}
	}

	tempRuleset, err := rules_engine.NewRulesetForTesting(content, fmt.Sprintf("temp_test_%d", time.Now().UnixNano()), "")
	if err != nil {
		return c.JSON(http.StatusBadRequest, rulesetErrorResponse(true, false, "Failed to parse ruleset: "+err.Error()))
	}

	inputCh := make(chan map[string]interface{}, len(testEvents))
	outputCh := make(chan map[string]interface{}, 100)
	tempRuleset.UpStream = map[string]*chan map[string]interface{}{"test": &inputCh}
	tempRuleset.DownStream = map[string]*chan map[string]interface{}{"test": &outputCh}
	for _, event := range testEvents {
		inputCh <- event
	}
	close(inputCh)

	defer func() {
		if stopErr := tempRuleset.StopForTesting(projectTestCleanupTimeout); stopErr != nil {
			logger.Error("Failed to stop temporary ruleset", "error", stopErr)
		}
	}()
	if err := tempRuleset.Start(); err != nil {
		return c.JSON(http.StatusInternalServerError, rulesetErrorResponse(true, false, "Failed to start ruleset: "+err.Error()))
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), rulesetTestProcessingTimeout)
	defer cancel()
	results := []map[string]interface{}{}
	ticker := time.NewTicker(componentTestPollInterval)
	defer ticker.Stop()
	var timedOut bool
collect:
	for {
		select {
		case result := <-outputCh:
			results = append(results, result)
		case <-ticker.C:
			// The worker releases each task only after publishing its results.
			if tempRuleset.GetTestProcessedCount() == int64(len(testEvents)) &&
				!tempRuleset.HasPendingTestAbsence() && tempRuleset.GetRunningTaskCount() == 0 && len(outputCh) == 0 {
				break collect
			}
		case <-ctx.Done():
			timedOut = true
			break collect
		}
	}

	runtimeErrors := tempRuleset.GetRuntimeErrors()
	response := map[string]interface{}{
		"success":        true,
		"results":        results,
		"timeout":        timedOut,
		"runtime_errors": runtimeErrors,
	}
	if isTemp {
		response["isTemp"] = true
	}
	switch {
	case timedOut:
		response["warning"] = projectTestTimeoutWarning(rulesetTestProcessingTimeout)
	case len(runtimeErrors) > 0:
		response["warning"] = "Runtime errors occurred during ruleset test. See runtime_errors for details."
	}
	return c.JSON(http.StatusOK, response)
}

func testAgent(c echo.Context) error {
	id := c.Param("id")

	var req struct {
		Data    map[string]interface{} `json:"data"`
		Content string                 `json:"content,omitempty"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Invalid request body: " + err.Error(),
			"results": []interface{}{},
		})
	}

	if req.Data == nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Input data is required",
			"results": []interface{}{},
		})
	}

	var agentContent string

	if req.Content != "" {
		agentContent = req.Content
	} else if id != "" {
		tempPath, tempExists := GetComponentPath("agent", id, true)
		if tempExists {
			content, err := ReadComponent(tempPath)
			if err == nil {
				agentContent = content
			}
		}

		if agentContent == "" {
			if raw, ok := project.GetAgentNew(id); ok {
				agentContent = raw
			} else if a, exists := project.GetAgent(id); exists {
				agentContent = a.RawConfig
			} else {
				return c.JSON(http.StatusNotFound, map[string]interface{}{
					"success": false,
					"error":   "Agent not found: " + id,
					"results": []interface{}{},
				})
			}
		}
	} else {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Either agent ID or content must be provided",
			"results": []interface{}{},
		})
	}

	tempAgent, err := agent.NewAgent("", agentContent, "temp_test_"+fmt.Sprintf("%d", time.Now().UnixNano()))
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Failed to parse agent: " + err.Error(),
			"results": []interface{}{},
		})
	}

	// Use 5-minute timeout for agent test so slow LLM/tool calls can complete.
	tempAgent.Config.Timeout = "5m"

	// Run one message through the agent and capture tool-call trace for the UI.
	// Bound the run to the request so an abandoned test stops costing LLM calls.
	result, toolCallTrace := tempAgent.ProcessMessageWithTraceContext(c.Request().Context(), req.Data)

	results := []map[string]interface{}{}
	if result != nil {
		results = append(results, result)
	}

	response := map[string]interface{}{
		"success": true,
		"results": results,
	}

	// Include full tool-call process when present (for agent test UI).
	if len(toolCallTrace) > 0 {
		response["tool_calls_trace"] = toolCallTrace
	}

	// Persist test run into Agent Logs for unified observability.
	targetAgentID := id
	if strings.TrimSpace(targetAgentID) == "" {
		// Content-mode tests still go into agent logs with a synthetic id.
		targetAgentID = tempAgent.Id
	}
	// For persistent logs, align llm map key with the stored AgentID.
	if result != nil && targetAgentID != tempAgent.Id {
		if topLlm, ok := result["llm"].(map[string]interface{}); ok {
			if agentLlm, ok := topLlm[tempAgent.Id]; ok {
				topLlm[targetAgentID] = agentLlm
				delete(topLlm, tempAgent.Id)
			}
		}
	}
	traceJSON := ""
	if len(toolCallTrace) > 0 {
		if b, e := json.Marshal(toolCallTrace); e == nil {
			traceJSON = string(b)
		}
	}
	outJSON := ""
	if result != nil {
		if b, e := json.Marshal(result); e == nil {
			outJSON = string(b)
		}
	}
	inJSON := ""
	if b, e := json.Marshal(req.Data); e == nil {
		inJSON = string(b)
	}
	errStr := ""
	if result != nil {
		if topLlm, ok := result["llm"].(map[string]interface{}); ok {
			if agentLlm, ok := topLlm[targetAgentID].(map[string]interface{}); ok {
				if v, ok := agentLlm["error"].(string); ok && v != "" {
					errStr = v
				}
			}
		}
	}
	_ = common.WriteAgentLogToRedis(common.AgentLogEntry{
		ID:                  fmt.Sprintf("%d", time.Now().UnixNano()),
		Timestamp:           time.Now(),
		NodeID:              common.GetNodeID(),
		AgentID:             targetAgentID,
		ProjectNodeSequence: tempAgent.ProjectNodeSequence,
		RawInput:            inJSON,
		RawOutput:           outJSON,
		Trace:               traceJSON,
		Error:               errStr,
		IsTest:              true,
	})

	return c.JSON(http.StatusOK, response)
}

func testPlugin(c echo.Context) error {
	// Use :id parameter for consistency with other components
	id := c.Param("id")
	if id == "" {
		// Fallback to :name for backward compatibility
		id = c.Param("name")
	}

	// Parse request body
	var req struct {
		Data    map[string]interface{} `json:"data"`
		Content string                 `json:"content,omitempty"` // Optional content for direct testing
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   "Invalid request body: " + err.Error(),
			"result":  nil,
		})
	}

	var pluginToTest *plugin.Plugin
	var tempPluginId string

	// If content is provided directly, use it (for /test-plugin-content endpoint)
	if req.Content != "" {
		// Create a temporary plugin for testing (isolated from global registry)
		tempPluginId = fmt.Sprintf("temp_test_content_%d", time.Now().UnixNano())
		tempPlugin, err := plugin.NewTestPlugin("", req.Content, tempPluginId, plugin.YAEGI_PLUGIN)
		if err != nil {
			return c.JSON(http.StatusOK, map[string]interface{}{
				"success": false,
				"error":   "Failed to create plugin: " + err.Error(),
				"result":  nil,
			})
		}

		pluginToTest = tempPlugin
	} else if id != "" {
		// Original logic to find plugin by ID (for /test-plugin/:id endpoint)
		// Check if plugin exists in memory
		p, existsInMemory := plugin.GetPlugin(id)

		// Check if plugin exists in temporary files
		tempContent, existsInTemp := plugin.GetAllPluginsNew()[id]

		if !existsInMemory && !existsInTemp {
			return c.JSON(http.StatusOK, map[string]interface{}{
				"success": false,
				"error":   "Plugin not found: " + id,
				"result":  nil,
			})
		}

		// Prioritize temporary version for testing if it exists
		if existsInTemp {
			// Use temporary version for testing (prioritize temporary version)
			tempPluginName := id + "_test_temp"
			tempPlugin, err := plugin.NewTestPlugin("", tempContent, tempPluginName, plugin.YAEGI_PLUGIN)
			if err != nil {
				return c.JSON(http.StatusOK, map[string]interface{}{
					"success": false,
					"error":   fmt.Sprintf("Plugin compilation failed: %v", err),
					"result":  nil,
				})
			}

			pluginToTest = tempPlugin
		} else if existsInMemory {
			if p.Type == plugin.YAEGI_PLUGIN {
				// Test through an isolated Yaegi instance so manual tests do not
				// mutate live interpreter state, Redis namespace, or invocation stats.
				tempPluginName := id + "_test_saved"
				tempPlugin, err := plugin.NewTestPlugin("", string(p.Payload), tempPluginName, plugin.YAEGI_PLUGIN)
				if err != nil {
					return c.JSON(http.StatusOK, map[string]interface{}{
						"success": false,
						"error":   fmt.Sprintf("Plugin compilation failed: %v", err),
						"result":  nil,
					})
				}
				pluginToTest = tempPlugin
			} else {
				// Local plugins are stateless functions and are not recorded here.
				pluginToTest = p
			}
		}
	} else {
		// Neither content nor id provided
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   "Either plugin ID or content must be provided",
			"result":  nil,
		})
	}

	defer pluginToTest.CloseTest()

	// Process parameter values, try to convert to appropriate types
	args, err := buildPluginTestArgs(req.Data)
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
			"result":  nil,
		})
	}

	// Determine plugin type and execute
	var result interface{}
	var success bool
	var errMsg string

	switch pluginToTest.Type {
	case plugin.LOCAL_PLUGIN:
		// Check if it's a boolean result plugin
		if f, ok := local_plugin.LocalPluginBoolRes[id]; ok {
			boolResult, err := f(args...)
			result = boolResult
			success = err == nil
			if err != nil {
				errMsg = fmt.Sprintf("Plugin execution failed: %v", err)
			}
		} else if f, ok := local_plugin.LocalPluginInterfaceAndBoolRes[id]; ok {
			// It's an interface result plugin
			if id == "addRule" {
				f = func(args ...any) (any, bool, error) {
					return add_rule.EvalContext(add_rule.WithCaller(c.Request().Context(), add_rule.Caller{Preview: true}), args...)
				}
			}
			interfaceResult, boolResult, err := f(args...)
			result = map[string]interface{}{
				"result":  interfaceResult,
				"success": boolResult,
			}
			success = err == nil
			if err != nil {
				errMsg = fmt.Sprintf("Plugin execution failed: %v", err)
			}
		} else {
			return c.JSON(http.StatusOK, map[string]interface{}{
				"success": false,
				"error":   "Plugin exists but function not found",
				"result":  nil,
			})
		}
	case plugin.YAEGI_PLUGIN:
		// Execute plugin based on return type
		if pluginToTest.ReturnType == "bool" {
			// For check-type plugins (bool return type), use FuncEvalCheckNode
			boolResult, err := pluginToTest.FuncEvalCheckNodeContext(c.Request().Context(), args...)
			result = boolResult
			if err != nil {
				success = false
				errMsg = fmt.Sprintf("Plugin execution failed: %v", err)
			} else {
				success = true
			}
		} else {
			// For interface{} type plugins, use FuncEvalOther
			interfaceResult, boolResult, err := pluginToTest.FuncEvalOtherContext(c.Request().Context(), args...)
			result = map[string]interface{}{
				"result":  interfaceResult,
				"success": boolResult,
			}
			if err != nil {
				success = false
				errMsg = fmt.Sprintf("Plugin execution failed: %v", err)
			} else {
				success = boolResult
			}
		}
	default:
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   "Unknown plugin type",
			"result":  nil,
		})
	}

	// Return the result
	if errMsg != "" {
		response := map[string]interface{}{
			"success": false,
			"error":   errMsg,
			"result":  result,
		}
		annotateLocalPluginTest(response, pluginToTest)
		return c.JSON(http.StatusOK, response)
	}

	response := map[string]interface{}{
		"success": success,
		"result":  result,
	}
	annotateLocalPluginTest(response, pluginToTest)
	return c.JSON(http.StatusOK, response)
}

// annotateLocalPluginTest flags that local plugin code shares process state.
func annotateLocalPluginTest(response map[string]interface{}, pluginToTest *plugin.Plugin) {
	if pluginToTest == nil || pluginToTest.Type != plugin.LOCAL_PLUGIN {
		return
	}
	response["warning"] = "Local plugins execute inside the hub process and share its state; this test is not isolated."
}

func testOutput(c echo.Context) error {
	id := c.Param("id")

	// Parse request body
	var req struct {
		Data    map[string]interface{} `json:"data"`
		Content string                 `json:"content,omitempty"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Invalid request body: " + err.Error(),
			"result":  nil,
		})
	}

	// Check if input data is provided
	if req.Data == nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Input data is required",
			"result":  nil,
		})
	}

	// Check if output exists in formal or temporary files
	var outputContent string
	var isTemp bool

	if req.Content != "" {
		outputContent = req.Content
		isTemp = true
	} else if id != "" {
		// Check if there's a temporary file first
		tempPath, tempExists := GetComponentPath("output", id, true)
		if tempExists {
			content, err := ReadComponent(tempPath)
			if err == nil {
				outputContent = content
				isTemp = true
			}
		}

		// If no temp file, check formal file
		formalPath, formalExists := GetComponentPath("output", id, false)
		if outputContent == "" {
			if !formalExists {
				// Check if output exists in memory
				out, exists := project.GetOutput(id)
				if !exists {
					// Check if output exists in new outputs
					content, ok := project.GetOutputNew(id)
					if !ok {
						return c.JSON(http.StatusNotFound, map[string]interface{}{
							"success": false,
							"error":   "Output not found: " + id,
							"result":  nil,
						})
					}
					outputContent = content
					isTemp = true
				} else {
					outputContent = out.Config.RawConfig
				}
			} else {
				content, err := ReadComponent(formalPath)
				if err != nil {
					return c.JSON(http.StatusInternalServerError, map[string]interface{}{
						"success": false,
						"error":   "Failed to read output: " + err.Error(),
						"result":  nil,
					})
				}
				outputContent = content
			}
		}
	} else {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Either output ID or content must be provided",
			"result":  nil,
		})
	}

	// Create a temporary output for testing
	testOutputID := id
	if strings.TrimSpace(testOutputID) == "" {
		testOutputID = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	// Build the same private runtime the project test uses. Start() would create
	// a real Kafka/ES/SLS/ClickHouse producer and deliver the test payload there,
	// which made "test" write into production from one endpoint but not the other.
	tempOutput, err := output.NewOutputForTesting(outputContent, "temp_test_"+testOutputID, "", nil)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Failed to parse output: " + err.Error(),
			"result":  nil,
		})
	}

	// Create channels for testing
	inputCh := make(chan map[string]interface{}, 1)
	tempOutput.UpStream["_testing"] = &inputCh
	processed := make(chan struct{})
	tempOutput.SetTestCollector(func(map[string]interface{}) { close(processed) })

	defer close(inputCh)

	// Start the output in testing mode: messages are consumed and counted but
	// never handed to a destination producer.
	err = tempOutput.StartForTesting()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{
			"success": false,
			"error":   "Failed to start output: " + err.Error(),
			"result":  nil,
		})
	}

	// Send the test data
	inputCh <- req.Data

	ctx, cancel := context.WithTimeout(c.Request().Context(), 30*time.Second)
	defer cancel()
	var processingErr error
	select {
	case <-processed:
	case <-ctx.Done():
		processingErr = ctx.Err()
	}
	produceTotal := tempOutput.GetProduceTotal()

	// Stop the output. StopForTesting resets the produce counter, so the metric
	// above has to be read first.
	stopErr := tempOutput.StopForTesting()
	if stopErr != nil {
		logger.Error("Failed to stop temporary output", "error", stopErr)
	}

	// Return the results with timeout information
	response := map[string]interface{}{
		"success": processingErr == nil && stopErr == nil,
		"isTemp":  isTemp,
		"metrics": map[string]interface{}{
			"produceTotal": produceTotal,
		},
		"outputType": string(tempOutput.Type),
		"timeout":    errors.Is(processingErr, context.DeadlineExceeded),
		// The test runtime never contacts the destination, so a successful result
		// only proves the payload was accepted and processed by this output.
		"dryRun": true,
		"notice": "Test runs do not deliver to the destination. Start a project to verify real delivery.",
	}

	if processingErr != nil {
		response["error"] = "Output test did not finish: " + processingErr.Error()
	} else if stopErr != nil {
		response["error"] = "Output test cleanup failed: " + stopErr.Error()
	}

	return c.JSON(http.StatusOK, response)
}

// Helper function to return appropriate error format based on call mode
func projectErrorResponse(isContentMode bool, httpStatus int, success bool, errorMsg string) map[string]interface{} {
	if isContentMode {
		// /test-project-content format
		return map[string]interface{}{
			"success": success,
			"error":   errorMsg,
			"outputs": map[string][]map[string]interface{}{},
		}
	} else {
		// /test-project format
		return map[string]interface{}{
			"success": success,
			"error":   errorMsg,
			"result":  nil,
		}
	}
}

func projectTestTimeoutWarning(timeout time.Duration) string {
	return fmt.Sprintf("Test timed out after %s. Results may be incomplete.", timeout)
}

func normalizeProjectTestInputNode(raw string, requirePrefix bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("input node is required")
	}

	prefix, name, prefixed := strings.Cut(raw, ".")
	if !prefixed && !requirePrefix {
		return raw, nil
	}
	if strings.EqualFold(prefix, "input") && strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name), nil
	}

	return "", fmt.Errorf("invalid input node format. Expected 'input.name'")
}

func testProject(c echo.Context) error {
	id := c.Param("id")
	inputNodeFromURL := c.Param("inputNode")
	isContentMode := inputNodeFromURL != ""
	var req struct {
		componentTestEvents
		InputNode string `json:"input_node,omitempty"`
		Content   string `json:"content,omitempty"`
	}
	fail := func(status int, message string) error {
		return c.JSON(status, projectErrorResponse(isContentMode, status, false, message))
	}
	if err := c.Bind(&req); err != nil {
		return fail(http.StatusBadRequest, "Invalid request body: "+err.Error())
	}
	events, err := req.events()
	if err != nil {
		return fail(http.StatusBadRequest, err.Error())
	}

	inputNode := req.InputNode
	content := req.Content
	isTemp := isContentMode
	if isContentMode {
		inputNode = inputNodeFromURL
		if strings.TrimSpace(content) == "" {
			return fail(http.StatusBadRequest, "Project content is required")
		}
	} else {
		var status int
		content, isTemp, status, err = loadTestConfig("project", id)
		if err != nil {
			return fail(status, err.Error())
		}
	}
	inputName, err := normalizeProjectTestInputNode(inputNode, !isContentMode)
	if err != nil {
		return fail(http.StatusBadRequest, err.Error())
	}

	testID := fmt.Sprintf("test_%s_%d", id, time.Now().UnixNano())
	p, hasDraftDependency, err := newProjectTestRuntime(content, testID)
	if err != nil {
		return fail(http.StatusBadRequest, "Failed to parse project: "+err.Error())
	}

	var inputPNS string
	for _, node := range p.FlowNodes {
		if node.FromType == "INPUT" && node.FromID == inputName {
			inputPNS = node.FromPNS
			break
		}
	}
	if inputPNS == "" {
		return fail(http.StatusBadRequest, "Input node not found in project: "+inputName)
	}

	var resultsMu sync.Mutex
	outputResults := make(map[string][]map[string]interface{})
	err = p.StartForTesting(func(initialized *project.Project) error {
		for _, out := range initialized.GetProjectOutputs() {
			id := out.Id
			outputResults[id] = []map[string]interface{}{}
			out.SetTestCollector(func(msg map[string]interface{}) {
				resultsMu.Lock()
				outputResults[id] = append(outputResults[id], msg)
				resultsMu.Unlock()
			})
		}
		return nil
	})
	if err != nil {
		return fail(http.StatusBadRequest, "Failed to start project: "+err.Error())
	}
	defer func() {
		if err := p.StopForTesting(projectTestCleanupTimeout); err != nil {
			logger.Error("Failed to stop test project", "project", testID, "error", err)
		}
	}()

	testInput := p.GetProjectInputs()[inputPNS]
	if testInput == nil || testInput.DownstreamCount() == 0 {
		return fail(http.StatusBadRequest, "Input node has no downstream connections")
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), projectTestProcessingTimeout)
	defer cancel()

	timedOut := false
	for _, event := range events {
		if !testInput.ProcessTestDataContext(ctx, event) {
			if ctx.Err() == nil {
				return fail(http.StatusInternalServerError, "Failed to inject project test event")
			}
			timedOut = true
			break
		}
		// Finish each event before injecting the next, including when paths merge.
		if !p.WaitForTestEvents(ctx) {
			timedOut = true
			break
		}
	}
	if !timedOut {
		timedOut = !waitForTestIdle(ctx, p.HasPendingTestWork)
	}

	runtimeErrors := []string{}
	for _, rs := range p.GetProjectRulesets() {
		for _, message := range rs.GetRuntimeErrors() {
			runtimeErrors = append(runtimeErrors, rs.RulesetID+": "+message)
		}
	}
	sort.Strings(runtimeErrors)

	resultsMu.Lock()
	snapshot := make(map[string][]map[string]interface{}, len(outputResults))
	for id, results := range outputResults {
		snapshot[id] = slices.Clone(results)
	}
	resultsMu.Unlock()

	response := map[string]interface{}{
		"success":        true,
		"outputs":        snapshot,
		"timeout":        timedOut,
		"isTemp":         isTemp || hasDraftDependency,
		"runtime_errors": runtimeErrors,
	}
	if !isContentMode {
		response["inputNode"] = req.InputNode
	}
	if timedOut {
		response["warning"] = projectTestTimeoutWarning(projectTestProcessingTimeout)
	}
	return c.JSON(http.StatusOK, response)
}

func getProjectInputs(c echo.Context) error {
	id := c.Param("id")
	var content string
	isTemp := c.Request().Method == http.MethodPost
	fail := func(status int, message string) error {
		return c.JSON(status, map[string]interface{}{"success": false, "error": message})
	}
	if isTemp {
		var req struct {
			Content string `json:"content"`
		}
		if err := c.Bind(&req); err != nil {
			return fail(http.StatusBadRequest, "Invalid request body: "+err.Error())
		}
		content = req.Content
	} else {
		var status int
		var err error
		content, isTemp, status, err = loadTestConfig("project", id)
		if err != nil {
			return fail(status, err.Error())
		}
	}
	p, _, err := newProjectTestRuntime(content, "test_inputs")
	if err != nil {
		return fail(http.StatusBadRequest, "Failed to parse project: "+err.Error())
	}

	inputs := []map[string]string{}
	seen := make(map[string]bool)
	for _, node := range p.FlowNodes {
		if node.FromType == "INPUT" && !seen[node.FromID] {
			seen[node.FromID] = true
			inputs = append(inputs, map[string]string{"id": "input." + node.FromID, "name": node.FromID, "type": "virtual"})
		}
	}
	sort.Slice(inputs, func(i, j int) bool { return inputs[i]["name"] < inputs[j]["name"] })
	return c.JSON(http.StatusOK, map[string]interface{}{"success": true, "isTemp": isTemp, "inputs": inputs})
}

func connectCheck(c echo.Context) error {
	componentType := c.Param("type")
	id := c.Param("id")

	// Normalize component type (accept both singular and plural forms)
	normalizedType := componentType
	if componentType == "input" {
		normalizedType = "inputs"
	} else if componentType == "output" {
		normalizedType = "outputs"
	} else {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid component type. Must be 'input', 'inputs', 'output', or 'outputs'",
		})
	}

	// Check if this is a POST request with custom configuration
	if c.Request().Method == "POST" {
		return connectCheckWithConfig(c, normalizedType, id)
	}

	// Check input component client connection
	if normalizedType == "inputs" {
		tempContent, existsNew := project.GetInputNew(id)
		inputComp, exists := project.GetInput(id)

		if !existsNew && !exists {
			return c.JSON(http.StatusNotFound, map[string]string{
				"error": "Input component not found",
			})
		}

		var connectivityResult map[string]interface{}
		var isTemp bool

		// If the input has pending changes, use the temporary configuration for testing
		if existsNew {
			// Create a temporary input instance for testing
			tempInput, err := input.NewInput("", tempContent, "temp_test_"+id)
			if err != nil {
				return c.JSON(http.StatusBadRequest, map[string]interface{}{
					"status":  "error",
					"message": "Failed to create temporary input for testing: " + err.Error(),
					"details": map[string]interface{}{
						"client_type":       "",
						"connection_status": "configuration_error",
						"connection_info":   map[string]interface{}{},
						"connection_errors": []map[string]interface{}{
							{"message": "Failed to parse pending configuration: " + err.Error(), "severity": "error"},
						},
					},
				})
			}

			// Test connectivity using the temporary input
			connectivityResult = tempInput.CheckConnectivity()
			isTemp = true

			// Clean up the temporary input (stop it if it was started)
			if stopErr := tempInput.Stop(); stopErr != nil {
				logger.Error("Failed to stop temporary input after connectivity test", "id", id, "error", stopErr)
			}
		} else {
			// Use the existing input component
			connectivityResult = inputComp.CheckConnectivity()
			isTemp = false
		}

		// Add metadata to indicate if this was tested with pending changes
		if connectivityResult == nil {
			connectivityResult = map[string]interface{}{
				"status":  "error",
				"message": "Connection check failed",
				"details": map[string]interface{}{
					"client_type":       "",
					"connection_status": "unknown",
					"connection_info":   map[string]interface{}{},
					"connection_errors": []map[string]interface{}{
						{"message": "Unknown error during connectivity check", "severity": "error"},
					},
				},
			}
		}

		// Add indicator for temporary configuration testing
		connectivityResult["isTemp"] = isTemp
		if isTemp {
			// Enhance the message to indicate this was tested with pending changes
			if originalMessage, ok := connectivityResult["message"].(string); ok {
				connectivityResult["message"] = originalMessage + " (tested with pending changes)"
			}
		}

		return c.JSON(http.StatusOK, connectivityResult)
	} else if normalizedType == "outputs" {
		tempContent, existsNew := project.GetOutputNew(id)
		outputComp, exists := project.GetOutput(id)

		if !existsNew && !exists {
			return c.JSON(http.StatusNotFound, map[string]string{
				"error": "Output component not found",
			})
		}

		var connectivityResult map[string]interface{}
		var isTemp bool

		// If the output has pending changes, use the temporary configuration for testing
		if existsNew {
			// Create a temporary output instance for testing
			tempOutput, err := output.NewOutput("", tempContent, "temp_test_"+id)
			if err != nil {
				return c.JSON(http.StatusBadRequest, map[string]interface{}{
					"status":  "error",
					"message": "Failed to create temporary output for testing: " + err.Error(),
					"details": map[string]interface{}{
						"client_type":       "",
						"connection_status": "configuration_error",
						"connection_info":   map[string]interface{}{},
						"connection_errors": []map[string]interface{}{
							{"message": "Failed to parse pending configuration: " + err.Error(), "severity": "error"},
						},
					},
				})
			}

			// Test connectivity using the temporary output
			connectivityResult = tempOutput.CheckConnectivity()
			isTemp = true

			// Clean up the temporary output (stop it if it was started)
			if stopErr := tempOutput.Stop(); stopErr != nil {
				logger.Error("Failed to stop temporary output after connectivity test", "id", id, "error", stopErr)
			}
		} else {
			// Use the existing output component
			connectivityResult = outputComp.CheckConnectivity()
			isTemp = false
		}

		// Add metadata to indicate if this was tested with pending changes
		if connectivityResult == nil {
			connectivityResult = map[string]interface{}{
				"status":  "error",
				"message": "Connection check failed",
				"details": map[string]interface{}{
					"client_type":       "",
					"connection_status": "unknown",
					"connection_info":   map[string]interface{}{},
					"connection_errors": []map[string]interface{}{
						{"message": "Unknown error during connectivity check", "severity": "error"},
					},
				},
			}
		}

		// Add indicator for temporary configuration testing
		connectivityResult["isTemp"] = isTemp
		if isTemp {
			// Enhance the message to indicate this was tested with pending changes
			if originalMessage, ok := connectivityResult["message"].(string); ok {
				connectivityResult["message"] = originalMessage + " (tested with pending changes)"
			}
		}

		return c.JSON(http.StatusOK, connectivityResult)
	}

	return c.JSON(http.StatusInternalServerError, map[string]string{
		"error": "Unknown error occurred",
	})
}

func getProjectComponents(c echo.Context) error {
	id := c.Param("id")

	// Use the applied graph when the project is loaded.
	if existingProj, exists := project.GetProject(id); exists {
		result := extractComponentsFromProject(existingProj)
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":         true,
			"isTemp":          false,
			"totalComponents": result["totalComponents"],
			"componentCounts": result["componentCounts"],
			"components":      result["components"],
		})
	}

	// Check if project exists in pending changes
	var projectContent string
	var isTemp bool

	if tempContent, hasTemp := project.GetProjectNew(id); hasTemp {
		projectContent = tempContent
		isTemp = true
	} else {
		// Try to read from file system
		formalPath, formalExists := GetComponentPath("project", id, false)
		if !formalExists {
			return c.JSON(http.StatusNotFound, map[string]interface{}{
				"success": false,
				"error":   "Project not found: " + id,
			})
		}

		content, err := ReadComponent(formalPath)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{
				"success": false,
				"error":   "Failed to read project: " + err.Error(),
			})
		}
		projectContent = content
		isTemp = false
	}

	// Parse configuration directly without creating a temporary project
	result, err := parseProjectComponentsDirect(projectContent)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Failed to parse project: " + err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"success":         true,
		"isTemp":          isTemp,
		"totalComponents": result["totalComponents"],
		"componentCounts": result["componentCounts"],
		"components":      result["components"],
	})
}

// extractComponentsFromProject extracts component information from an existing project
func extractComponentsFromProject(proj *project.Project) map[string]interface{} {
	componentCounts := map[string]int{
		"inputs":   0,
		"outputs":  0,
		"rulesets": 0,
		"agents":   0,
	}

	components := map[string][]string{
		"inputs":   {},
		"outputs":  {},
		"rulesets": {},
		"agents":   {},
	}

	// Extract unique component names from the applied graph.
	inputNames := make(map[string]bool)
	outputNames := make(map[string]bool)
	rulesetNames := make(map[string]bool)
	agentNames := make(map[string]bool)

	for _, node := range proj.BackUpFlowNodes {
		if node.FromType == "INPUT" {
			inputNames[node.FromID] = true
		}
		if node.FromType == "OUTPUT" {
			outputNames[node.FromID] = true
		}
		if node.FromType == "RULESET" {
			rulesetNames[node.FromID] = true
		}
		if node.FromType == "AGENT" {
			agentNames[node.FromID] = true
		}

		if node.ToType == "INPUT" {
			inputNames[node.ToID] = true
		}
		if node.ToType == "OUTPUT" {
			outputNames[node.ToID] = true
		}
		if node.ToType == "RULESET" {
			rulesetNames[node.ToID] = true
		}
		if node.ToType == "AGENT" {
			agentNames[node.ToID] = true
		}
	}

	// Convert to sorted slices
	for name := range inputNames {
		components["inputs"] = append(components["inputs"], name)
	}
	for name := range outputNames {
		components["outputs"] = append(components["outputs"], name)
	}
	for name := range rulesetNames {
		components["rulesets"] = append(components["rulesets"], name)
	}
	for name := range agentNames {
		components["agents"] = append(components["agents"], name)
	}

	// Sort component lists
	sort.Strings(components["inputs"])
	sort.Strings(components["outputs"])
	sort.Strings(components["rulesets"])
	sort.Strings(components["agents"])

	// Update counts
	componentCounts["inputs"] = len(components["inputs"])
	componentCounts["outputs"] = len(components["outputs"])
	componentCounts["rulesets"] = len(components["rulesets"])
	componentCounts["agents"] = len(components["agents"])

	totalComponents := componentCounts["inputs"] + componentCounts["outputs"] + componentCounts["rulesets"] + componentCounts["agents"]

	return map[string]interface{}{
		"totalComponents": totalComponents,
		"componentCounts": componentCounts,
		"components":      components,
	}
}

// parseProjectComponentsDirect parses project configuration and extracts component information without creating a project instance
func parseProjectComponentsDirect(projectContent string) (map[string]interface{}, error) {
	// Parse the YAML content directly
	var cfg project.ProjectConfig
	if err := yaml.Unmarshal([]byte(projectContent), &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	if strings.TrimSpace(cfg.Content) == "" {
		return nil, fmt.Errorf("project content cannot be empty")
	}

	// Parse content to extract component information
	lines := strings.Split(cfg.Content, "\n")

	inputNames := make(map[string]bool)
	outputNames := make(map[string]bool)
	rulesetNames := make(map[string]bool)
	agentNames := make(map[string]bool)

	for i, line := range lines {
		actualLineNum := i + 1
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Skip comment lines
		if strings.HasPrefix(line, "#") {
			continue
		}

		// Parse arrow format: ->
		parts := strings.Split(line, "->")
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid line format at line %d: %s", actualLineNum, line)
		}

		from := strings.TrimSpace(parts[0])
		to := strings.TrimSpace(parts[1])

		// Parse node types
		fromType, fromID := parseNodeDirect(from)
		toType, toID := parseNodeDirect(to)

		if fromType == "" || toType == "" {
			return nil, fmt.Errorf("invalid node format at line %d: %s -> %s", actualLineNum, from, to)
		}

		// Collect component names
		switch fromType {
		case "INPUT":
			inputNames[fromID] = true
		case "OUTPUT":
			outputNames[fromID] = true
		case "RULESET":
			rulesetNames[fromID] = true
		case "AGENT":
			agentNames[fromID] = true
		}

		switch toType {
		case "INPUT":
			inputNames[toID] = true
		case "OUTPUT":
			outputNames[toID] = true
		case "RULESET":
			rulesetNames[toID] = true
		case "AGENT":
			agentNames[toID] = true
		}
	}

	// Convert to sorted slices
	components := map[string][]string{
		"inputs":   {},
		"outputs":  {},
		"rulesets": {},
		"agents":   {},
	}

	for name := range inputNames {
		components["inputs"] = append(components["inputs"], name)
	}
	for name := range outputNames {
		components["outputs"] = append(components["outputs"], name)
	}
	for name := range rulesetNames {
		components["rulesets"] = append(components["rulesets"], name)
	}
	for name := range agentNames {
		components["agents"] = append(components["agents"], name)
	}

	// Sort component lists
	sort.Strings(components["inputs"])
	sort.Strings(components["outputs"])
	sort.Strings(components["rulesets"])
	sort.Strings(components["agents"])

	// Calculate counts
	componentCounts := map[string]int{
		"inputs":   len(components["inputs"]),
		"outputs":  len(components["outputs"]),
		"rulesets": len(components["rulesets"]),
		"agents":   len(components["agents"]),
	}

	totalComponents := componentCounts["inputs"] + componentCounts["outputs"] + componentCounts["rulesets"] + componentCounts["agents"]

	return map[string]interface{}{
		"totalComponents": totalComponents,
		"componentCounts": componentCounts,
		"components":      components,
	}, nil
}

// connectCheckWithConfig performs connectivity check using custom configuration
func connectCheckWithConfig(c echo.Context, normalizedType, id string) error {
	// Parse request body to get configuration
	var req struct {
		Raw string `json:"raw"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid request body: " + err.Error(),
		})
	}

	if req.Raw == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Configuration content is required",
		})
	}

	// Generate unique test ID to avoid conflicts
	testId := fmt.Sprintf("temp_connect_test_%s_%d", id, time.Now().UnixNano())

	if normalizedType == "inputs" {
		// Create a temporary input instance for testing
		tempInput, err := input.NewInput("", req.Raw, testId)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{
				"status":  "error",
				"message": "Failed to create temporary input for testing: " + err.Error(),
				"details": map[string]interface{}{
					"client_type":       "",
					"connection_status": "configuration_error",
					"connection_info":   map[string]interface{}{},
					"connection_errors": []map[string]interface{}{
						{"message": "Failed to parse configuration: " + err.Error(), "severity": "error"},
					},
				},
			})
		}

		// Test connectivity using the temporary input
		connectivityResult := tempInput.CheckConnectivity()

		// Clean up the temporary input (stop it if it was started)
		if stopErr := tempInput.Stop(); stopErr != nil {
			logger.Error("Failed to stop temporary input after connectivity test", "id", testId, "error", stopErr)
		}

		// Add metadata to indicate this was tested with custom configuration
		if connectivityResult == nil {
			connectivityResult = map[string]interface{}{
				"status":  "error",
				"message": "Connection check failed",
				"details": map[string]interface{}{
					"client_type":       "",
					"connection_status": "unknown",
					"connection_info":   map[string]interface{}{},
					"connection_errors": []map[string]interface{}{
						{"message": "Unknown error during connectivity check", "severity": "error"},
					},
				},
			}
		}

		// Add indicator for custom configuration testing
		connectivityResult["isTemp"] = true
		if originalMessage, ok := connectivityResult["message"].(string); ok {
			connectivityResult["message"] = originalMessage + " (tested with custom configuration)"
		}

		return c.JSON(http.StatusOK, connectivityResult)

	} else if normalizedType == "outputs" {
		// Create a temporary output instance for testing
		tempOutput, err := output.NewOutput("", req.Raw, testId)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{
				"status":  "error",
				"message": "Failed to create temporary output for testing: " + err.Error(),
				"details": map[string]interface{}{
					"client_type":       "",
					"connection_status": "configuration_error",
					"connection_info":   map[string]interface{}{},
					"connection_errors": []map[string]interface{}{
						{"message": "Failed to parse configuration: " + err.Error(), "severity": "error"},
					},
				},
			})
		}

		// Test connectivity using the temporary output
		connectivityResult := tempOutput.CheckConnectivity()

		// Clean up the temporary output (stop it if it was started)
		if stopErr := tempOutput.Stop(); stopErr != nil {
			logger.Error("Failed to stop temporary output after connectivity test", "id", testId, "error", stopErr)
		}

		// Add metadata to indicate this was tested with custom configuration
		if connectivityResult == nil {
			connectivityResult = map[string]interface{}{
				"status":  "error",
				"message": "Connection check failed",
				"details": map[string]interface{}{
					"client_type":       "",
					"connection_status": "unknown",
					"connection_info":   map[string]interface{}{},
					"connection_errors": []map[string]interface{}{
						{"message": "Unknown error during connectivity check", "severity": "error"},
					},
				},
			}
		}

		// Add indicator for custom configuration testing
		connectivityResult["isTemp"] = true
		if originalMessage, ok := connectivityResult["message"].(string); ok {
			connectivityResult["message"] = originalMessage + " (tested with custom configuration)"
		}

		return c.JSON(http.StatusOK, connectivityResult)
	}

	return c.JSON(http.StatusInternalServerError, map[string]string{
		"error": "Unknown error occurred",
	})
}

// getProjectComponentSequences returns project node sequences for each component in the project
// Optimized: directly extracts PNS from existing projects or parses configuration without creating temporary projects
func getProjectComponentSequences(c echo.Context) error {
	id := c.Param("id")

	// Use the applied graph when the project is loaded.
	if existingProj, exists := project.GetProject(id); exists {
		result := extractSequencesFromProject(existingProj)
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": true,
			"isTemp":  false,
			"data":    result,
		})
	}

	// Check if project exists in pending changes
	var projectContent string
	var isTemp bool

	if tempContent, hasTemp := project.GetProjectNew(id); hasTemp {
		projectContent = tempContent
		isTemp = true
	} else {
		// Try to read from file system
		formalPath, formalExists := GetComponentPath("project", id, false)
		if !formalExists {
			return c.JSON(http.StatusNotFound, map[string]interface{}{
				"success": false,
				"error":   "Project not found: " + id,
			})
		}

		content, err := ReadComponent(formalPath)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]interface{}{
				"success": false,
				"error":   "Failed to read project: " + err.Error(),
			})
		}
		projectContent = content
		isTemp = false
	}

	// Parse configuration directly without creating a temporary project
	result, err := parseProjectSequencesDirect(projectContent)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "Failed to parse project: " + err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"success": true,
		"isTemp":  isTemp,
		"data":    result,
	})
}

// extractSequencesFromProject extracts sequence information from an existing project
func extractSequencesFromProject(proj *project.Project) map[string]map[string][]string {
	result := map[string]map[string][]string{
		"input":   make(map[string][]string),
		"output":  make(map[string][]string),
		"ruleset": make(map[string][]string),
		"agent":   make(map[string][]string),
	}

	// Collect all PNS sequences from FlowNodes
	allSequences := make(map[string]map[string]map[string]bool) // componentType -> componentId -> set of sequences

	// Process each FlowNode to extract PNS information
	for _, node := range proj.BackUpFlowNodes {
		// Extract FROM component sequences
		fromType := strings.ToLower(node.FromType)
		fromId := node.FromID
		fromPNS := node.FromPNS

		// Remove TEST_ prefix if present (testing mode)
		if strings.HasPrefix(fromPNS, "TEST_") {
			fromPNS = strings.TrimPrefix(fromPNS, "TEST_"+proj.Id+"_")
		}

		if fromType == "input" || fromType == "output" || fromType == "ruleset" || fromType == "agent" {
			if allSequences[fromType] == nil {
				allSequences[fromType] = make(map[string]map[string]bool)
			}
			if allSequences[fromType][fromId] == nil {
				allSequences[fromType][fromId] = make(map[string]bool)
			}
			allSequences[fromType][fromId][fromPNS] = true
		}

		// Extract TO component sequences
		toType := strings.ToLower(node.ToType)
		toId := node.ToID
		toPNS := node.ToPNS

		// Remove TEST_ prefix if present (testing mode)
		if strings.HasPrefix(toPNS, "TEST_") {
			toPNS = strings.TrimPrefix(toPNS, "TEST_"+proj.Id+"_")
		}

		if toType == "input" || toType == "output" || toType == "ruleset" || toType == "agent" {
			if allSequences[toType] == nil {
				allSequences[toType] = make(map[string]map[string]bool)
			}
			if allSequences[toType][toId] == nil {
				allSequences[toType][toId] = make(map[string]bool)
			}
			allSequences[toType][toId][toPNS] = true
		}
	}

	// Convert sets to sorted slices for each component
	for componentType, components := range allSequences {
		for componentId, sequences := range components {
			// Convert set to sorted slice
			sequenceList := make([]string, 0, len(sequences))
			for seq := range sequences {
				sequenceList = append(sequenceList, seq)
			}
			sort.Strings(sequenceList)
			result[componentType][componentId] = sequenceList
		}
	}

	return result
}

// parseProjectSequencesDirect parses project configuration and extracts sequences without creating a project instance
func parseProjectSequencesDirect(projectContent string) (map[string]map[string][]string, error) {
	// Parse the YAML content directly
	var cfg project.ProjectConfig
	if err := yaml.Unmarshal([]byte(projectContent), &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	if strings.TrimSpace(cfg.Content) == "" {
		return nil, fmt.Errorf("project content cannot be empty")
	}

	// Parse content to build flow graph
	lines := strings.Split(cfg.Content, "\n")
	var flowNodes []project.FlowNode

	for i, line := range lines {
		actualLineNum := i + 1
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Skip comment lines
		if strings.HasPrefix(line, "#") {
			continue
		}

		// Parse arrow format: ->
		parts := strings.Split(line, "->")
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid line format at line %d: %s", actualLineNum, line)
		}

		from := strings.TrimSpace(parts[0])
		to := strings.TrimSpace(parts[1])

		// Parse node types
		fromType, fromID := parseNodeDirect(from)
		toType, toID := parseNodeDirect(to)

		if fromType == "" || toType == "" {
			return nil, fmt.Errorf("invalid node format at line %d: %s -> %s", actualLineNum, from, to)
		}

		// Validate flow rules
		if toType == "INPUT" {
			return nil, fmt.Errorf("INPUT node %q cannot be a destination at line %d", to, actualLineNum)
		}

		if fromType == "OUTPUT" {
			return nil, fmt.Errorf("OUTPUT node %q cannot be a source at line %d", from, actualLineNum)
		}

		tmpNode := project.FlowNode{
			FromType: fromType,
			FromID:   fromID,
			ToID:     toID,
			ToType:   toType,
			Content:  line,
		}

		flowNodes = append(flowNodes, tmpNode)
	}

	// Build PNS for each node
	buildPNSDirect(flowNodes)

	// Extract sequences using the same logic as extractSequencesFromProject
	result := map[string]map[string][]string{
		"input":   make(map[string][]string),
		"output":  make(map[string][]string),
		"ruleset": make(map[string][]string),
		"agent":   make(map[string][]string),
	}

	allSequences := make(map[string]map[string]map[string]bool)

	for _, node := range flowNodes {
		// Process FROM component
		fromType := strings.ToLower(node.FromType)
		fromId := node.FromID
		fromPNS := node.FromPNS

		if fromType == "input" || fromType == "output" || fromType == "ruleset" || fromType == "agent" {
			if allSequences[fromType] == nil {
				allSequences[fromType] = make(map[string]map[string]bool)
			}
			if allSequences[fromType][fromId] == nil {
				allSequences[fromType][fromId] = make(map[string]bool)
			}
			allSequences[fromType][fromId][fromPNS] = true
		}

		// Process TO component
		toType := strings.ToLower(node.ToType)
		toId := node.ToID
		toPNS := node.ToPNS

		if toType == "input" || toType == "output" || toType == "ruleset" || toType == "agent" {
			if allSequences[toType] == nil {
				allSequences[toType] = make(map[string]map[string]bool)
			}
			if allSequences[toType][toId] == nil {
				allSequences[toType][toId] = make(map[string]bool)
			}
			allSequences[toType][toId][toPNS] = true
		}
	}

	// Convert to final format
	for componentType, components := range allSequences {
		for componentId, sequences := range components {
			sequenceList := make([]string, 0, len(sequences))
			for seq := range sequences {
				sequenceList = append(sequenceList, seq)
			}
			sort.Strings(sequenceList)
			result[componentType][componentId] = sequenceList
		}
	}

	return result, nil
}

// parseNodeDirect splits "TYPE.name" into ("TYPE", "name")
func parseNodeDirect(s string) (string, string) {
	parts := strings.SplitN(s, ".", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return strings.ToUpper(strings.TrimSpace(parts[0])), strings.TrimSpace(parts[1])
}

// buildPNSDirect builds ProjectNodeSequence for flow nodes
func buildPNSDirect(flowNodes []project.FlowNode) {
	project.AssignFlowNodePNS(flowNodes, "")
}
