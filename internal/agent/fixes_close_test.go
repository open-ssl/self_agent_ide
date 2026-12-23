package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func fixChat() *Chat {
	return &Chat{Fixes: []*Fix{{ID: "a", Text: "fix a"}, {ID: "b", Text: "fix b"}, {ID: "c", Text: "fix c", Done: true}}}
}

// The light model's "done" counts only when the turn changed files; "obsolete" closes without.
func TestFixClosesOnlyWithFileChanges(t *testing.T) {
	c := fixChat()
	notes := map[string]string{"a": "changed parser.go", "b": "obsolete: replaced"}
	names, held := applyFixVerdicts(c, notes, false)
	if len(names) != 1 || held != 1 || c.Fixes[0].Done || !c.Fixes[1].Done {
		t.Fatalf("no changes: only the obsolete one closes: names=%v held=%d", names, held)
	}
	c = fixChat()
	names, held = applyFixVerdicts(c, notes, true)
	if len(names) != 2 || held != 0 || !c.Fixes[0].Done || !c.Fixes[1].Done {
		t.Fatalf("with changes both close: names=%v held=%d", names, held)
	}
}

// Failed checks reopen what the request closed, and only that.
func TestFailedChecksReopenClosedFixes(t *testing.T) {
	c := fixChat()
	applyFixVerdicts(c, map[string]string{"a": "done"}, true)
	if n := reopenClosedFixes(c); n != 1 || c.Fixes[0].Done || c.Fixes[0].Report != "" || !c.Fixes[2].Done {
		t.Fatalf("reopened %d: %+v", n, c.Fixes)
	}
	if reopenClosedFixes(c) != 0 {
		t.Fatal("nothing left to reopen")
	}
}

// changedPaths against a turn-start snapshot: empty without edits, the file after one.
func TestTurnChangesAreSeenAgainstSnapshot(t *testing.T) {
	root := gitRepo(t)
	base := takeSnapshot(root)
	if got := changedPaths(root, base); len(got) != 0 {
		t.Fatalf("no edits: %v", got)
	}
	_ = os.WriteFile(filepath.Join(root, "x.go"), []byte("package x"), 0o644)
	if got := changedPaths(root, base); len(got) != 1 || got[0] != "x.go" {
		t.Fatalf("after an edit: %v", got)
	}
}
