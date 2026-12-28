package agent

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"selfide/internal/claude"
	"selfide/internal/safeguard"
	"selfide/internal/shell"
	"selfide/internal/workspaces"
)

// Permission offers: when a turn had calls blocked (by the Safe hook or the CLI's permission
// rules), the chat shows what was blocked with a rule that would allow it. The user answers
// "Yes, always" (the rule goes into the mode), "Yes, this time"; after an approval the IDE runs the blocked shell command itself (no new
// agent turn) and hands its output to the agent with the next message,
// "Yes, in all modes" (the rule goes to ~/.self_ide/permissions.json), "No", or "No, don't ask again" (the rule goes into the mode's permissionIgnore).
// The auto permission mode runs everything without asking: it never shows these offers.

type PermissionRule struct {
	Kind    string `json:"kind"`    // bash: Safe mode allowlist entry · tool: allowed tool rule
	Rule    string `json:"rule"`    // e.g. "docker exec" or "Bash(git push:*)"
	Command string `json:"command"` // what was blocked (shortened)
	Reason  string `json:"reason,omitempty"`
	// Full: the complete blocked shell command; the IDE runs it itself once the user approves.
	Full string `json:"full,omitempty"`
}

type PermissionAsk struct {
	ModeID    string           `json:"modeId"`
	ModeLabel string           `json:"modeLabel"`
	Rules     []PermissionRule `json:"rules"`
	Status    string           `json:"status"` // pending | always | once | no | never | expired
	// Live: the agent is waiting on this card (asked mid-turn by the Safe hook).
	Live bool `json:"live,omitempty"`
}

type allowOnce struct {
	Bash  []string
	Tools []string
}

var allowMarker = regexp.MustCompile(`\[allowlist: ([^\]]+)\]`)

// safeDenial turns a Safe hook refusal (a failed tool result) into a rule offer.
func safeDenial(content string, input any) (PermissionRule, bool) {
	if !strings.Contains(content, "Safe mode:") {
		return PermissionRule{}, false
	}
	m := allowMarker.FindStringSubmatch(content)
	if m == nil {
		return PermissionRule{}, false // blocked for a reason no allowlist entry can fix (writes, rm…)
	}
	reason := content
	if i := strings.Index(reason, "Safe mode:"); i >= 0 {
		reason = strings.TrimSpace(allowMarker.ReplaceAllString(reason[i+len("Safe mode:"):], ""))
	}
	return PermissionRule{Kind: "bash", Rule: strings.TrimSpace(m[1]), Command: commandOf(input), Reason: clip(reason, 300), Full: fullCommand(input)}, true
}

func fullCommand(input any) string {
	in, _ := input.(map[string]any)
	c, _ := in["command"].(string)
	return c
}

func commandOf(input any) string {
	in, _ := input.(map[string]any)
	if c, _ := in["command"].(string); c != "" {
		return clip(c, 400)
	}
	for _, k := range []string{"url", "file_path", "pattern"} {
		if v, _ := in[k].(string); v != "" {
			return v
		}
	}
	return ""
}

// toolRule: the --allowedTools rule that would allow a refused call.
func toolRule(d claude.Denial) PermissionRule {
	r := PermissionRule{Kind: "tool", Rule: d.Tool, Command: commandOf(d.Input), Reason: "Not allowed in this mode"}
	if d.Tool == "Bash" {
		r.Full = fullCommand(d.Input)
	}
	switch d.Tool {
	case "Bash":
		if p := safeguard.AllowSuggestion(r.Command); p != "" {
			r.Rule = "Bash(" + p + ":*)"
		}
	case "WebFetch":
		if u, err := url.Parse(r.Command); err == nil && u.Host != "" {
			r.Rule = "WebFetch(domain:" + u.Host + ")"
		}
	}
	return r
}

func addRule(list []PermissionRule, r PermissionRule, mode claude.Mode) []PermissionRule {
	if r.Rule == "" || slices.Contains(mode.PermissionIgnore, r.Rule) {
		return list
	}
	mode = withGlobalAllow(mode)
	if r.Kind == "bash" && slices.Contains(mode.BashAllowlist, r.Rule) || r.Kind == "tool" && slices.Contains(mode.AllowedTools, r.Rule) {
		return list
	}
	for _, x := range list {
		if x.Kind == r.Kind && x.Rule == r.Rule {
			return list
		}
	}
	return append(list, r)
}

