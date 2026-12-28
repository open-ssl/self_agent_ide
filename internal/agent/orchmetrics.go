package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"selfide/internal/settings"
)

// execExploreLimit: an executor that makes this many steps in a row without changing anything (or
// building / testing) is stopped. It gets up to 20 exploratory steps before the stop. It lacks exact
// files and edits in its prompt: the lead gets that back in the report and sends a sharper task
// instead of paying for a long wander.
const execExploreLimit = 20

// execVerifyLimit: after its last edit an executor may take this many more steps (typecheck, a test,
// a diff). Past that it is re-running the world: it is stopped and its edits count as done; the lead
// checks the diff itself.
const execVerifyLimit = 6

// execRulesSiblings: added when the plan runs several tasks at once.
const execRulesSiblings = `
- Other executors edit other files at the same time as you. Touch ONLY the files named in your task: do not open, edit or "fix" any other file, even if it looks related.
- Start with the first edit at once: the files and the change are given above, do not explore the repository, do not run git status/log/diff.
- A project-wide check (typecheck, build, tests) may fail because of THEIR unfinished work. Run only the check named in your acceptance, scoped to your files; report a failure only if it points into your files.
- If the task cannot be done in your files alone, stop and say which file and which change is missing. Do not widen the task yourself.`

// orchParallel: how many executor tasks run at once (settings supervisor.parallel; default 4, 1..8).
func (m *Manager) orchParallel() int {
	n := 4
	if m.settings != nil {
		if v, ok := settings.Dig(m.settings.Get(), "supervisor", "parallel").(float64); ok {
			n = int(v)
		}
	}
	return min(max(n, 1), 8)
}

// execJunkLimit: junk shell steps (see junkRe) an executor may take before it is stopped.
const execJunkLimit = 4

// execIdleLimit: steps without a change an edit task may take; scales with the files it was given
// (12 + 6 per scope file, cap 40). No scope: execExploreLimit.
func execIdleLimit(scope int) int {
	if scope <= 0 {
		return execExploreLimit
	}
	return min(12+6*scope, 40)
}

// junkRe: only whole-suite runs and listing the IDE's own config. git status/log/diff and
// single-file or single-package tests are allowed.
var junkRe = regexp.MustCompile(`(?i)(\b(ls|find|tree|cat|du)\b[^|;&]*\.self_ide|\bmake\s+(test|build|dmg)\b|\bgo\s+test\s+(\S+\s+)*\./\.\.\.(\s|$)|\bpnpm\s+(test|install|build)\b)`)

// inScope: a Read of a file named in the task scope (exact path or path suffix either way).
func inScope(scope []string, in map[string]any) bool {
	p, _ := in["file_path"].(string)
	if p == "" {
		return false
	}
	p = filepath.ToSlash(p)
	for _, s := range scope {
		s = strings.TrimPrefix(filepath.ToSlash(s), "./")
		if s != "" && (p == s || strings.HasSuffix(p, "/"+s)) {
			return true
		}
	}
	return false
}

// changeRe: shell commands that change files or verify the change (not exploration).
var changeRe = regexp.MustCompile(`(?i)(sed\s+-i|\btee\b|git\s+(apply|checkout|restore|add)|\bpatch\b|\bmv\b|\bcp\b|gofmt|goimports|go\s+(build|test|vet)|\bmake\b|\bpnpm\b|\bnpm\b|\bnpx\b|\btsc\b|vitest|>)`)

// taskStats: what one executor task did, for the orchestration log and the exploration limit.
type taskStats struct {
	mu        sync.Mutex
	Tier      string
	Role      string // the agent role that ran the task (agentcfg)
	Model     string
	Steps     int
	Tools     map[string]int
	Edits     int
	idle      int  // steps since the last change
	sinceEdit int  // steps since the last edit (once there was one)
	Trimmed   bool // stopped for verifying too long after its edits
	Stalled   bool
	Junk      bool // stopped for repeated junk shell steps
	junk      int
	started   time.Time
	Duration  time.Duration
	scope     []string // files named in the task: reading them is not idle
}

