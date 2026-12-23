package mcphost

import (
	"strings"
	"testing"
)

func TestSubstituteAndMask(t *testing.T) {
	env := func(n string) string { return map[string]string{"X_PASSWORD": `p"w`, "X_TOKEN": "tok"}[n] }
	line := `{"method":"tools/call","params":{"arguments":{"text":"{{env:X_PASSWORD}}","t":"{{env:X_TOKEN}}"}}}`
	out, used := substitute(line, env)
	if !strings.Contains(out, `p\"w`) || !strings.Contains(out, "{{env:X_TOKEN}}") || len(used) != 1 {
		t.Fatalf("bad substitution: %s %v", out, used)
	}
	if m := mask(`typed p\"w ok`, used); strings.Contains(m, "w ok") && strings.Contains(m, `p\"w`) {
		t.Fatalf("not masked: %s", m)
	}
}
