package common

import "strings"

const gpt6Luna = "gpt-6-luna"

// DefaultLLMModel is used when neither the caller nor HUB config specifies a model.
const DefaultLLMModel = gpt6Luna

func llmModelName(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndexByte(model, '/'); i >= 0 {
		return model[i+1:]
	}
	return model
}

// IsGPT6Luna recognizes the model alias and its snapshots, including provider-prefixed names.
func IsGPT6Luna(model string) bool {
	name := llmModelName(model)
	return name == gpt6Luna || strings.HasPrefix(name, gpt6Luna+"-")
}

// LLMTokenLimitField selects the Chat Completions field for an output token limit.
// An empty preference preserves the legacy field for models outside the GPT-6 family.
func LLMTokenLimitField(model, preference string) string {
	preference = strings.ToLower(strings.TrimSpace(preference))
	switch preference {
	case "max_tokens", "max_completion_tokens":
		return preference
	case "", "auto":
		name := llmModelName(model)
		if name == "gpt-6" || strings.HasPrefix(name, "gpt-6-") || strings.HasPrefix(name, "gpt-6.") {
			return "max_completion_tokens"
		}
		if preference == "auto" && (strings.HasPrefix(name, "o1") || strings.HasPrefix(name, "o3") ||
			strings.HasPrefix(name, "o4") || strings.HasPrefix(name, "gpt-5") || strings.HasPrefix(name, "gpt-4.1")) {
			return "max_completion_tokens"
		}
	}
	return "max_tokens"
}
