package claude

import (
	"encoding/json"
	"testing"
)

func agentsOf(t *testing.T, args []string) map[string]map[string]any {
	i := indexOf(args, "--agents")
	if i < 0 {
		return nil
	}
	var a map[string]map[string]any
	if err := json.Unmarshal([]byte(args[i+1]), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestSessionModelTiers(t *testing.T) {
	m := Mode{HeavyModel: "opus", MidModel: "sonnet", LightModel: "haiku"}
	for p, want := range map[string]string{"heavy": "opus", "mid": "sonnet", "light": "haiku", "": "opus"} {
		m.Primary = p
		if got := SessionModel(m); got != want {
			t.Fatalf("primary %q: got %s want %s", p, got, want)
		}
	}
	m.MidModel = ""
	if TierModel(m, "mid") != "opus" {
		t.Fatal("empty mid falls back to heavy")
	}
}

func mustArgs(t *testing.T, m Mode) []string {
	args, _, err := BuildArgs(m, ArgsContext{})
	if err != nil {
		t.Fatal(err)
	}
	return args
}
