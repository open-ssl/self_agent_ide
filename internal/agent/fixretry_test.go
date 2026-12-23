package agent

import (
	"errors"
	"testing"
	"time"
)

func TestAskFixVerdictsRetriesInvalidJSON(t *testing.T) {
	open := []Fix{{ID: "a"}, {ID: "b"}}
	answers := []string{"not json", "{broken", `{"items":[{"n":1,"status":"done","note":"ok"},{"n":2,"status":"dropped","note":"moved"}]}`}
	calls := 0
	notes, err := askFixVerdicts(open, time.Millisecond, func() (string, error) { calls++; return answers[calls-1], nil })
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	if notes["a"] != "ok" || notes["b"] != "obsolete: moved" {
		t.Fatalf("notes=%v", notes)
	}
}

func TestAskFixVerdictsGivesUpAfterThree(t *testing.T) {
	calls := 0
	_, err := askFixVerdicts([]Fix{{ID: "a"}}, time.Millisecond, func() (string, error) { calls++; return "", errors.New("boom") })
	if err == nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}
