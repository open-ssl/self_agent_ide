package rules

import (
	"os"
	"strings"
	"testing"
)

func TestRulesLiveInTheFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if Text(Access, 0) == "" || !strings.Contains(Text(LoopLead, 4), "limit: 4") {
		t.Fatal("defaults must apply without a file")
	}
	list, err := List()
	if err != nil || len(list) != len(IDs) {
		t.Fatal(list, err)
	}
	if _, err := os.Stat(Path()); err != nil {
		t.Fatal("List must create the file")
	}
	// Hand edit: new text, a disabled rule, a partial entry keeps the default text.
	_ = os.WriteFile(Path(), []byte(`{"access":{"text":"mine"},"speed":{"enabled":false},"loop_lead":{"label":"L"}}`), 0o644)
	if Text(Access, 0) != "mine" || Text(Speed, 0) != "" || !strings.Contains(Text(LoopLead, 3), "limit: 3") {
		t.Fatalf("%q %q %q", Text(Access, 0), Text(Speed, 0), Text(LoopLead, 3))
	}
	// The settings screen sees the same.
	list, _ = List()
	if list[0].Text != "mine" || list[1].Enabled || list[3].Label != "L" {
		t.Fatalf("%+v", list)
	}
}

func TestSaveAndReset(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	list, _ := List()
	list[0].Text = "changed"
	list[1].Text = "  " // empty = back to the default
	if err := Save(list); err != nil {
		t.Fatal(err)
	}
	if Text(Access, 0) != "changed" || Text(Speed, 0) != Default(Speed).Text {
		t.Fatal("save")
	}
	if err := Save([]Rule{{ID: "bogus", Text: "x"}}); err == nil {
		t.Fatal("unknown rule accepted")
	}
	if _, err := Reset(Access); err != nil || Text(Access, 0) != Default(Access).Text {
		t.Fatal("reset", err)
	}
	// An invalid edit (unknown rule id) is rejected by the validator and the last valid version stays.
	if err := validate([]byte(`{"nope":{}}`)); err == nil {
		t.Fatal("validator must reject unknown ids")
	}
}