// ResolvePermission answers an offer. rules: the (possibly edited) rule text per offered rule.
func (m *Manager) ResolvePermission(chatID, itemID, choice string, rules []string) error {
	if !slices.Contains([]string{"always", "global", "once", "no", "never"}, choice) {
		return errors.New("unknown choice " + choice)
	}
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil {
		m.mu.Unlock()
		return errors.New("Chat not found")
	}
	var it *Item
	for _, x := range c.Items {
		if x.ID == itemID && x.Permission != nil {
			it = x
		}
	}
	if it == nil || it.Permission.Status != "pending" {
		m.mu.Unlock()
		return errors.New("This offer was already answered")
	}
	ask := *it.Permission
	ask.Rules = slices.Clone(ask.Rules)
	for i := range ask.Rules {
		if i < len(rules) && strings.TrimSpace(rules[i]) != "" {
			ask.Rules[i].Rule = strings.TrimSpace(rules[i])
		}
	}
	ask.Status = choice
	it.Permission = &ask
	m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": it.ID, "patch": map[string]any{"permission": it.Permission}})
	m.persist(c, true)
	root := c.ProjectRoot
	waiter := m.liveWaiter(itemID)
	m.mu.Unlock()

	// The agent is waiting on this card: its answer goes straight to the hook; the command runs
	// in the agent's own turn, nothing is run by the IDE or carried to the next message.
	if waiter != nil {
		var rulesList, names []string
		for _, r := range ask.Rules {
			rulesList = append(rulesList, r.Rule)
			names = append(names, r.Rule)
		}
		var err error
		switch choice {
		case "always":
			err = m.updateMode(root, ask.ModeID, func(md map[string]any) { appendList(md, "bashAllowlist", rulesList) })
		case "global":
			err = addGlobalAllow(rulesList, nil)
		case "never":
			err = m.updateMode(root, ask.ModeID, func(md map[string]any) { appendList(md, "permissionIgnore", names) })
		}
		waiter <- choice
		return err
	}

	var once allowOnce
	var names []string
	for _, r := range ask.Rules {
		names = append(names, r.Rule)
		if r.Kind == "bash" {
			once.Bash = append(once.Bash, r.Rule)
		} else {
			once.Tools = append(once.Tools, r.Rule)
		}
	}
	switch choice {
	case "always":
		if err := m.updateMode(root, ask.ModeID, func(md map[string]any) {
			appendList(md, "bashAllowlist", once.Bash)
			appendList(md, "allowedTools", once.Tools)
		}); err != nil {
			return err
		}
		// "Yes, always" only extends the mode: nothing runs now; the agent may use the rules
		// from the next message on.
		m.mu.Lock()
		if c := m.load(chatID); c != nil {
			m.sysItem(c, "info", fmt.Sprintf("Allowed in the “%s” mode from now on: `%s`. Nothing was run; the agent can use it with your next message.", ask.ModeLabel, strings.Join(names, "`, `")))
			m.addCarry(c, "The user allowed in this mode: "+strings.Join(names, ", ")+". Use it when needed; nothing was run for you.")
		}
		m.mu.Unlock()
		return nil
	case "global":
		if err := addGlobalAllow(once.Bash, once.Tools); err != nil {
			return err
		}
		m.mu.Lock()
		if c := m.load(chatID); c != nil {
			m.sysItem(c, "info", fmt.Sprintf("Allowed in all modes from now on: `%s`. Nothing was run; the agent can use it with your next message.", strings.Join(names, "`, `")))
			m.addCarry(c, "The user allowed in all modes: "+strings.Join(names, ", ")+". Use it when needed; nothing was run for you.")
		}
		m.mu.Unlock()
		return nil
	case "never":
		return m.updateMode(root, ask.ModeID, func(md map[string]any) { appendList(md, "permissionIgnore", names) })
	case "no":
		return nil
	}
	// "Yes, only this time": the turn is over, so the IDE runs the approved commands itself
	// instead of waking the agent.
	// Their output reaches the agent with the next message.
	var cmds []string
	var other []string
	for _, r := range ask.Rules {
		if r.Full != "" {
			if !slices.Contains(cmds, r.Full) {
				cmds = append(cmds, r.Full)
			}
		} else {
			other = append(other, r.Rule)
		}
	}
	if len(other) > 0 {
		m.mu.Lock()
		if c := m.load(chatID); c != nil {
			m.sysItem(c, "info", "Allowed "+"`"+strings.Join(other, "`, `")+"`"+". The agent can use it with your next message.")
			m.addCarry(c, "The user allowed "+strings.Join(other, ", ")+" after the previous turn; retry what was blocked if still needed.")
		}
		m.mu.Unlock()
	}
	for _, cmd := range cmds {
		go m.runApproved(chatID, root, cmd)
	}
	return nil
}

