package main

import "testing"

func TestGateOllama(t *testing.T) {
	ids := []string{"opencode/gpt-5", "ollama/qwen3:1.7b", "opencode:ollama/llama3", "anthropic/claude"}
	if got := gateOllamaIDs(ids, false); len(got) != 2 || got[0] != "opencode/gpt-5" || got[1] != "anthropic/claude" {
		t.Fatalf("disabled: %v", got)
	}
	if got := gateOllamaIDs(ids, true); len(got) != 4 {
		t.Fatalf("enabled: %v", got)
	}
	// Toggling back off must not remember the enabled result.
	if got := gateOllamaIDs(ids, false); len(got) != 2 {
		t.Fatalf("re-disabled: %v", got)
	}
	m := map[string]int{"ollama/x": 1, "openai/y": 2}
	if got := gateOllamaMap(m, false); len(got) != 1 || got["openai/y"] != 2 {
		t.Fatalf("map: %v", got)
	}
}
