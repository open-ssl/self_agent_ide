package imgctx

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"selfide/internal/store"
)

// Large text reads: a whole-file Read (no offset/limit) of a big text file is blocked inside the
// turn. Post-turn processing only shrinks results of earlier turns, so within one turn such a
// result (e.g. a 2,300-line script ≈ 26k tokens) is re-read on every following call.

const (
	LargeReadLines = 500
	LargeReadBytes = 40_000
)

// decideText: Block for a whole-file Read of a large text file; zero decision otherwise.
func decideText(in HookInput) HookDecision {
	ti := in.ToolInput
	if ti.Offset != nil || ti.Limit != nil || ti.Pages != nil || ti.FilePath == "" {
		return HookDecision{}
	}
	switch strings.ToLower(filepath.Ext(ti.FilePath)) {
	case ".pdf", ".ipynb":
		return HookDecision{}
	}
	st, err := os.Stat(ti.FilePath)
	if err != nil || st.IsDir() || st.Size() < 2_000 {
		return HookDecision{}
	}
	data, err := os.ReadFile(ti.FilePath)
	if err != nil || bytes.IndexByte(data[:min(len(data), 8_000)], 0) >= 0 {
		return HookDecision{}
	}
	lines := bytes.Count(data, []byte{'\n'}) + 1
	if lines <= LargeReadLines && len(data) <= LargeReadBytes {
		return HookDecision{}
	}
	return HookDecision{Block: fmt.Sprintf(
		"Self IDE: %s has %d lines (%d KB, ≈%dk tokens) — too large to Read whole. "+
			"Grep it for the symbols/settings you need (-n, head_limit), then Read only those ranges with offset/limit (≤ 200 lines).",
		filepath.Base(ti.FilePath), lines, len(data)/1024, len(data)/3500)}
}

// EnvTurn: the per-turn id the IDE passes to the hook (re-reads are tracked per turn).
const EnvTurn = "SELF_IDE_TURN"

func readsDir() string { return filepath.Join(store.AppDir(), "cache", "reads") }

// NewTurnID: a fresh id for one turn; registries older than a day are removed on the way.
func NewTurnID() string {
	if old, _ := filepath.Glob(filepath.Join(readsDir(), "*.json")); len(old) > 0 {
		for _, f := range old {
			if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
				_ = os.Remove(f)
			}
		}
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func readsPath(session, turn string) string {
	return filepath.Join(readsDir(), safeName(session)+"-"+safeName(turn)+".json")
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == '.' {
			return '_'
		}
		return r
	}, s)
}

func intArg(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case string:
		n, err := strconv.Atoi(x)
		return n, err == nil
	}
	return 0, false
}

// readRange: the lines [from, to) a Read covers (to = 0: to the end).
func readRange(in HookInput) (int, int) {
	off, _ := intArg(in.ToolInput.Offset)
	if off < 1 {
		off = 1
	}
	if l, ok := intArg(in.ToolInput.Limit); ok && l > 0 {
		return off, off + l
	}
	return off, 0
}

func covers(a [2]int, from, to int) bool {
	if a[0] > from {
		return false
	}
	return a[1] == 0 || (to != 0 && to <= a[1])
}

// decideRepeat blocks a Read whose range is already in this turn's context (same file version);
// records the range otherwise. Fails open.
func decideRepeat(in HookInput, turn string) HookDecision {
	p := in.ToolInput.FilePath
	if in.SessionID == "" || turn == "" || p == "" {
		return HookDecision{}
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return HookDecision{}
	}
	key := fmt.Sprintf("%s|%d|%d", p, st.Size(), st.ModTime().UnixNano())
	path := readsPath(in.SessionID, turn)
	reads := map[string][][2]int{}
	store.ReadJSON(path, &reads)
	from, to := readRange(in)
	for _, r := range reads[key] {
		if covers(r, from, to) {
			return HookDecision{Block: fmt.Sprintf("Self IDE: lines %d–%s of %s are already in your context from an earlier Read in this turn and the file has not changed. Use that result; do not re-read it.",
				from, endLabel(to), filepath.Base(p))}
		}
	}
	reads[key] = append(reads[key], [2]int{from, to})
	_ = store.WriteJSON(path, reads)
	return HookDecision{}
}

func endLabel(to int) string {
	if to == 0 {
		return "end"
	}
	return strconv.Itoa(to - 1)
}

// decideSearch blocks searches that dump whole trees: Grep content without head_limit and a
// match-everything Glob.
func decideSearch(in HookInput) HookDecision {
	ti := in.ToolInput
	switch in.ToolName {
	case "Grep":
		// One file is narrow enough: its matches are bounded by its size.
		if st, err := os.Stat(ti.Path); err == nil && !st.IsDir() {
			return HookDecision{}
		}
		if ti.OutputMode == "content" {
			// A specific file name or extension in glob is narrow enough on its own.
			if g := strings.TrimSpace(ti.Glob); g != "" && g != "*" && g != "**" && g != "**/*" && !strings.HasPrefix(g, "!") {
				return HookDecision{}
			}
			n, ok := intArg(ti.HeadLimit)
			if !ok {
				return HookDecision{Block: "Self IDE: Grep content mode requires head_limit. Narrow the path/glob or use output_mode \"files_with_matches\" first."}
			}
			if n > 250 {
				return HookDecision{Block: "Self IDE: Grep head_limit must be ≤ 250. Narrow the path/glob or use output_mode \"files_with_matches\" first."}
			}
		}
	case "Glob":
		pat := strings.TrimSpace(ti.Pattern)
		last := pat[strings.LastIndex(pat, "/")+1:]
		if last == "**" || last == "*" && strings.Contains(pat, "**") || pat == "*" || pat == "**/*.*" {
			return HookDecision{Block: "Self IDE: this Glob matches every file under the tree. Narrow it with a name or extension (e.g. **/*XAU*5m*.csv) or list one directory."}
		}
	}
	return HookDecision{}
}
