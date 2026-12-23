package agent

import (
	"fmt"
	"strings"
	"sync"

	"github.com/open-ssl/harness_ade_core/supervisor"
)

// FactoryState is the lifecycle state of one factory task.
type FactoryState string

const (
	FactoryRunning     FactoryState = "running"
	FactoryAccepting   FactoryState = "accepting"
	FactoryFixing      FactoryState = "fixing"
	FactoryAccepted    FactoryState = "accepted"
	FactoryExceptional FactoryState = "exception"
)

// FactoryEvent is an input to the factory state machine.
type FactoryEvent int

const (
	EvExecutorDone FactoryEvent = iota
	EvAcceptPass
	EvAcceptFail
	EvHookRed
	EvHookGreen
	EvMergeConflict
)

// FactoryException describes a task that left the normal flow.
type FactoryException struct{ TaskID, Reason string }

// FactorySummary splits finished tasks into accepted and exceptions.
type FactorySummary struct {
	Accepted   []string
	Exceptions []FactoryException
}

type factoryTask struct {
	state   FactoryState
	fix     int
	passed  bool // acceptance passed
	hookRed bool // last hook result is red
	reason  string
}

// FactoryTracker tracks task states. Safe for concurrent use.
type FactoryTracker struct {
	mu     sync.Mutex
	maxFix int
	tasks  map[string]*factoryTask
	order  []string
}

// NewFactoryTracker creates a tracker allowing at most maxFix fix rounds per task.
func NewFactoryTracker(maxFix int) *FactoryTracker {
	if maxFix < 0 {
		maxFix = 0
	}
	return &FactoryTracker{maxFix: maxFix, tasks: map[string]*factoryTask{}}
}

func (t *FactoryTracker) get(id string) *factoryTask {
	k, ok := t.tasks[id]
	if !ok {
		k = &factoryTask{state: FactoryRunning}
		t.tasks[id] = k
		t.order = append(t.order, id)
	}
	return k
}

func (t *FactoryTracker) failRound(k *factoryTask, what string) {
	k.fix++
	if k.fix > t.maxFix {
		k.state = FactoryExceptional
		k.reason = fmt.Sprintf("%s after %d fix rounds", what, t.maxFix)
		return
	}
	k.state = FactoryFixing
}

// Record applies an event to a task and returns its new state.
func (t *FactoryTracker) Record(taskID string, ev FactoryEvent) FactoryState {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := t.get(taskID)
	if k.state == FactoryExceptional {
		return k.state
	}
	switch ev {
	case EvExecutorDone:
		k.passed = false
		k.state = FactoryAccepting
	case EvAcceptPass:
		k.passed = true
		if k.hookRed {
			k.state = FactoryFixing
		} else {
			k.state = FactoryAccepted
		}
	case EvAcceptFail:
		k.passed = false
		t.failRound(k, "acceptance failed")
	case EvHookRed:
		k.hookRed = true
		t.failRound(k, "tests red")
	case EvHookGreen:
		k.hookRed = false
		if k.passed && k.state != FactoryAccepted {
			k.state = FactoryAccepted
		}
	case EvMergeConflict:
		k.state = FactoryExceptional
		k.reason = "merge conflict"
	}
	return k.state
}

// State returns the task state ("" if the task is unknown).
func (t *FactoryTracker) State(taskID string) FactoryState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if k, ok := t.tasks[taskID]; ok {
		return k.state
	}
	return ""
}

// FixRounds returns the number of fix rounds used by a task.
func (t *FactoryTracker) FixRounds(taskID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if k, ok := t.tasks[taskID]; ok {
		return k.fix
	}
	return 0
}

// Summary lists accepted tasks and exceptions in first-seen order.
func (t *FactoryTracker) Summary() FactorySummary {
	t.mu.Lock()
	defer t.mu.Unlock()
	var s FactorySummary
	for _, id := range t.order {
		k := t.tasks[id]
		switch k.state {
		case FactoryAccepted:
			s.Accepted = append(s.Accepted, id)
		case FactoryExceptional:
			s.Exceptions = append(s.Exceptions, FactoryException{TaskID: id, Reason: k.reason})
		}
	}
	return s
}

// CanMerge is true only after an acceptance pass with a non-red last hook.
func (t *FactoryTracker) CanMerge(taskID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	k, ok := t.tasks[taskID]
	return ok && k.state == FactoryAccepted && k.passed && !k.hookRed
}

// factoryEventsFrom reads the acceptance verdict and the test hook result out of a task's text.
func factoryEventsFrom(text string) []FactoryEvent {
	evs := []FactoryEvent{EvExecutorDone}
	if strings.Contains(text, "TEST-HOOK: fail") {
		evs = append(evs, EvHookRed)
	} else if strings.Contains(text, "TEST-HOOK: pass") {
		evs = append(evs, EvHookGreen)
	}
	switch {
	case strings.Contains(text, "ACCEPT: FAIL"):
		evs = append(evs, EvAcceptFail)
	case strings.Contains(text, "ACCEPT: PASS"):
		evs = append(evs, EvAcceptPass)
	}
	return evs
}

var factoryTrackers sync.Map // chat id -> *FactoryTracker

// factoryReport records a round's results for the chat and returns the block for the lead:
// the state of every task and the exceptions only the user decides.
func factoryReport(chatID string, res []supervisor.Result) string {
	v, _ := factoryTrackers.LoadOrStore(chatID, NewFactoryTracker(2))
	tr := v.(*FactoryTracker)
	var b strings.Builder
	b.WriteString("\n\nFactory (task states; at most 2 fix rounds per task):\n")
	for _, r := range res {
		if r.Skipped || r.Err != "" {
			continue
		}
		for _, ev := range factoryEventsFrom(r.Outcome.Text) {
			tr.Record(r.Task.ID, ev)
		}
		fmt.Fprintf(&b, "- %s: %s (fix rounds %d)\n", r.Task.ID, tr.State(r.Task.ID), tr.FixRounds(r.Task.ID))
	}
	if s := tr.Summary(); len(s.Exceptions) > 0 {
		b.WriteString("EXCEPTIONS (only the user decides these):\n")
		for _, e := range s.Exceptions {
			fmt.Fprintf(&b, "- %s: %s\n", e.TaskID, e.Reason)
		}
	}
	return b.String()
}
