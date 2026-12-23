package agent

import (
	"strings"
	"testing"
)

// Usage is counted once per API message, sidechains separately; content is split by category
// and tool, and "system" is the measured size minus what the transcript holds.
func TestParseLiveContext(t *testing.T) {
	big := strings.Repeat("x", 7000)
	usage := func(id string, read float64, side bool) string {
		return transcriptLine(map[string]any{"type": "assistant", "isSidechain": side, "message": map[string]any{"id": id, "model": "opus",
			"usage":   map[string]any{"input_tokens": 10, "cache_read_input_tokens": read, "cache_creation_input_tokens": 100, "output_tokens": 50},
			"content": []any{map[string]any{"type": "text", "text": "ok"}}}})
	}
	lines := []string{
		transcriptLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "fix the bug"}}),
		usage("m1", 5000, false),
		usage("m1", 5000, false), // same message, another content line
		transcriptLine(map[string]any{"type": "assistant", "message": map[string]any{"id": "m1", "content": []any{map[string]any{"type": "tool_use", "id": "b1", "name": "Bash", "input": map[string]any{"command": "go test ./..."}}}}}),
		transcriptLine(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "b1", "content": big}}}}),
		usage("s1", 3000, true),
		usage("m2", 9000, false),
		"not json",
	}
	lc := ParseLiveContext([]byte(strings.Join(lines, "\n")))
	if lc.Calls != 2 || lc.CacheRead != 14000 || lc.LastContext != 9110 || lc.LastModel != "opus" {
		t.Fatalf("usage: %+v", lc)
	}
	if lc.SubCalls != 1 || lc.SubCacheRead != 3000 {
		t.Fatalf("sidechain: %+v", lc)
	}
	if lc.ToolCalls != 1 || lc.ToolsOut["Bash"] != estTokens(7000) || lc.Categories[CatToolResults] != estTokens(7000) {
		t.Fatalf("tools: %+v", lc)
	}
	if len(lc.Top) == 0 || lc.Top[0].Tool != "Bash" || lc.Top[0].Target != "go test ./..." {
		t.Fatalf("top: %+v", lc.Top)
	}
	if lc.Categories[CatSystem] <= 0 {
		t.Fatalf("system share: %+v", lc.Categories)
	}
	if r := lc.Report(); !strings.Contains(r, "2 API calls") || !strings.Contains(r, "go test ./...") {
		t.Fatal(r)
	}
}
