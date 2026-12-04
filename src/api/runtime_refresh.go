package api

import (
	"AgentSmith-HUB/logger"
	"AgentSmith-HUB/project"
	"errors"
	"sort"
)

func refreshAffectedProjectsForComponentChange(componentType, componentID string, affectedProjects []string, source string, recordOperation bool) {
	projectIDs := append([]string(nil), affectedProjects...)
	sort.Strings(projectIDs)

	for _, projectID := range projectIDs {
		p, ok := project.GetProject(projectID)
		if !ok {
			continue
		}

		switch componentType {
		case "ruleset":
			err := p.HotReloadRuleset(componentID, source)
			if errors.Is(err, project.ErrReloadBusy) {
				logger.Error("Hot reload deferred; current runtime is still active", "project_id", projectID, "component_id", componentID, "error", err)
				continue
			}
			if err != nil {
				logger.Error("Failed to hot reload ruleset after component change, falling back to restart",
					"project_id", projectID,
					"ruleset_id", componentID,
					"error", err)
				if restartErr := p.Restart(recordOperation, source+"_fallback"); restartErr != nil {
					logger.Error("Fallback project restart failed after ruleset hot reload error",
						"project_id", projectID,
						"ruleset_id", componentID,
						"error", restartErr)
				}
			}
		case "agent":
			err := p.HotReloadAgent(componentID, source)
			if errors.Is(err, project.ErrReloadBusy) {
				logger.Error("Hot reload deferred; current runtime is still active", "project_id", projectID, "component_id", componentID, "error", err)
				continue
			}
			if err != nil {
				logger.Error("Failed to hot reload agent after component change, falling back to restart",
					"project_id", projectID,
					"agent_id", componentID,
					"error", err)
				if restartErr := p.Restart(recordOperation, source+"_fallback"); restartErr != nil {
					logger.Error("Fallback project restart failed after agent hot reload error",
						"project_id", projectID,
						"agent_id", componentID,
						"error", restartErr)
				}
			}
		default:
			err := p.Restart(recordOperation, source)
			if err != nil {
				logger.Error("Failed to restart project after component change",
					"project_id", projectID,
					"component_type", componentType,
					"component_id", componentID,
					"error", err)
			}
		}
	}
}
