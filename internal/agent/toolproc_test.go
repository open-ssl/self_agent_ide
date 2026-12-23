package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"selfide/internal/toolout"
)

func transcriptLine(v any) string { b, _ := json.Marshal(v); return string(b) }

func toolTurn(prompt, id, tool, out string) []string {
	var l []string
	if prompt != "" {
		l = append(l, transcriptLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": prompt}}))
	}
	return append(l,
		transcriptLine(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool}}}}),
		transcriptLine(map[string]any{"type": "user", "toolUseResult": out, "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": out}}}}))
}

// Bulky Bash/Grep results are processed in every turn; Read only in older turns (its exact
// text may be needed for an edit right after).
func TestProcessTranscript(t *testing.T) {
	big := strings.Repeat("ok step\nwarning: x\n", 2000)
	var lines []string
	lines = append(lines, toolTurn("first", "r1", "Read", big)...)
	lines = append(lines, toolTurn("second", "b1", "Bash", big)...)
	lines = append(lines, toolTurn("", "r2", "Read", big)...)
	lines = append(lines, toolTurn("", "s1", "Bash", "short")...)
	data := []byte(strings.Join(lines, "\n"))

	haiku := toolout.Stage{Level: "haiku", Ask: func(context.Context, string) (string, error) { return "build ok, 2000 warnings", nil }}
	down := toolout.Stage{Level: "ollama", Ask: func(context.Context, string) (string, error) { return "", errors.New("down") }}
	out, res := ProcessTranscript(context.Background(), data, []toolout.Stage{down, haiku})
	if len(res) != 2 {
		t.Fatalf("processed %d results", len(res))
	}
	s := string(out)
	if strings.Count(s, toolout.Marker) != 2 || !strings.Contains(s, "build ok") || strings.Count(s, "toolUseResult") != 2 {
		t.Fatalf("transcript: %.400s", s)
	}
	if !strings.Contains(s, "\"short\"") || strings.Count(s, "warning: x") < 2000 {
		t.Fatal("short results and the last turn's Read stay exact")
	}
	if again, res2 := ProcessTranscript(context.Background(), out, nil); len(res2) != 0 || string(again) != s {
		t.Fatal("second pass must not change anything")
	}
}

func TestRecordToolOut(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/tp")
	m.mu.Lock()
	m.recordToolOut(c, []toolout.Result{{Level: "ollama", RawChars: 35000, OutChars: 700}, {Level: "ollama", RawChars: 7000, OutChars: 300}}, true)
	m.mu.Unlock()
	if u := c.ToolOutput["ollama"]; u == nil || u.Results != 2 || u.RawChars != 42000 {
		t.Fatalf("%+v", c.ToolOutput)
	}
}
