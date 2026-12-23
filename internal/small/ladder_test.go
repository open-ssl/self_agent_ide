package small

import (
	"testing"
	"time"

	"selfide/internal/toolout"
)

// Tool output is processed by local models only: Ollama, then Apple Intelligence; never a cloud
// model, even when one is configured.
func TestLadderLocalOnly(t *testing.T) {
	cloud := func(string, string, time.Duration) (string, error) { t.Fatal("cloud must not be called"); return "", nil }
	m := &Model{cloud: cloud, cfg: func() Config { return Config{Model: "haiku", PreferOllama: true} }}
	st := m.Ladder(false)
	if len(st) != 1 || st[0].Level != "ollama" {
		t.Fatalf("%+v", levels(st))
	}
	m.cfg = func() Config { return Config{Model: "haiku"} }
	if st := m.Ladder(false); len(st) > 1 || len(st) == 1 && st[0].Level != "apple" {
		t.Fatalf("%+v", levels(st))
	}
	if st := LocalLadder(Ollama{}, true, true, true); len(st) != 2 || st[0].Level != "ollama" || st[1].Level != "apple" {
		t.Fatalf("%+v", levels(st))
	}
	if st := LocalLadder(Ollama{}, false, false, false); len(st) != 0 {
		t.Fatal("nothing local: no rungs (deterministic only)")
	}
	for _, s := range LocalLadder(Ollama{}, true, true, false) {
		if s.Timeout > LocalTimeout {
			t.Fatalf("%s timeout %v", s.Level, s.Timeout)
		}
	}
}

func levels(st []toolout.Stage) []string {
	var l []string
	for _, s := range st {
		l = append(l, s.Level)
	}
	return l
}
