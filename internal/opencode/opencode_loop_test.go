package opencode

import (
	"encoding/json"
	"strings"
	"testing"

	"selfide/internal/claude"
)

func TestLoopLimitInOpenCode(t *testing.T) {
	m := claude.Mode{Supervisor: true, OpenCodeModel: "x/mid", OpenCodeLightModel: "x/light"}
	if !strings.Contains(systemText(claude.TurnOptions{Mode: m}), "Verification loop limit: 3") {
		t.Fatal("lead system text lacks limit")
	}
	b, _ := json.Marshal(Agents(m, "x/lead"))
	if strings.Count(string(b), "Verification loop limit: 2") != 3 {
		t.Fatalf("agents lack limit: %s", b)
	}
}