// approvedTimeout: an approved command run by the IDE is stopped after this long.
var approvedTimeout = 5 * time.Minute

// runShell runs a command in the user's shell (replaced in tests).
var runShell = func(ctx context.Context, dir, command string) ([]byte, error) {
	sh := shell.UserShell()
	cmd := exec.CommandContext(ctx, sh, shell.CommandArgs(sh, command)...)
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

// runApproved runs one approved shell command in the project and shows it as a Bash item.
func (m *Manager) runApproved(chatID, root, command string) {
	m.mu.Lock()
	c := m.load(chatID)
	if c == nil {
		m.mu.Unlock()
		return
	}
	it := &Item{Kind: "tool", ID: newID(), Name: "Bash", Ts: now(),
		Input: map[string]any{"command": command, "description": "Approved by you · run by the IDE"}}
	m.push(c, it)
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), approvedTimeout)
	defer cancel()
	out, err := runShell(ctx, root, command)
	res := string(out)
	if len(res) > 30_000 {
		res = res[:15_000] + "\n…\n" + res[len(res)-15_000:]
	}
	isErr := err != nil
	if isErr {
		if ctx.Err() != nil {
			res += "\n[stopped after " + approvedTimeout.String() + "]"
		} else if res == "" {
			res = err.Error()
		} else {
			res += "\n[" + err.Error() + "]"
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	it.Result, it.IsError = &res, &isErr
	m.emit(Event{"type": "itemUpdate", "chatId": chatID, "id": it.ID, "patch": map[string]any{"result": res, "isError": isErr}})
	status := "succeeded"
	if isErr {
		status = "failed"
	}
	m.addCarry(c, fmt.Sprintf("After your previous turn the user approved a blocked command and the IDE ran it (%s):\n$ %s\n%s", status, command, CompactToolResult("Bash", nil, res)))
	m.persist(c, true)
}

// addCarry queues a note for the agent; it is prepended to the next message. Caller holds m.mu.
func (m *Manager) addCarry(c *Chat, note string) {
	if c.Carry != "" {
		c.Carry += "\n\n"
	}
	c.Carry += note
	m.persist(c, false)
}

func appendList(md map[string]any, key string, vals []string) {
	if len(vals) == 0 {
		return
	}
	var cur []any
	switch v := md[key].(type) {
	case []any:
		cur = v
	case []string:
		for _, s := range v {
			cur = append(cur, s)
		}
	}
	for _, v := range vals {
		if !slices.Contains(cur, any(v)) {
			cur = append(cur, v)
		}
	}
	md[key] = cur
}

// updateMode changes a mode where it is defined: the project's workspace (an inherited mode
// records the change as overrides) or the global Agent Modes.
func (m *Manager) updateMode(root, modeID string, f func(map[string]any)) error {
	if m.Workspaces != nil {
		ws := m.workspace(root)
		if ws.Modes != nil {
			for i, raw := range ws.Modes {
				if raw["id"] != modeID {
					continue
				}
				if _, inherited := raw["extends"].(map[string]any); inherited {
					var resolved map[string]any
					for _, x := range m.ModesFor(root) {
						if x["id"] == modeID {
							resolved = x
						}
					}
					if resolved == nil {
						return errors.New("mode not found: " + modeID)
					}
					tmp := map[string]any{}
					for _, k := range []string{"bashAllowlist", "allowedTools", "permissionIgnore"} {
						tmp[k] = resolved[k]
					}
					f(tmp)
					ov, _ := raw["overrides"].(map[string]any)
					if ov == nil {
						ov = map[string]any{}
					}
					for k, v := range tmp {
						if v != nil {
							ov[k] = v
						}
					}
					raw["overrides"] = ov
				} else {
					f(raw)
				}
				ws.Modes[i] = raw
				return m.saveWorkspace(ws)
			}
		}
	}
	list := m.settings.GetModes("")
	for _, md := range list {
		if md["id"] == modeID {
			f(md)
			return m.settings.SetModes(list)
		}
	}
	return errors.New("mode not found: " + modeID)
}

func (m *Manager) saveWorkspace(w workspaces.Workspace) error {
	all := m.Workspaces.List()
	for i := range all {
		if all[i].ID == w.ID {
			all[i] = w
		}
	}
	return m.Workspaces.Save(all)
}
