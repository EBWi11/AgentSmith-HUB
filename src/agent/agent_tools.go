package agent

import (
	"AgentSmith-HUB/local_plugin"
	"AgentSmith-HUB/plugin"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// PluginToolCount returns the number of plugin tools resolved for the agent.
func (a *Agent) PluginToolCount() int {
	return len(a.toolDefs)
}

func buildPluginToolDefinitions(cfg *AgentConfig) []ToolDefinition {
	var defs []ToolDefinition

	useAll := false
	var allowList map[string]bool

	switch v := cfg.Tools.(type) {
	case string:
		if v == "all" {
			useAll = true
		}
	case []interface{}:
		allowList = make(map[string]bool, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				allowList[s] = true
			}
		}
	case []string:
		allowList = make(map[string]bool, len(v))
		for _, s := range v {
			allowList[s] = true
		}
	case nil:
		return defs
	}

	for name, p := range plugin.GetAllPlugins() {
		if !useAll && (allowList == nil || !allowList[name]) {
			continue
		}
		if p.Err != nil {
			continue
		}

		params := p.Parameters
		if agentParams := plugin.AgentToolParameters[name]; len(agentParams) > 0 {
			params = agentParams
		}
		desc := fmt.Sprintf("Plugin: %s", name)
		if d := local_plugin.LocalPluginDesc[name]; d != "" {
			desc = d
		}
		schema := buildParametersSchema(params)
		if name == "addRule" {
			props := schema["properties"].(map[string]any)
			schema["additionalProperties"] = false
			if ids := cfg.WritableRulesets; ids != nil {
				if len(*ids) == 0 {
					continue
				}
				props["rulesetId"].(map[string]any)["enum"] = *ids
			}
			if cfg.AllowAutoApply != nil && !*cfg.AllowAutoApply {
				props["autoApply"].(map[string]any)["enum"] = []bool{false}
				desc = "Validate and stage one XML rule for human review. Omit autoApply or set it to false. Tests only preview."
			}
		}
		defs = append(defs, ToolDefinition{
			Type: "function",
			Function: FunctionDef{
				Name:        "tool_" + name,
				Description: desc,
				Parameters:  schema,
			},
		})
	}

	return defs
}

func buildParametersSchema(params []plugin.PluginParameter) map[string]interface{} {
	if len(params) == 0 {
		return map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		}
	}

	properties := make(map[string]interface{})
	var required []string

	for _, p := range params {
		propType := "string"
		switch p.Type {
		case "int", "int64", "float64":
			propType = "number"
		case "bool":
			propType = "boolean"
		}
		properties[p.Name] = map[string]interface{}{
			"type":        propType,
			"description": p.Name,
		}
		if p.Required {
			required = append(required, p.Name)
		}
	}

	schema := map[string]interface{}{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func (a *Agent) invokePlugin(ctx context.Context, name string, args map[string]any) (string, error) {
	tool := "tool_" + name
	if !slices.ContainsFunc(a.toolDefs, func(def ToolDefinition) bool { return def.Function.Name == tool }) {
		return "", fmt.Errorf("tool %q is not enabled for this agent", tool)
	}
	if name == "addRule" {
		id, _ := args["rulesetId"].(string)
		if ids := a.Config.WritableRulesets; ids != nil && !slices.Contains(*ids, strings.TrimSpace(id)) {
			return "", fmt.Errorf("ruleset %q is not writable by this agent", id)
		}
		if v := a.Config.AllowAutoApply; v != nil && !*v {
			if flag, ok := args["autoApply"]; ok && flag != false {
				return "", fmt.Errorf("automatic rule publication is disabled for this agent")
			}
			args["autoApply"] = false
		}
	}
	return executePlugin(ctx, name, args)
}

func executePlugin(ctx context.Context, name string, args map[string]interface{}) (string, error) {
	p, exists := plugin.GetPlugin(name)

	if !exists {
		return "", fmt.Errorf("plugin not found: %s", name)
	}

	paramList := p.Parameters
	if agentParams := plugin.AgentToolParameters[name]; len(agentParams) > 0 {
		paramList = agentParams
	}

	// addRule defaults to applying immediately. Reject misspellings and malformed
	// booleans rather than silently turning a requested pending change into a write.
	if name == "addRule" {
		for key, value := range args {
			switch key {
			case "rulesetId", "ruleContent":
			case "autoApply":
				if _, ok := value.(bool); !ok {
					return "", fmt.Errorf("autoApply must be a boolean")
				}
			default:
				return "", fmt.Errorf("unknown addRule argument %q", key)
			}
		}
	}
	// Build function args from the map in parameter order
	funcArgs := make([]any, len(paramList))
	count := 0
	for i, param := range paramList {
		val, ok := args[param.Name]
		if ok {
			funcArgs[i], count = val, i+1
		} else if param.Required {
			return "", fmt.Errorf("missing required argument %q", param.Name)
		}
	}
	// Variadic plugins distinguish omitted optional arguments from explicit null.
	funcArgs = funcArgs[:count]

	// Try interface+bool return first, fall back to bool-only
	if p.ReturnType == "interface{}" {
		result, ok, err := p.FuncEvalOtherContext(ctx, funcArgs...)
		if err != nil {
			return "", err
		}
		if !ok {
			return `{"result": null, "match": false}`, nil
		}
		// The plugin keeps its string return type for rulesets. A model should
		// receive the structured status directly, without a second JSON decode.
		if name == "addRule" {
			if raw, ok := result.(string); ok {
				result = json.RawMessage(raw)
			}
		}
		data, err := json.Marshal(map[string]interface{}{"result": result, "match": ok})
		return string(data), err
	}

	boolResult, err := p.FuncEvalCheckNodeContext(ctx, funcArgs...)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`{"match": %t}`, boolResult), nil
}
