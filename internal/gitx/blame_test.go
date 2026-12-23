package gitx

import "testing"

func TestParseBlame(t *testing.T) {
	h := "1234567890123456789012345678901234567890"
	out := h + " 1 1 2\nauthor alice\nauthor-time 1761100000\nsummary first\nfilename a.go\n\tline one\n" + h + " 2 2\n\tline two\n"
	l := parseBlame(out)
	if len(l) != 2 || l[1].Author != "alice" || l[1].Line != 2 || l[0].Summary != "first" || l[0].Date != 1761100000 {
		t.Fatalf("%+v", l)
	}
}
