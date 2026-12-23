package main

import "strings"

// isOllamaID: a model id served by the local Ollama ("ollama/…", "ollama:…", "opencode:ollama/…").
func isOllamaID(id string) bool {
	id = strings.ToLower(strings.TrimPrefix(id, "opencode:"))
	return strings.HasPrefix(id, "ollama/") || strings.HasPrefix(id, "ollama:")
}

// gateOllamaIDs drops Ollama ids unless Ollama is enabled. Always returns a fresh slice, so
// nothing filtered is remembered across a settings toggle.
func gateOllamaIDs(ids []string, on bool) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if on || !isOllamaID(id) {
			out = append(out, id)
		}
	}
	return out
}

// gateOllamaMap: the same for a model-keyed catalog.
func gateOllamaMap[V any](m map[string]V, on bool) map[string]V {
	out := make(map[string]V, len(m))
	for k, v := range m {
		if on || !isOllamaID(k) {
			out[k] = v
		}
	}
	return out
}

// ollamaOn re-reads the setting on every call (no caching).
func (s *services) ollamaOn() bool {
	_, _, on := s.settings.Ollama()
	return on
}
