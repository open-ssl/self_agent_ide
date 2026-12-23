package workspaces

import "strings"

// ModelFamily: the vendor family of a model id ("opus", "claude-sonnet-5-5", "opencode:opencode-go/kimi-k3",
// "opencode/gpt-5.5") — what shares training data and blind spots. "" = unknown. Used to put an
// author and its reviewer into different families.
func ModelFamily(id string) string {
	s := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(id), "opencode:"))
	if _, name, ok := strings.Cut(s, "/"); ok {
		s = name
	}
	for _, f := range modelFamilies {
		for _, k := range f.keys {
			if strings.Contains(s, k) {
				return f.name
			}
		}
	}
	return ""
}

var modelFamilies = []struct {
	name string
	keys []string
}{
	{"anthropic", []string{"claude", "opus", "sonnet", "haiku", "fable"}},
	{"openai", []string{"gpt", "codex", "o1", "o3", "o4"}},
	{"google", []string{"gemini", "gemma"}},
	{"deepseek", []string{"deepseek"}},
	{"moonshot", []string{"kimi", "moonshot"}},
	{"zhipu", []string{"glm", "zhipu"}},
	{"alibaba", []string{"qwen"}},
	{"xai", []string{"grok"}},
	{"minimax", []string{"minimax"}},
	{"mistral", []string{"mistral", "codestral", "devstral"}},
	{"meta", []string{"llama"}},
}
