package api

import (
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/project"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	rulesetTestProcessingTimeout = 30 * time.Second
	componentTestPollInterval    = 25 * time.Millisecond
)

type componentTestEvents struct {
	Data  interface{}              `json:"data"`
	Datas []map[string]interface{} `json:"datas,omitempty"`
}

func (req componentTestEvents) events() ([]map[string]interface{}, error) {
	var events []map[string]interface{}
	switch data := req.Data.(type) {
	case map[string]interface{}:
		events = append(events, data)
	case []interface{}:
		for i, item := range data {
			event, ok := item.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("data[%d] must be an object", i)
			}
			events = append(events, event)
		}
	case nil:
	default:
		return nil, fmt.Errorf("`data` must be an object or array of objects")
	}
	for _, event := range req.Datas {
		if event != nil {
			events = append(events, event)
		}
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("Input data is required (use `data` or `datas`)")
	}
	return events, nil
}

// loadTestConfig uses the same configuration precedence for all test entry points.
func loadTestConfig(kind, id string) (raw string, draft bool, status int, err error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return "", false, http.StatusBadRequest, fmt.Errorf("Invalid %s ID: %q", kind, id)
	}
	read := func(path string, draft bool) (string, bool, int, error) {
		content, err := ReadComponent(path)
		if err != nil {
			return "", false, http.StatusInternalServerError, fmt.Errorf("Failed to read %s: %w", kind, err)
		}
		return content, draft, http.StatusOK, nil
	}

	if common.Config != nil && common.Config.ConfigRoot != "" {
		if path, exists := GetComponentPath(kind, id, true); exists {
			return read(path, true)
		}
	}

	getDraft := map[string]func(string) (string, bool){
		"project": project.GetProjectNew,
		"ruleset": project.GetRulesetNew,
		"input":   project.GetInputNew,
		"output":  project.GetOutputNew,
		"agent":   project.GetAgentNew,
	}[kind]
	if content, ok := getDraft(id); ok {
		return content, true, http.StatusOK, nil
	}

	if common.Config != nil && common.Config.ConfigRoot != "" {
		if path, exists := GetComponentPath(kind, id, false); exists {
			return read(path, false)
		}
	}
	if content, ok := project.RegisteredComponentConfig(kind, id); ok {
		return content, false, http.StatusOK, nil
	}
	return "", false, http.StatusNotFound, fmt.Errorf("%s not found: %s", kind, id)
}

func newProjectTestRuntime(content, id string) (*project.Project, bool, error) {
	componentConfigs := make(map[[2]string]string)
	hasDraftDependency := false
	p, err := project.NewProjectForTesting(content, id, func(kind, id string) (string, error) {
		key := [2]string{kind, id}
		if raw, exists := componentConfigs[key]; exists {
			return raw, nil
		}
		raw, draft, _, err := loadTestConfig(kind, id)
		if err == nil {
			componentConfigs[key] = raw
			hasDraftDependency = hasDraftDependency || draft
		}
		return raw, err
	})
	return p, hasDraftDependency, err
}

func waitForTestIdle(ctx context.Context, pending func() bool) bool {
	ticker := time.NewTicker(componentTestPollInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if !pending() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
	return false
}
