// Package safeguard: the Safe mode PreToolUse hook. Default is deny: a Bash
// command runs only if every part is allowlisted and nothing writes to files.
package safeguard

import (
	"bufio"
	"encoding/json"
	"fmt"
	"github.com/open-ssl/harness_ade_core/prefix"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Result struct {
	Allow  bool
	Reason string
}

var (
	alwaysDeny  = regexp.MustCompile(`\b(sudo|su|rm|rmdir|mv|dd|mkfs|shred|truncate|chmod|chown|kill|killall|pkill|reboot|shutdown|launchctl)\b`)
	sqlReadonly = regexp.MustCompile(`(?i)^\s*(select|show|explain|describe|desc|with|\\d\S*|\\l|\\dt)\b`)
	sqlWrite    = regexp.MustCompile(`(?i)\b(insert|update|delete|drop|alter|create|truncate|grant|revoke|merge|replace|vacuum|copy)\b`)
	quotedRe    = regexp.MustCompile(`'[^']*'|"(?:\\.|[^"])*"`)
	tokenRe     = regexp.MustCompile(`'[^']*'|"(?:\\.|[^"])*"|\S+`)
	envPrefix   = regexp.MustCompile(`^(\w+=\S*\s+)+`)
	substRe     = regexp.MustCompile("\\$\\(|`|<\\(|>\\(")
	sedInPlace  = regexp.MustCompile(`\s-i\b`)
	findExec    = regexp.MustCompile(`\s-(delete|exec|execdir|ok)\b`)
	curlWrite   = regexp.MustCompile(`(?i)\s(-X\s*(POST|PUT|DELETE|PATCH)|-d|--data\S*|-F|--form|-T|--upload-file|-o|-O|--output)\b`)
	sshValueOpt = regexp.MustCompile(`^-[bcDEeFIiJLlmOopQRSWw]$`)
	sqlClient   = regexp.MustCompile(`^(psql|mysql|sqlite3)\b`)
	spaces      = regexp.MustCompile(`\s+`)
)

// SplitSegments splits on ; && || | and newlines, respecting quotes.
func SplitSegments(cmd string) []string {
	var segs []string
	var cur strings.Builder
	var q byte
	push := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			segs = append(segs, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if q != 0 {
			if c == q && (i == 0 || cmd[i-1] != '\\') {
				q = 0
			}
			cur.WriteByte(c)
			continue
		}
		if c == '\'' || c == '"' {
			q = c
			cur.WriteByte(c)
			continue
		}
		if c == ';' || c == '\n' || c == '|' || (c == '&' && i+1 < len(cmd) && cmd[i+1] == '&') {
			push()
			if (c == '|' && i+1 < len(cmd) && cmd[i+1] == '|') || c == '&' {
				i++
			}
			continue
		}
		cur.WriteByte(c)
	}
	push()
	return segs
}

func tokens(seg string) []string {
	raw := tokenRe.FindAllString(seg, -1)
	out := make([]string, len(raw))
	for i, t := range raw {
		if len(t) >= 2 && (t[0] == '\'' || t[0] == '"') && t[len(t)-1] == t[0] {
			t = t[1 : len(t)-1]
		}
		out[i] = t
	}
	return out
}

func unquoted(s string) string { return quotedRe.ReplaceAllString(s, `""`) }

// findRedirect returns the first output redirection that is not to /dev/null or an fd (2>&1).
func findRedirect(bare string) string {
	for i := 0; i < len(bare); i++ {
		if bare[i] != '>' {
			continue
		}
		start := i
		if i > 0 && bare[i-1] >= '0' && bare[i-1] <= '9' {
			start = i - 1
		}
		j := i + 1
		if j < len(bare) && bare[j] == '>' {
			j++
		}
		k := j
		for k < len(bare) && (bare[k] == ' ' || bare[k] == '\t') {
			k++
		}
		end := k
		for end < len(bare) && bare[end] != ' ' && bare[end] != '\t' && bare[end] != '\n' {
			end++
		}
		target := bare[k:end]
		if target == "" || strings.HasPrefix(target, "/dev/null") || (len(target) >= 2 && target[0] == '&' && target[1] >= '0' && target[1] <= '9') {
			i = j - 1
			continue
		}
		return bare[start:end]
	}
	return ""
}

func matchesAllowlist(seg string, allow []string) bool {
	norm := envPrefix.ReplaceAllString(seg, "")
	for _, a := range allow {
		if a == "*" || norm == a || strings.HasPrefix(norm, a+" ") {
			return true
		}
	}
	return false
}

func Classify(command string, allow []string) Result {
	cmd, bodies := splitHeredocs(command)
	sqlStdin := false
	for _, b := range bodies {
		switch {
		case sqlAnywhere.MatchString(cmd):
			// Read by a SQL client (directly or through ssh / docker exec / sh -c).
			if r := readOnlySQL(b); !r.Allow {
				return r
			}
			sqlStdin = true
		case shellStdin.MatchString(cmd):
			// A shell reads it: the body is commands.
			if r := classify(b, allow, 1, false); !r.Allow {
				return r
			}
		}
	}
	return classify(cmd, allow, 0, sqlStdin)
}

var (
	heredocRe   = regexp.MustCompile(`<<(-?)\s*(['"]?)([A-Za-z_]\w*)(['"]?)`)
	sqlAnywhere = regexp.MustCompile(`\b(psql|mysql|sqlite3)\b`)
	shellStdin  = regexp.MustCompile(`(^|[\s|;&])(sh|bash|zsh)(\s+-s)?\s*<HEREDOC|^\s*ssh\s+(-\S+\s+)*\S+\s*<HEREDOC`)
	sqlStmtOK   = regexp.MustCompile(`(?i)^\s*(begin(\s+(read\s+only|transaction(\s+read\s+only)?))?|start\s+transaction(\s+read\s+only)?|commit|rollback|end|set\s+(local\s+)?(statement_timeout|search_path|timezone|time\s+zone|transaction\s+read\s+only|session\s+characteristics\s+as\s+transaction\s+read\s+only)\b.*|\\\S+.*)\s*$`)
	sqlComment  = regexp.MustCompile(`(?m)--.*$`)
)

// splitHeredocs removes here-document bodies from a command: they are stdin data, not shell.
func splitHeredocs(cmd string) (string, []string) {
	var bodies []string
	for {
		m := heredocRe.FindStringSubmatchIndex(cmd)
		if m == nil {
			return cmd, bodies
		}
		tag := cmd[m[6]:m[7]]
		stripTabs := cmd[m[2]:m[3]] == "-"
		nl := strings.IndexByte(cmd[m[1]:], '\n')
		if nl < 0 {
			return cmd, bodies
		}
		start := m[1] + nl + 1
		lines := strings.SplitAfter(cmd[start:], "\n")
		end, after := len(cmd), len(cmd)
		pos := start
		for _, l := range lines {
			t := strings.TrimRight(l, "\n")
			if stripTabs {
				t = strings.TrimLeft(t, "\t")
			}
			if t == tag {
				end, after = pos, pos+len(l)
				break
			}
			pos += len(l)
		}
		bodies = append(bodies, cmd[start:end])
		// Keep the command line, drop the body and its terminator. The marker becomes "<HEREDOC"
		// so it is not matched again (stdin redirection, not a write).
		cmd = cmd[:m[0]] + "<HEREDOC" + cmd[m[1]:start] + cmd[after:]
	}
}

// readOnlySQL: every statement is a read (SELECT/SHOW/EXPLAIN/WITH…SELECT) or transaction control.
func readOnlySQL(body string) Result {
	for _, st := range strings.Split(sqlComment.ReplaceAllString(body, ""), ";") {
		st = strings.TrimSpace(st)
		if st == "" || sqlStmtOK.MatchString(st) {
			continue
		}
		if !sqlReadonly.MatchString(st) || sqlWrite.MatchString(st) {
			s := st
			if len(s) > 60 {
				s = s[:60] + "…"
			}
			return Result{false, "Only read-only SQL is allowed in Safe mode: " + s}
		}
	}
	return Result{true, "ok"}
}

// AllowSuggestion: the allowlist entry for a command's first part (used for permission offers).
func AllowSuggestion(cmd string) string {
	segs := SplitSegments(cmd)
	if len(segs) == 0 {
		return ""
	}
	return allowSuggestion(segs[0])
}

// allowSuggestion: the allowlist entry that would let seg run (tool + subcommand when there is one).
func allowSuggestion(seg string) string {
	t := tokens(envPrefix.ReplaceAllString(seg, ""))
	if len(t) == 0 {
		return ""
	}
	if len(t) > 1 && !hostFirst[t[0]] && subcommand.MatchString(t[1]) {
		return t[0] + " " + t[1]
	}
	return t[0]
}

// hostFirst: commands whose first argument is a host, not a subcommand ("ssh raf" → rule "ssh").
var hostFirst = map[string]bool{"ssh": true, "scp": true, "sftp": true, "rsync": true, "mosh": true, "ping": true, "telnet": true, "nc": true, "curl": true, "wget": true}

var subcommand = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func classify(command string, allow []string, depth int, sqlStdin bool) Result {
	deny := func(f string, a ...any) Result { return Result{false, fmt.Sprintf(f, a...)} }
	if depth > 4 {
		return deny("Command nesting is too deep")
	}
	bare := unquoted(command)
	if substRe.MatchString(bare) {
		return deny("Command substitution is not allowed in Safe mode")
	}
	if r := findRedirect(bare); r != "" {
		return deny("Writing to a file (%s) is not allowed in Safe mode", r)
	}
	for _, seg := range SplitSegments(command) {
		t := tokens(seg)
		if len(t) == 0 {
			continue
		}
		head := spaces.Split(unquoted(seg), -1)
		if len(head) > 2 {
			head = head[:2]
		}
		if alwaysDeny.MatchString(strings.Join(head, " ")) {
			return deny("Command \"%s\" modifies the system and is not allowed in Safe mode", t[0])
		}
		// Wrappers that only carry a command: what counts is the command inside.
		if inner, ok := wrapped(t, tokenRe.FindAllString(seg, -1)); ok {
			if inner == "" {
				return deny("%s without a command is not allowed in Safe mode", strings.Join(t[:min(2, len(t))], " "))
			}
			if r := classify(inner, allow, depth+1, sqlStdin); !r.Allow {
				return deny("%s: %s", t[0], r.Reason)
			}
			continue
		}
		if !matchesAllowlist(seg, allow) {
			s := seg
			if len(s) > 80 {
				s = s[:80]
			}
			return deny("Command \"%s\" is not in the Safe mode allowlist [allowlist: %s]", s, allowSuggestion(seg))
		}
		if strings.HasPrefix(seg, "sed") && sedInPlace.MatchString(seg) {
			return deny("sed -i modifies files")
		}
		if strings.HasPrefix(seg, "find") && findExec.MatchString(seg) {
			return deny("find with -delete/-exec is not allowed")
		}
		if strings.HasPrefix(seg, "curl") && curlWrite.MatchString(seg) {
			return deny("curl is allowed read-only (GET without saving files)")
		}
		if t[0] == "ssh" {
			args := t[1:]
			i := 0
			for i < len(args) && strings.HasPrefix(args[i], "-") {
				if sshValueOpt.MatchString(args[i]) {
					i += 2
				} else {
					i++
				}
			}
			if i+1 >= len(args) {
				return deny("Interactive ssh without a command is not allowed")
			}
			if r := classify(strings.Join(args[i+1:], " "), allow, depth+1, sqlStdin); !r.Allow {
				return deny("ssh: %s", r.Reason)
			}
		}
		if sqlClient.MatchString(seg) {
			query := ""
			for qi, x := range t {
				if x == "-c" || x == "-e" || x == "--command" || x == "--execute" {
					if qi+1 < len(t) {
						query = t[qi+1]
					}
					break
				}
			}
			if query == "" && t[0] == "sqlite3" {
				query = t[len(t)-1]
			}
			if query == "" && sqlStdin {
				continue // the query comes from a here-document, already checked as read-only
			}
			if query == "" || len(t) < 2 {
				return deny("SQL client is allowed only with a query via -c/-e or a read-only here-document")
			}
			if !sqlReadonly.MatchString(query) || sqlWrite.MatchString(query) {
				return deny("Only read-only SQL queries are allowed (SELECT/SHOW/EXPLAIN)")
			}
		}
	}
	return Result{true, "ok"}
}

var writeTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// RunHook is the Claude Code PreToolUse hook (`Self IDE --safe-hook`). Exit 2 blocks the call
// and shows stderr to the model. Fails closed.
func RunHook() int {
	fail := func(msg string) int { fmt.Fprint(os.Stderr, "Safe mode: "+msg); return 2 }
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fail("failed to check the call (" + err.Error() + ")")
	}
	var p struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			Command  any    `json:"command"`
			FilePath string `json:"file_path"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(in, &p); err != nil {
		return fail("failed to check the call (" + err.Error() + ")")
	}
	if blocked, msg := TestGuardBlocks(p.ToolName, p.ToolInput.FilePath); blocked {
		return fail(msg)
	}
	if editOnlyAllows(p.ToolName, p.ToolInput.FilePath) {
		return 0
	}
	if writeTools[p.ToolName] {
		return fail("tool " + p.ToolName + " is not allowed." + escalate)
	}
	if p.ToolName == "Bash" {
		var allow []string
		if v := os.Getenv("SELF_IDE_BASH_ALLOWLIST"); v != "" {
			if err := json.Unmarshal([]byte(v), &allow); err != nil {
				return fail("bad allowlist")
			}
		}
		cmd, _ := p.ToolInput.Command.(string)
		if r := Classify(cmd, allow); !r.Allow {
			// An allowlist entry could allow it: ask the user now and wait (the agent waits too).
			if m := allowMarkerRe.FindStringSubmatch(r.Reason); m != nil {
				switch askIDE(cmd, strings.TrimSpace(m[1]), r.Reason) {
				case "allow":
					return 0
				case "declined":
					return fail("the user declined this command. Do not retry it; continue without it or ask the user.")
				}
			}
			return fail(r.Reason)
		}
	}
	return 0
}

// escalate: what the agent should do after a block (not a workaround through another tool).
const escalate = " Do not work around it (no Bash heredocs, cp or other writes): if the task needs it, stop and tell the user which mode can do it."

var allowMarkerRe = regexp.MustCompile(`\[allowlist: ([^\]]+)\]`)

// askIDE asks the IDE (SELF_IDE_APPROVE socket) to approve a blocked command and waits for the
// user. "allow", "declined", or "" when the IDE cannot be asked (the call is blocked as before).
func askIDE(command, rule, reason string) string {
	sock := os.Getenv("SELF_IDE_APPROVE")
	if sock == "" {
		return ""
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return ""
	}
	defer conn.Close()
	req, _ := json.Marshal(map[string]string{"chatId": os.Getenv("SELF_IDE_CHAT"), "modeId": os.Getenv("SELF_IDE_MODE"),
		"modeLabel": os.Getenv("SELF_IDE_MODE_LABEL"), "tool": "Bash", "rule": rule, "command": command, "reason": reason})
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return ""
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return ""
	}
	var ans struct {
		Allow  bool   `json:"allow"`
		Choice string `json:"choice"`
	}
	if json.Unmarshal(line, &ans) != nil {
		return ""
	}
	if ans.Allow {
		return "allow"
	}
	if ans.Choice == "expired" {
		return ""
	}
	return "declined"
}

// editOnlyAllows: the one file the agent may edit in a read-only mode (the chat's plan file,
// SELF_IDE_EDIT_ONLY), with the Edit tool only.
func editOnlyAllows(tool, path string) bool {
	only := os.Getenv("SELF_IDE_EDIT_ONLY")
	return only != "" && tool == "Edit" && path != "" && filepath.Clean(path) == filepath.Clean(only)
}

// RunEditOnlyHook is the PreToolUse hook (`Self IDE --edit-only`) of read-only modes with a plan:
// file-writing tools are blocked except Edit of SELF_IDE_EDIT_ONLY.
func RunEditOnlyHook() int {
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprint(os.Stderr, "Read-only mode: failed to check the call")
		return 2
	}
	var p struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			FilePath string `json:"file_path"`
		} `json:"tool_input"`
	}
	_ = json.Unmarshal(in, &p)
	if !writeTools[p.ToolName] || editOnlyAllows(p.ToolName, p.ToolInput.FilePath) {
		return 0
	}
	fmt.Fprint(os.Stderr, "Read-only mode: only the plan file "+os.Getenv("SELF_IDE_EDIT_ONLY")+" may be edited.")
	return 2
}

// wrapped: the command carried by sh/bash/zsh -c, docker exec, docker compose exec, kubectl exec.
// raw: the same tokens with their quotes (to rebuild the inner command faithfully).
func wrapped(t, raw []string) (string, bool) {
	switch {
	case len(t) >= 2 && (t[0] == "sh" || t[0] == "bash" || t[0] == "zsh") && t[1] == "-c":
		if len(t) < 3 {
			return "", true
		}
		return t[2], true
	case len(t) >= 2 && t[0] == "docker" && t[1] == "exec":
		return afterContainer(t[2:], raw[2:]), true
	case len(t) >= 3 && t[0] == "docker" && t[1] == "compose" && t[2] == "exec":
		return afterContainer(t[3:], raw[3:]), true
	case len(t) >= 2 && t[0] == "kubectl" && t[1] == "exec":
		for i, x := range t {
			if x == "--" {
				return strings.Join(raw[i+1:], " "), true
			}
		}
		return "", true
	}
	return "", false
}

var dockerValueOpt = map[string]bool{"-e": true, "--env": true, "-u": true, "--user": true, "-w": true, "--workdir": true, "--env-file": true}

// afterContainer skips docker exec options and the container name; the rest is the command.
func afterContainer(args, raw []string) string {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if dockerValueOpt[args[i]] {
			i++
		}
		i++
	}
	if i >= len(args)-1 {
		return ""
	}
	return strings.Join(raw[i+1:], " ")
}

// RunModeGuardHook is the PreToolUse hook (`Self IDE --mode-guard`) used when a chat switched
// modes inside a warm session: the session keeps its tool schemas (so the prompt cache stays
// valid) and the current mode's limits (SELF_IDE_MODE_GUARD) are enforced here instead.
func RunModeGuardHook() int {
	var g struct {
		Label string   `json:"label"`
		Allow []string `json:"allow"`
		Deny  []string `json:"deny"`
	}
	if json.Unmarshal([]byte(os.Getenv("SELF_IDE_MODE_GUARD")), &g) != nil {
		return 0
	}
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return 0
	}
	var p struct {
		ToolName string `json:"tool_name"`
	}
	_ = json.Unmarshal(in, &p)
	if ModeGuardBlocks(p.ToolName, g.Allow, g.Deny) {
		// Outside the mode's limits: ask the user now and wait (the turn stays paused until they answer).
		switch askIDE(p.ToolName, p.ToolName, "The "+g.Label+" mode does not allow this tool") {
		case "allow":
			return 0
		case "declined":
			fmt.Fprintf(os.Stderr, "The user declined the %s tool. Do not retry it; continue without it or ask the user.", p.ToolName)
			return 2
		}
		fmt.Fprintf(os.Stderr, "The %s tool is not available in the current mode (%s). Do the task with the tools this mode allows, or say what is missing.", p.ToolName, g.Label)
		return 2
	}
	return 0
}

// ModeGuardBlocks: whether a tool call is outside the mode's limits (rule of harness_ade_core/prefix).
func ModeGuardBlocks(tool string, allow, deny []string) bool {
	if tool == "ToolSearch" {
		// Loads deferred tool schemas (the OpenCode tier tools); it reads nothing of the project.
		return false
	}
	return (&prefix.Guard{Allow: allow, Deny: deny}).Blocks(tool)
}
