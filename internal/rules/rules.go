// Package rules: the general prompt rules every agent turn gets (access, speed, the verification
// loop). They live in one file, ~/.self_ide/rules.json, not in code: edit it by hand, in
// Settings → Rules or let an agent write it. The file is read on every request, so a change
// applies from the next message; the defaults below only fill what the file lacks.
package rules

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"selfide/internal/store"
)

type Rule struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Enabled: off = the rule is not sent.
	Enabled bool   `json:"enabled"`
	Text    string `json:"text"`
}

// Ordered ids; the loop rules take {limit} (settings → verificationLoopLimit).
const (
	Access       = "access"
	Speed        = "speed"
	ShellLoops   = "shell_loops"
	LoopLead     = "loop_lead"
	LoopSubagent = "loop_subagent"
	TestsKeep    = "tests_keep"
)

var IDs = []string{Access, Speed, ShellLoops, LoopLead, LoopSubagent, TestsKeep}

var defaults = map[string]Rule{
	Access: {Label: "Access", Description: "What agents may read and change on their own. Sent with every turn of every agent.", Enabled: true,
		Text: "Access: any read-only retrieval of data is allowed without asking whenever the task's context calls for it: code, databases (SELECT and other reads), mail, documents, tickets and any other source, through a shell, an MCP connector or any other tool that only reads. Do not stop to ask permission to read; do the check and report what you found. Direct changes in any source are forbidden without the user's agreement: file edits outside the task, INSERT/UPDATE/DELETE/DDL, sending or deleting mail, editing or deleting documents or tickets, deploys, pushes, any call that writes. The exception is a change the user has already agreed to earlier in this chat: carry that one out without asking again, and ask again for anything beyond it."},
	Speed: {Label: "Speed", Description: "Fewer model round trips: parallel calls, no re-reading.", Enabled: true,
		Text: "Speed: put all independent Read, Grep, Glob and Bash calls of one step into a single response (they run in parallel) instead of one call per message. Read the range you need, not the same file twice. Once you have enough to answer or to edit, stop gathering and do it; keep the answer to what was asked."},
	ShellLoops: {Label: "Shell loops", Description: "No long polling loops in shell commands.", Enabled: true,
		Text: "Shell loops: do not write shell loops (for/while with sleep, polling, retries) of more than 3 iterations, and keep the total wait of one command short (well under the tool timeout). Exceptions: when the repetition is the point of the task and a shorter loop would change the result (for example a required repeated check that must not be skipped). Otherwise check the state once or a few times, then report it and let the next turn check again; for a long wait start the work in the background."},
	LoopLead: {Label: "Verification loop (lead)", Description: "When the lead stops retrying. {limit} = the limit from General settings.", Enabled: true,
		Text: "Verification loop limit: {limit}. If {limit} attempts in a row fail with the same inputs (the same failing check or error, no new information), stop trying. Return control and say plainly that you do not know how to solve this problem, listing what you tried and the failing result."},
	LoopSubagent: {Label: "Verification loop (sub-agents)", Description: "The same for sub-agents. {limit} = their limit from General settings.", Enabled: true,
		Text: "Verification loop limit: {limit}. If {limit} attempts in a row fail with the same inputs (the same failing check or error, no new information), stop trying. Return control and say plainly that you do not know how to solve this problem, listing what you tried and the failing result."},
	TestsKeep: {Label: "Keep existing tests", Description: "Existing tests are not edited unless the logic they cover changed.", Enabled: true,
		Text: "Existing tests: do not change existing test files (*_test.go, *.test.ts(x), *.spec.*, tests/, __tests__/) except when the logic they cover has changed. New test files may be created. If an existing test must change, state it on its own line as `TEST-CHANGE: <path> | <reason>`."},
}

// Path: ~/.self_ide/rules.json.
func Path() string { return filepath.Join(store.AppDir(), "rules.json") }

type entry struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Enabled     *bool  `json:"enabled"`
	Text        string `json:"text"`
}

// Default: the built-in rule.
func Default(id string) Rule {
	r := defaults[id]
	r.ID = id
	return r
}

func read() (map[string]entry, error) {
	b, err := store.ConfigBytes(Path()) // the last valid version when a hand edit is broken
	m := map[string]entry{}
	if len(b) > 0 {
		if e := json.Unmarshal(b, &m); e != nil && err == nil {
			err = e
		}
	}
	return m, err
}

func merge(id string, m map[string]entry) Rule {
	r := Default(id)
	e, ok := m[id]
	if !ok {
		return r
	}
	if e.Label != "" {
		r.Label = e.Label
	}
	if e.Description != "" {
		r.Description = e.Description
	}
	if e.Enabled != nil {
		r.Enabled = *e.Enabled
	}
	if strings.TrimSpace(e.Text) != "" {
		r.Text = e.Text
	}
	return r
}

// Get: one rule from the file (missing parts = defaults).
func Get(id string) Rule {
	m, _ := read()
	return merge(id, m)
}

// Text: the text to send for the rule ("" when it is switched off). {limit} is replaced.
func Text(id string, limit int) string {
	r := Get(id)
	if !r.Enabled {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(r.Text, "{limit}", strconv.Itoa(limit)))
}

// List: every rule with the file's error, if the file is broken (the last valid version is used).
// A missing file is written with the defaults, so there is one to open and edit.
func List() ([]Rule, error) {
	m, err := read()
	out := make([]Rule, 0, len(IDs))
	for _, id := range IDs {
		out = append(out, merge(id, m))
	}
	if len(m) == 0 && err == nil {
		err = Save(out)
	}
	return out, err
}

// Save writes all rules to the file atomically.
func Save(list []Rule) error {
	m := map[string]entry{}
	for _, r := range list {
		if _, ok := defaults[r.ID]; !ok {
			return errors.New("unknown rule: " + r.ID)
		}
		if strings.TrimSpace(r.Text) == "" {
			r.Text = defaults[r.ID].Text
		}
		en := r.Enabled
		m[r.ID] = entry{Label: r.Label, Description: r.Description, Enabled: &en, Text: r.Text}
	}
	return store.WriteJSON(Path(), m)
}

// Reset: one rule back to its default.
func Reset(id string) (Rule, error) {
	if _, ok := defaults[id]; !ok {
		return Rule{}, errors.New("unknown rule: " + id)
	}
	list, _ := List()
	for i := range list {
		if list[i].ID == id {
			list[i] = Default(id)
		}
	}
	return Default(id), Save(list)
}

func validate(b []byte) error {
	var m map[string]entry
	if err := json.Unmarshal(b, &m); err != nil {
		return errors.New("rules.json must be an object of rules: " + err.Error())
	}
	for id := range m {
		if _, ok := defaults[id]; !ok {
			return errors.New("unknown rule: " + id)
		}
	}
	return nil
}

func init() { store.RegisterValidator("rules.json", validate) }
