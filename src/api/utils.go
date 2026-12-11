package api

import (
	"AgentSmith-HUB/agent"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/project"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/labstack/echo/v4"
)

func ping(c echo.Context) error {
	return c.String(http.StatusOK, "pong")
}

func getFeatures(c echo.Context) error {
	llmAvailable := common.Config != nil && strings.TrimSpace(common.Config.LLMApiKey) != ""
	return c.JSON(http.StatusOK, map[string]interface{}{
		"llm_available": llmAvailable,
	})
}

type componentUsage struct {
	Type                string        `json:"type"`
	ID                  string        `json:"id"`
	Name                string        `json:"name"`
	Status              common.Status `json:"status"`
	ProjectNodeSequence string        `json:"project_node_sequence"`
}

// GetComponentUsage returns references in applied projects across all runtime states.
func GetComponentUsage(c echo.Context) error {
	componentType := c.Param("type")
	id := c.Param("id")

	componentKinds := map[string]string{
		"inputs": "INPUT", "outputs": "OUTPUT", "rulesets": "RULESET", "agents": "AGENT", "skills": "AGENT",
	}
	kind := componentKinds[componentType]
	componentIDs := map[string]bool{id: true}
	if componentType == "skills" {
		componentIDs = make(map[string]bool)
		project.ForEachAgent(func(agentID string, a *agent.Agent) bool {
			if a != nil && a.Config != nil && slices.Contains(a.Config.Skills, id) {
				componentIDs[agentID] = true
			}
			return true
		})
	}

	usage := make([]componentUsage, 0)
	if kind != "" && len(componentIDs) > 0 {
		project.ForEachProject(func(projectID string, p *project.Project) bool {
			sequences := make(map[string]struct{})
			forEachConfiguredComponent(p, func(nodeType, nodeID, pns string) {
				if nodeType == kind && componentIDs[nodeID] {
					sequences[pns] = struct{}{}
				}
			})
			if len(sequences) > 0 {
				status := p.GetStatus()
				for pns := range sequences {
					usage = append(usage, componentUsage{
						Type: "project", ID: projectID, Name: projectID,
						Status: status, ProjectNodeSequence: pns,
					})
				}
			}
			return true
		})
		sort.Slice(usage, func(i, j int) bool {
			if usage[i].ID != usage[j].ID {
				return usage[i].ID < usage[j].ID
			}
			return usage[i].ProjectNodeSequence < usage[j].ProjectNodeSequence
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"component_type": componentType,
		"component_id":   id,
		"usage":          usage,
		"note":           "Usage shows configured project nodes, including stopped projects",
	})
}
