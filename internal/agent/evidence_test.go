package agent

import "testing"

func TestEvidenceFull(t *testing.T) {
	text := "done\n## Evidence report\n- [R1] a works | check: go test | result: pass | proof: ok\n- [R2] b | check: run | result: fail | proof: boom\n"
	items := ParseEvidence(text)
	if len(items) != 2 || items[0].ID != "R1" || items[0].Requirement != "a works" || items[1].Result != "fail" || items[1].Proof != "boom" {
		t.Fatalf("bad parse: %+v", items)
	}
	if !EvidenceComplete(items, 2) {
		t.Fatal("expected complete")
	}
}

func TestEvidenceIncomplete(t *testing.T) {
	items := ParseEvidence("## Evidence report\n- [R1] a | check: x | result: pass | proof: ok\n")
	if EvidenceComplete(items, 2) {
		t.Fatal("expected incomplete: too few items")
	}
}

func TestEvidenceEmpty(t *testing.T) {
	if items := ParseEvidence(""); len(items) != 0 {
		t.Fatalf("expected none, got %+v", items)
	}
	if ParseEvidence("- [R1] a | check: x | result: pass | proof: ok") != nil {
		t.Fatal("no block must give no items")
	}
}

func TestEvidenceNotRunNoProof(t *testing.T) {
	items := ParseEvidence("## Evidence report\n- [R1] a | check: x | result: not_run | proof:\n")
	if len(items) != 1 || EvidenceComplete(items, 1) {
		t.Fatalf("not_run without proof must be incomplete: %+v", items)
	}
}
