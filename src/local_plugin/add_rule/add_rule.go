package add_rule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Caller is supplied by HUB, never by model-generated arguments.
type Caller struct {
	Agent   string `json:"agent,omitempty"`
	Project string `json:"project,omitempty"`
	RunID   string `json:"run_id,omitempty"`
	Preview bool   `json:"preview,omitempty"`
}

type Request struct {
	Caller
	RulesetID string `json:"ruleset_id"`
	RuleRaw   string `json:"rule_raw"`
	AutoApply bool   `json:"auto_apply"`
}

type Result struct {
	Status  string `json:"status"`
	RuleID  string `json:"rule_id"`
	Message string `json:"message"`
	Runtime string `json:"runtime,omitempty"`
	Cluster string `json:"cluster,omitempty"`
}

type callerKey struct{}

func WithCaller(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

// The API package owns the same validation and publication path as the editor.
var writeRule func(context.Context, Request) (Result, error)

func RegisterWriter(fn func(context.Context, Request) (Result, error)) { writeRule = fn }

// Eval retains the positional plugin API: rulesetId, ruleContent [, autoApply].
func Eval(args ...interface{}) (interface{}, bool, error) {
	return EvalContext(context.Background(), args...)
}

func EvalContext(ctx context.Context, args ...interface{}) (interface{}, bool, error) {
	if len(args) < 2 || len(args) > 3 {
		return nil, false, errors.New("addRule requires rulesetId, ruleContent [, autoApply]")
	}
	id, _ := args[0].(string)
	raw, _ := args[1].(string)
	caller, _ := ctx.Value(callerKey{}).(Caller)
	req := Request{Caller: caller, RulesetID: strings.TrimSpace(id), RuleRaw: strings.TrimSpace(raw), AutoApply: true}
	if req.RulesetID == "" || req.RuleRaw == "" {
		return nil, false, errors.New("rulesetId and ruleContent must be non-empty strings")
	}
	if len(args) == 3 {
		v, ok := args[2].(bool)
		if !ok {
			return nil, false, errors.New("autoApply must be a boolean")
		}
		req.AutoApply = v
	}
	if req.Preview {
		req.AutoApply = false
	}
	if writeRule == nil {
		return nil, false, errors.New("HUB rule writer is unavailable")
	}
	res, err := writeRule(ctx, req)
	if err != nil {
		return nil, false, err
	}
	switch res.Status {
	case "applied", "pending", "already_added", "preview":
	default:
		return nil, false, fmt.Errorf("unexpected rule write status %q", res.Status)
	}
	data, err := json.Marshal(res)
	return string(data), err == nil, err
}
