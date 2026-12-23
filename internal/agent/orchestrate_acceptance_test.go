package agent

import "testing"

func TestAcceptanceHasCheck(t *testing.T) {
	for a, want := range map[string]bool{
		"go test ./internal/agent passes":  true,
		"сверка с эталоном":                true,
		"the code is better and cleaner":   false,
		"":                                 false,
		"GUI scenario: open the dashboard": true,
	} {
		if got := acceptanceHasCheck(a); got != want {
			t.Errorf("%q: got %v want %v", a, got, want)
		}
	}
}

func TestEvidenceGateForExecutorReport(t *testing.T) {
	full := "done\n## Evidence report\n- [R1] req | check: go test | result: pass | proof: ok"
	if !EvidenceComplete(ParseEvidence(full), 1) {
		t.Fatal("a full report must pass")
	}
	if EvidenceComplete(ParseEvidence("done, no report"), 1) {
		t.Fatal("a missing report must not pass")
	}
}
