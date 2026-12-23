package agent

import "testing"

func TestFactoryPassImmediately(t *testing.T) {
	f := NewFactoryTracker(2)
	if s := f.Record("a", EvExecutorDone); s != FactoryAccepting {
		t.Fatal(s)
	}
	f.Record("a", EvHookGreen)
	if s := f.Record("a", EvAcceptPass); s != FactoryAccepted {
		t.Fatal(s)
	}
	if !f.CanMerge("a") || f.FixRounds("a") != 0 {
		t.Fatal("expected mergeable, 0 fixes")
	}
}

func TestFactoryFailThenPass(t *testing.T) {
	f := NewFactoryTracker(2)
	f.Record("a", EvExecutorDone)
	if s := f.Record("a", EvAcceptFail); s != FactoryFixing {
		t.Fatal(s)
	}
	f.Record("a", EvExecutorDone)
	f.Record("a", EvAcceptFail)
	f.Record("a", EvExecutorDone)
	if s := f.Record("a", EvAcceptPass); s != FactoryAccepted {
		t.Fatal(s)
	}
	if f.FixRounds("a") != 2 {
		t.Fatal(f.FixRounds("a"))
	}
}

func TestFactoryThreeFailsException(t *testing.T) {
	f := NewFactoryTracker(2)
	f.Record("a", EvExecutorDone)
	f.Record("a", EvAcceptFail)
	f.Record("a", EvAcceptFail)
	if s := f.Record("a", EvAcceptFail); s != FactoryExceptional {
		t.Fatal(s)
	}
	if s := f.Record("a", EvAcceptPass); s != FactoryExceptional {
		t.Fatal("exception must ignore events", s)
	}
	ex := f.Summary().Exceptions
	if len(ex) != 1 || ex[0].Reason != "acceptance failed after 2 fix rounds" {
		t.Fatal(ex)
	}
}

func TestFactoryRedHookBlocksMerge(t *testing.T) {
	f := NewFactoryTracker(2)
	f.Record("a", EvExecutorDone)
	f.Record("a", EvHookRed)
	if s := f.Record("a", EvAcceptPass); s != FactoryFixing {
		t.Fatal(s)
	}
	if f.CanMerge("a") {
		t.Fatal("red hook must block merge")
	}
	f.Record("a", EvHookGreen)
	if !f.CanMerge("a") {
		t.Fatal("pass + green hook must allow merge")
	}
}

func TestFactoryMergeConflict(t *testing.T) {
	f := NewFactoryTracker(2)
	f.Record("a", EvExecutorDone)
	if s := f.Record("a", EvMergeConflict); s != FactoryExceptional {
		t.Fatal(s)
	}
	if f.CanMerge("a") {
		t.Fatal("conflict must block merge")
	}
	if r := f.Summary().Exceptions[0].Reason; r != "merge conflict" {
		t.Fatal(r)
	}
}

func TestFactorySummarySplits(t *testing.T) {
	f := NewFactoryTracker(2)
	f.Record("ok", EvAcceptPass)
	f.Record("bad", EvMergeConflict)
	f.Record("red", EvHookRed)
	f.Record("red", EvHookRed)
	f.Record("red", EvHookRed)
	s := f.Summary()
	if len(s.Accepted) != 1 || s.Accepted[0] != "ok" {
		t.Fatal(s.Accepted)
	}
	if len(s.Exceptions) != 2 || s.Exceptions[1].Reason != "tests red after 2 fix rounds" {
		t.Fatal(s.Exceptions)
	}
}

func TestFactoryEventsFrom(t *testing.T) {
	evs := factoryEventsFrom("done\nTEST-HOOK: fail\nACCEPT: PASS")
	want := []FactoryEvent{EvExecutorDone, EvHookRed, EvAcceptPass}
	if len(evs) != len(want) {
		t.Fatalf("got %v", evs)
	}
	for i := range want {
		if evs[i] != want[i] {
			t.Fatalf("got %v want %v", evs, want)
		}
	}
	if evs := factoryEventsFrom("just text"); len(evs) != 1 || evs[0] != EvExecutorDone {
		t.Fatalf("plain text gives only EvExecutorDone, got %v", evs)
	}
}
