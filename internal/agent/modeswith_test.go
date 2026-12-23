package agent

import "testing"

// A workspace whose own mode list predates a built-in mode must still run that mode, not the
// first mode of its list.
func TestWithGlobalModes(t *testing.T) {
	global := func() []map[string]any {
		return []map[string]any{{"id": "fast"}, {"id": "gui", "gui": true}}
	}
	own := []map[string]any{{"id": "fast"}}
	got := withGlobalModes(own, global, "gui")
	if len(got) != 2 || got[1]["id"] != "gui" {
		t.Fatalf("gui not added: %v", got)
	}
	if len(own) != 1 {
		t.Fatalf("input list was modified: %v", own)
	}
	if got := withGlobalModes(own, global, "fast", ""); len(got) != 1 {
		t.Fatalf("present or empty ids must change nothing: %v", got)
	}
	if got := withGlobalModes(own, global, "missing"); len(got) != 1 {
		t.Fatalf("unknown id must change nothing: %v", got)
	}
}
