package api

import (
	"AgentSmith-HUB/cluster"
	"AgentSmith-HUB/common"
	"AgentSmith-HUB/local_plugin/add_rule"
	"AgentSmith-HUB/project"
	"AgentSmith-HUB/rules_engine"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
)

// Serialize configuration changes, not event processing or asynchronous hot reloads.
// Folder moves and bulk operations can span several rulesets.
var rulesetWrites sync.Mutex

func init() {
	add_rule.RegisterWriter(func(ctx context.Context, req add_rule.Request) (add_rule.Result, error) {
		if common.IsCurrentNodeLeader() {
			return writeRule(ctx, req)
		}
		return forwardRule(ctx, req)
	})
}

// One leader-side operation. An Agent must never adopt a pending editor change.
func writeRule(ctx context.Context, req add_rule.Request) (add_rule.Result, error) {
	var result add_rule.Result
	if !common.IsCurrentNodeLeader() {
		return result, errors.New("rule writes require the current leader")
	}
	ruleID, _, err := validateAndExtractRuleId(req.RuleRaw)
	if err != nil {
		return result, err
	}
	id := req.RulesetID
	rulesetWrites.Lock()
	defer rulesetWrites.Unlock()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	current, ok := project.GetRuleset(id)
	if !ok {
		return result, fmt.Errorf("applied ruleset %q not found", id)
	}
	formal, draft := findRulesetPaths(id)
	if err := checkRuleBase(id, formal, draft, current.RawConfig); err != nil {
		return result, err
	}
	existing, err := matchingRule(current.RawConfig, req.RuleRaw, ruleID)
	if err != nil {
		return result, err
	}
	if existing != "" {
		return add_rule.Result{Status: "already_added", RuleID: existing, Message: "Matching rule already exists. No changes made."}, nil
	}
	updated, err := addRuleToXML(current.RawConfig, req.RuleRaw)
	if err != nil {
		return result, err
	}
	result.RuleID = ruleID
	if req.Preview || !req.AutoApply {
		if err := rules_engine.Verify("", updated); err != nil {
			return result, err
		}
		if req.Preview {
			result.Status, result.Message = "preview", "Validation only. No changes saved or applied."
			return result, nil
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := checkRuleBase(id, formal, draft, current.RawConfig); err != nil {
			return result, err
		}
		if err := writeFileAtomically(draft, []byte(updated), 0600); err != nil {
			return result, err
		}
		project.SetRulesetNew(id, updated)
		markPendingChangesDirty()
		result.Status, result.Message = "pending", "Rule staged for manual review."
		return result, nil
	}

	if cluster.GlobalInstructionManager == nil || common.GetRedisClient() == nil {
		return result, errors.New("cluster publication unavailable; rule was not saved")
	}
	change := &ComponentReloadRequest{Type: "ruleset", ID: id, NewContent: updated, OldContent: current.RawConfig, WriteToFile: true}
	affected, err := installRuleset(ctx, change, true)
	if err != nil {
		return result, err
	}
	// After the commit point finish publication even if the caller has gone away.
	syncErr := publishComponent(change, affected)
	projects := scheduleRuntimeRefresh("ruleset", id, affected)
	result.Runtime = "not_required"
	if len(projects) > 0 {
		result.Runtime = "queued"
	}
	if syncErr != nil {
		recordChangePush("ruleset", id, current.RawConfig, updated, "", "failed", syncErr.Error(), &req)
		return result, fmt.Errorf("rule %q saved on leader but cluster publication failed; check cluster state before retrying: %w", ruleID, syncErr)
	}
	recordChangePush("ruleset", id, current.RawConfig, updated, "", "success", "", &req)
	result.Status, result.Cluster = "applied", "published"
	result.Message = "Saved on leader. Runtime activation on all nodes is not confirmed."
	return result, nil
}

func checkRuleBase(id, formal, draft, base string) error {
	if !common.IsCurrentNodeLeader() {
		return errors.New("leader changed during rule write")
	}
	_, pending := project.GetRulesetNew(id)
	if _, err := os.Lstat(draft); pending || err == nil {
		return fmt.Errorf("ruleset %q has pending changes; review them first", id)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw, err := os.ReadFile(formal)
	if err != nil {
		return err
	}
	if string(raw) != base {
		return fmt.Errorf("ruleset %q changed on disk; load local changes first", id)
	}
	return nil
}

// Build before replacing the file. The editor and the tool install the same
// validated instance. Only an explicit editor apply can consume a .new file.
func installRuleset(ctx context.Context, req *ComponentReloadRequest, tool bool) ([]string, error) {
	rs, err := rules_engine.NewRuleset("", req.NewContent, req.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to create ruleset: %w", err)
	}
	formal, draft := findRulesetPaths(req.ID)
	rs.Path = formal
	if req.WriteToFile {
		if tool {
			err = checkRuleBase(req.ID, formal, draft, req.OldContent)
		}
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = saveRuleset(formal, req.NewContent)
		}
		if err != nil {
			_ = rs.Stop()
			return nil, err
		}
		if !tool {
			removeAppliedDraft(draft)
		}
	}
	project.SetRuleset(req.ID, rs)
	if !tool {
		project.DeleteRulesetNew(req.ID)
	}
	return project.GetAffectedProjects("ruleset", req.ID), nil
}

// Atomic replacement creates a new inode. Preserve restricted permissions
// instead of making an existing private configuration world-readable.
func saveRuleset(path, content string) error {
	mode := os.FileMode(0644)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("ruleset target must be a regular file: %s", path)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeFileAtomically(path, []byte(content), mode)
}

// The editor's approximate fingerprint ignores action parameters. A tool must
// only report a no-op for the same authored rule, ignoring its display name/ID.
func matchingRule(current, raw, id string) (string, error) {
	type rule struct {
		ID         string     `xml:"id,attr"`
		Name       string     `xml:"name,attr"`
		Attributes []xml.Attr `xml:",any,attr"`
		Body       string     `xml:",innerxml"`
	}
	var root struct {
		Rules []rule `xml:"rule"`
	}
	var candidate rule
	if err := xml.Unmarshal([]byte(current), &root); err != nil {
		return "", err
	}
	if err := xml.Unmarshal([]byte(raw), &candidate); err != nil {
		return "", err
	}
	var match string
	for _, existing := range root.Rules {
		same := strings.TrimSpace(existing.Body) == strings.TrimSpace(candidate.Body) && slices.Equal(existing.Attributes, candidate.Attributes)
		if strings.TrimSpace(existing.ID) == id {
			if same {
				return id, nil
			}
			return "", fmt.Errorf("rule ID %q already exists; no changes made", id)
		}
		if same {
			match = existing.ID
		}
	}
	return match, nil
}