func (s *taskStats) idleLimit() int { return execIdleLimit(len(s.scope)) }

// add records a step; true when the task just hit the exploration limit.
func (s *taskStats) add(name string, in map[string]any, limit bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Steps++
	if name == "" {
		return false
	}
	name, in = execTool(name, in)
	s.Tools[name]++
	changes, edit := false, false
	switch name {
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		changes, edit = true, true
	case "Read":
		if inScope(s.scope, in) {
			// A scope read is neither progress nor idle.
			if s.Edits > 0 {
				s.sinceEdit++
			}
			return false
		}
	case "Bash":
		cmd, _ := in["command"].(string)
		changes = changeRe.MatchString(cmd)
		if junkRe.MatchString(cmd) {
			s.junk++
			changes = false
			if limit && !s.Trimmed && !s.Stalled && !s.Junk && s.junk >= execJunkLimit {
				s.Junk = true
				return true
			}
		}
	}
	if edit {
		s.Edits++
		s.sinceEdit = 0
	} else if s.Edits > 0 {
		s.sinceEdit++
	}
	if changes {
		s.idle = 0
	} else {
		s.idle++
	}
	// Too many steps after the last edit: it is re-verifying (builds count: they are not edits).
	if limit && !s.Trimmed && !s.Stalled && s.Edits > 0 && s.sinceEdit > execVerifyLimit {
		s.Trimmed = true
		return true
	}
	if limit && !s.Trimmed && !s.Stalled && s.idle >= s.idleLimit() {
		s.Stalled = true
		return true
	}
	return false
}

func (o *orchestration) stat(id, tier, model string) *taskStats {
	o.smu.Lock()
	defer o.smu.Unlock()
	if o.stats == nil {
		o.stats = map[string]*taskStats{}
	}
	s := &taskStats{Tier: tier, Model: model, Tools: map[string]int{}, started: time.Now()}
	o.stats[id] = s
	return s
}

// logOn: decision logging is switched on in Settings (the routing log's switch).
func (m *Manager) logOn() bool {
	if m.settings == nil {
		return false
	}
	on, _ := settings.Dig(m.settings.Get(), "routing", "logDecisions").(bool)
	return on
}

// appendLog adds one JSON line to ~/.self_ide/<name> (append-only: not a document, so no temp+rename).
func appendLog(name string, rec any) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	routeLogMu.Lock()
	defer routeLogMu.Unlock()
	f, err := os.OpenFile(filepath.Join(home, ".self_ide", name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// roundRecord: one plan → executors round for ~/.self_ide/orchestration-log.jsonl. The lead's own turns
// (time, cost) are in routing-log.jsonl with orchestrated=true; compare both against the other modes.
func (o *orchestration) roundRecord(chatID, modeID string, round int, wall time.Duration, tasks []taskOutcome) map[string]any {
	o.smu.Lock()
	defer o.smu.Unlock()
	var list []map[string]any
	for _, t := range tasks {
		rec := map[string]any{"id": t.id, "title": t.title, "failed": t.failed, "durationMs": t.dur.Milliseconds(), "resultChars": t.chars}
		if s := o.stats[t.id]; s != nil {
			s.mu.Lock()
			rec["tier"], rec["model"], rec["steps"], rec["tools"], rec["edits"], rec["stalled"], rec["role"] = s.Tier, s.Model, s.Steps, s.Tools, s.Edits, s.Stalled, s.Role
			s.mu.Unlock()
		}
		list = append(list, rec)
	}
	var sum time.Duration
	for _, t := range tasks {
		sum += t.dur
	}
	// speedup = the tasks' own time over the round's wall time (1.0 = they ran one after another).
	speedup := 0.0
	if wall > 0 {
		speedup = float64(sum) / float64(wall)
	}
	return map[string]any{"ts": time.Now().UnixMilli(), "chatId": chatID, "mode": modeID, "stage": "execution", "round": round, "wallMs": wall.Milliseconds(), "taskSumMs": sum.Milliseconds(), "speedup": speedup, "tasks": list}
}

type taskOutcome struct {
	id, title string
	failed    bool
	dur       time.Duration
	chars     int
}
