package safeguard

import "testing"

func TestModeGuardBlocks(t *testing.T) {
	allow := []string{"Read", "Bash"}
	cases := []struct {
		tool  string
		allow []string
		deny  []string
		want  bool
	}{
		{"Read", allow, nil, false},
		{"Edit", allow, nil, true},
		{"mcp__jira__get", allow, nil, false},
		{"Edit", nil, []string{"Edit"}, true},
		{"Write", nil, []string{"Edit"}, false},
	}
	for _, c := range cases {
		if got := ModeGuardBlocks(c.tool, c.allow, c.deny); got != c.want {
			t.Errorf("%s: got %v", c.tool, got)
		}
	}
}
