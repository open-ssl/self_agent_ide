package agent

import "testing"

// "main plan" wording triggers plan pinning; with no plan file in the chat the lookup fails,
// which the session must ignore when a plan is already pinned (see Manager.Send).
func TestPlanTriggerWithoutSource(t *testing.T) {
	msg := "всё ли было реализовано из основного плана?"
	if !isPlanTrigger(msg) {
		t.Fatal("wording should look like a plan trigger")
	}
	if _, _, err := findPlanSource(&Chat{}, t.TempDir(), msg); err == nil {
		t.Fatal("no plan in the chat: expected an error")
	}
}

func TestPlanTriggerIgnoresPlainText(t *testing.T) {
	if isPlanTrigger("проверь что осталось?") {
		t.Fatal("plain question is not a trigger")
	}
}
