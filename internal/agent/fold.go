package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Post-turn folding of spent tool-call arguments: in turns older than the last foldKeepTurns user
// prompts, bulky inputs of finished calls (a Write's content, an Edit's strings, a long Bash
// script) are replaced by a short note (path, size, lines). The tool_use block, its id, name and
// the other input fields stay, so every tool_use keeps its tool_result.

const (
	// foldKeepTurns: only the last prompt's turn stays verbatim (the model may still refer to it).
	foldKeepTurns = 1
	foldMinChars  = 1_200 // smaller arguments stay as they are
	// foldMinBash: a finished shell command is rarely re-read; heredocs and pipelines fold earlier.
	foldMinBash = 500
	// FoldMinSaved: a rewrite breaks the prompt cache from the first changed line, so folding alone
	// is applied only once it saves this much (≈5k tokens); a rewrite that happens anyway folds too.
	FoldMinSaved = 20_000
)

// FoldStats: what FoldInputs replaced.
type FoldStats struct {
	Calls int `json:"calls"`
	Chars int `json:"chars"`
}

// foldFields: per tool, the input fields that may be folded.
var foldFields = map[string][]string{
	"Write":        {"content"},
	"Edit":         {"old_string", "new_string"},
	"MultiEdit":    {"edits"},
	"NotebookEdit": {"new_source"},
	"Bash":         {"command"},
}

// FoldMarker starts every folded argument (never folded twice).
const FoldMarker = "[folded by Self IDE: "

func foldNote(tool, field string, v any) (string, int) {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	default:
		b, _ := json.Marshal(x)
		s = string(b)
	}
	min := foldMinChars
	if tool == "Bash" {
		min = foldMinBash
	}
	if len(s) < min || strings.HasPrefix(s, FoldMarker) {
		return "", 0
	}
	first := strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
	if len(first) > 80 {
		first = first[:80] + "…"
	}
	note := fmt.Sprintf("%s%s, %d lines, %d chars; already executed, starts: %q]", FoldMarker, field, strings.Count(s, "\n")+1, len(s), first)
	return note, len(s) - len(note)
}

// FoldInputs folds old bulky tool-call arguments in a CLI session transcript (JSONL).
func FoldInputs(data []byte, keep int) ([]byte, FoldStats) {
	var st FoldStats
	lines := bytes.Split(data, []byte("\n"))
	docs := make([]map[string]any, len(lines))
	var prompts []int
	for i, l := range lines {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		var d map[string]any
		if json.Unmarshal(l, &d) != nil {
			continue
		}
		if side, _ := d["isSidechain"].(bool); side {
			continue
		}
		docs[i] = d
		if d["type"] == "user" && isPrompt(d) {
			prompts = append(prompts, i)
		}
	}
	if keep <= 0 || len(prompts) < keep {
		return data, st
	}
	cut := prompts[len(prompts)-keep]
	for i := 0; i < cut; i++ {
		d := docs[i]
		if d == nil || d["type"] != "assistant" {
			continue
		}
		msg, _ := d["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		changed := false
		for _, b := range blocks {
			blk, _ := b.(map[string]any)
			if blk["type"] != "tool_use" {
				continue
			}
			name, _ := blk["name"].(string)
			in, _ := blk["input"].(map[string]any)
			folded := false
			for _, f := range foldFields[name] {
				if note, saved := foldNote(name, f, in[f]); note != "" {
					in[f], folded, changed = note, true, true
					st.Chars += saved
				}
			}
			if folded {
				st.Calls++
			}
		}
		if changed {
			if out, err := json.Marshal(d); err == nil {
				lines[i] = out
			}
		}
	}
	if st.Calls == 0 {
		return data, st
	}
	return bytes.Join(lines, []byte("\n")), st
}

func isPrompt(d map[string]any) bool {
	msg, _ := d["message"].(map[string]any)
	switch c := msg["content"].(type) {
	case string:
		return true
	case []any:
		for _, b := range c {
			if blk, _ := b.(map[string]any); blk["type"] == "tool_result" {
				return false
			}
		}
		return true
	}
	return false
}

// pairs lists the transcript's tool_use ids and tool_result ids, in order (non-JSON lines skipped).
func pairs(data []byte) (uses, results []string) {
	for _, l := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		var d struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(l, &d) != nil {
			continue
		}
		var blocks []struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			ToolUseID string `json:"tool_use_id"`
		}
		if json.Unmarshal(d.Message.Content, &blocks) != nil {
			continue // string content
		}
		for _, b := range blocks {
			switch b.Type {
			case "tool_use", "server_tool_use":
				uses = append(uses, b.ID)
			case "tool_result":
				results = append(results, b.ToolUseID)
			}
		}
	}
	return uses, results
}

// CheckIntegrity: a rewritten transcript keeps the original's lines (count), every tool_use and
// every tool_result with the same ids in the same order, and stays valid JSONL. Rewrites that fail
// it are dropped, so --resume never sees a broken history.
func CheckIntegrity(before, after []byte) error {
	lb, la := bytes.Split(before, []byte("\n")), bytes.Split(after, []byte("\n"))
	if len(lb) != len(la) {
		return fmt.Errorf("line count changed (%d → %d)", len(lb), len(la))
	}
	for i := range la {
		if !bytes.Equal(lb[i], la[i]) && !json.Valid(la[i]) {
			return fmt.Errorf("line %d is no longer valid JSON", i+1)
		}
	}
	u1, r1 := pairs(before)
	u2, r2 := pairs(after)
	if strings.Join(u1, ",") != strings.Join(u2, ",") || strings.Join(r1, ",") != strings.Join(r2, ",") {
		return fmt.Errorf("tool_use/tool_result pairs changed")
	}
	return nil
}
