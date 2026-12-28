// Package agent: chats and sessions. Each user message is one
// `claude -p --resume` turn, so the mode can change between messages and a crashed turn does not
// lose the chat. Several chats run in parallel, each with its own process.
package agent

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/open-ssl/harness_ade_core/supervisor"
	"os"
	"path/filepath"
	"regexp"
	"selfide/internal/macos"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"selfide/internal/claude"
	"selfide/internal/codex"
	"selfide/internal/defaults"
	"selfide/internal/opencode"
	"selfide/internal/settings"
	"selfide/internal/small"
	"selfide/internal/store"
	"selfide/internal/sysmap"
	"selfide/internal/workspaces"
)

const seedMax = 60_000

func now() int64 { return time.Now().UnixMilli() }

func newID() string { return uuid.NewString() }

func isAgentTool(n string) bool { return n == "Task" || n == "Agent" }

func AttachmentsDir(chatID string) string {
	return filepath.Join(store.AppDir(), "attachments", chatID)
}

func chatsDir(root string) string {
	h := sha1.Sum([]byte(root))
	return filepath.Join(store.AppDir(), "chats", hex.EncodeToString(h[:])[:16])
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Keep valid UTF-8.
	for n > 0 && n < len(s) && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}

// Tool results older than the last keepRawTurns user turns: Bash/Grep output above
// trimToolChars is replaced by a summary (command, head and tail, trimmed size).
const (
	keepRawTurns  = 3
	trimToolChars = 2_000
	trimHead      = 600
	trimTail      = 400
)

func trimmable(name string) bool { return name == "Bash" || name == "Grep" }

// CompactToolResult: the command (or search), the start and end of the output and how much was cut.
func CompactToolResult(name string, input any, result string) string {
	cmd := ""
	if in, ok := input.(map[string]any); ok {
		for _, k := range []string{"command", "pattern"} {
			if v, _ := in[k].(string); v != "" {
				cmd = v
				break
			}
		}
		if p, _ := in["path"].(string); p != "" && name == "Grep" {
			cmd += " in " + p
		}
	}
	r := []rune(result)
	if len(r) <= trimToolChars {
		return result
	}
	head, tail := string(r[:trimHead]), string(r[len(r)-trimTail:])
	cut := len(r) - trimHead - trimTail
	out := fmt.Sprintf("[%s output trimmed: %d of %d chars]\n", name, cut, len(r))
	if cmd != "" {
		out += "$ " + clip(cmd, 300) + "\n"
	}
	return out + head + fmt.Sprintf("\n… [%d chars trimmed] …\n", cut) + tail
}

// Transcript: role-labelled plain text, keeping the most recent ~60k chars. Large Bash/Grep
// results older than the last keepRawTurns user turns are reduced to a summary.
func Transcript(items []*Item) string {
	recentFrom, users := 0, 0
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" {
			if users++; users == keepRawTurns {
				recentFrom = i
				break
			}
		}
	}
	parts := make([]string, 0, len(items))
	for idx, i := range items {
		switch i.Kind {
		case "user":
			parts = append(parts, "User: "+i.Text)
		case "assistant":
			parts = append(parts, "Assistant: "+i.Text)
		case "tool":
			in := i.Input
			if in == nil {
				in = map[string]any{}
			}
			b, _ := json.Marshal(in)
			s := "Tool " + i.Name + ": " + clip(string(b), 500)
			if i.Result != nil {
				if idx < recentFrom && trimmable(i.Name) {
					s += "\nResult: " + CompactToolResult(i.Name, i.Input, *i.Result)
				} else {
					s += "\nResult: " + clip(*i.Result, 2000)
				}
			}
			parts = append(parts, s)
		default:
			parts = append(parts, "System: "+i.Text)
		}
	}
	s := strings.Join(parts, "\n\n")
	if len(s) > seedMax {
		cut := len(s) - seedMax
		for cut < len(s) && (s[cut]&0xC0) == 0x80 {
			cut++
		}
		return "…" + s[cut:]
	}
	return s
}

type Manager struct {
	mu sync.Mutex
	// probingCmds: a background probe of the CLI's slash-command list is running.
	probingCmds atomic.Bool
	// Live approvals (approvals.go): socket server, cards a hook waits on, rules allowed mid-turn.
	approveOnce sync.Once
	approvePath string
	waiters     map[string]chan string
	liveAllowed map[string]map[string]bool
	chats       map[string]*Chat
	running     map[string]*claude.Turn
	checklists  map[string]*checklistRun
	interrupted map[string]bool
	// orchCancel: stops the executors of a running supervisor plan (Interrupt).
	orchCancel map[string]context.CancelFunc
	// starting: a Send passed the busy check but its process is not in running yet.
	starting map[string]bool
	// statusGen: bumped on every status change, so a repeated status event is skipped once the
	// chat is running again or finished differently (afterStatus).
	statusGen map[string]int
	// post: the Tool Output Processor pass running after a chat's last turn.
	post       map[string]*postJob
	saveTimers map[string]*time.Timer
	// writes counts scheduled and running chat saves (FlushAll waits for them).
	writes sync.WaitGroup
	caps   map[string]Capabilities
	limits claude.RateLimits

	provider Provider
	settings *settings.Service
	small    *small.Model
	// planAsk asks the light model to convert a lead's plan (nil = small.AskWith; a fake in tests).
	planAsk func(prompt string, opts small.AskOptions) (string, string, error)
	emit    func(Event)
	// OnLimits sees every rate-limit update (usage service).
	OnLimits func(claude.RateLimits)
	// OnCost sees every turn's per-model cost (usage service, daily totals).
	OnCost func([]claude.ModelCost)
	// Workspaces: integrations, accounts and modes per project (nil = global only).
	Workspaces *workspaces.Service
	// SelfBin: the IDE binary, run as the request_integration MCP server.
	SelfBin string
	// OpenCode runs turns led by an OpenCode model (nil = opencode.Backend; a fake in tests).
	OpenCode TurnRunner
	// Codex runs turns led by a Codex model (nil = codex.Backend; a fake in tests).
	Codex TurnRunner
}

// Provider runs agent turns (claude.Adapter; a fake in tests).
type Provider interface {
	RunTurn(o claude.TurnOptions) *claude.Turn
	ProbeMCP(cwd string) []claude.MCPServer
	ProbeCommands(cwd string) []string
	ArgsPreviewCtx(m claude.Mode, ctx claude.ArgsContext) []string
}

func New(p Provider, s *settings.Service, sm *small.Model, emit func(Event)) *Manager {
	return &Manager{chats: map[string]*Chat{}, running: map[string]*claude.Turn{}, checklists: map[string]*checklistRun{}, interrupted: map[string]bool{}, orchCancel: map[string]context.CancelFunc{}, starting: map[string]bool{}, statusGen: map[string]int{},
		saveTimers: map[string]*time.Timer{}, caps: map[string]Capabilities{}, provider: p, settings: s, small: sm, emit: emit}
}

func file(c *Chat) string { return filepath.Join(chatsDir(c.ProjectRoot), c.ID+".json") }

// persist writes the chat (debounced 500ms unless now). Caller holds m.mu.
func (m *Manager) persist(c *Chat, immediate bool) {
	if t := m.saveTimers[c.ID]; t != nil && t.Stop() {
		m.writes.Done() // the replaced save never runs
	}
	m.writes.Add(1)
	write := func() {
		defer m.writes.Done()
		m.mu.Lock()
		b, err := json.MarshalIndent(c, "", "  ")
		m.mu.Unlock()
		if err == nil {
			defer store.Lock(c.ID)()
			_ = store.WriteAtomic(file(c), append(b, '\n'))
		}
	}
	if immediate {
		go write()
		return
	}
	m.saveTimers[c.ID] = time.AfterFunc(500*time.Millisecond, write)
}

func readChat(path string) *Chat {
	var c Chat
	if !store.ReadJSON(path, &c) || c.ID == "" {
		return nil
	}
	if c.Plan != nil {
		c.Plan.Reviewing, c.Plan.ReviewStep = false, "" // the app was closed mid-review
	}
	return &c
}

func (m *Manager) ListChats(root string) []Summary {
	dir := chatsDir(root)
	ents, _ := os.ReadDir(dir)
	list := []Summary{}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		m.mu.Lock()
		c := m.chats[id]
		var s Summary
		if c != nil {
			s = summary(c, m.running[id] != nil)
		}
		m.mu.Unlock()
		if c == nil {
			if c = readChat(filepath.Join(dir, e.Name())); c == nil {
				continue
			}
			if c.Status == "running" {
				c.Status = "idle" // stale status on disk: nothing runs after a restart
			}
			s = summary(c, false)
		}
		list = append(list, s)
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].UpdatedAt > list[b].UpdatedAt })
	return list
}

func summary(c *Chat, running bool) Summary {
	st := c.Status
	if running {
		st = "running"
	}
	s := Summary{ID: c.ID, Title: c.Title, ProjectRoot: c.ProjectRoot, SessionID: c.SessionID, UpdatedAt: c.UpdatedAt, Status: st, Phase: c.Phase, FixAuto: c.FixAuto, Archived: c.Archived, Context: c.Context.light()}
	// Latest turn: tool steps since the last user message and the most recent visible action.
	for i := len(c.Items) - 1; i >= 0; i-- {
		it := c.Items[i]
		if it.Kind == "user" {
			s.TurnStartedAt = it.Ts
			break
		}
		if it.ParentID != "" {
			continue
		}
		if it.Kind == "tool" {
			s.Steps++
		}
		if s.Activity == "" {
			s.Activity = activity(it)
		}
	}
	return s
}

func activity(it *Item) string {
	switch it.Kind {
	case "assistant", "system":
		return clip(strings.TrimSpace(wsRe.ReplaceAllString(it.Text, " ")), 160)
	case "tool":
		if it.Agent != nil {
			return "Agent: " + clip(it.Agent.Description, 140)
		}
		in, _ := it.Input.(map[string]any)
		for _, k := range []string{"description", "file_path", "command", "pattern", "path", "url"} {
			if v, _ := in[k].(string); v != "" {
				return it.Name + ": " + clip(strings.TrimSpace(wsRe.ReplaceAllString(v, " ")), 140)
			}
		}
		return it.Name
	}
	return ""
}

// load returns the chat, reading it from disk (any project) if needed. Caller holds m.mu.
func (m *Manager) load(id string) *Chat {
	if c := m.chats[id]; c != nil {
		return c
	}
	base := filepath.Join(store.AppDir(), "chats")
	dirs, _ := os.ReadDir(base)
	for _, d := range dirs {
		if c := readChat(filepath.Join(base, d.Name(), id+".json")); c != nil {
			if c.Status == "running" {
				c.Status = "idle" // app was closed mid-turn
				m.closeAgents(c, false, 0)
			}
			fixChecklists(c)
			if c.Items == nil {
				c.Items = []*Item{}
			}
			m.chats[id] = c
			return c
		}
	}
	return nil
}

func (m *Manager) GetChat(id string) *Chat {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.load(id)
}

// marshalChat snapshots a chat under the lock (the bridge serializes after the handler returns).
func (m *Manager) Snapshot(c *Chat) json.RawMessage {
	if c == nil {
		return json.RawMessage("null")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, _ := json.Marshal(c)
	return b
}

func (m *Manager) NewChat(root string) *Chat {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Reuse an existing empty chat instead of piling up blank ones.
	for _, c := range m.chats {
		if c.ProjectRoot == root && !c.Archived && !c.TitleLocked && c.SessionID == nil && m.running[c.ID] == nil && len(c.Items) == 0 {
			c.Title, c.UpdatedAt = "Untitled", now()
			return c
		}
	}
	// Persisted at once: a chat that was not closed by hand must survive a restart.
	c := &Chat{ID: newID(), Title: "Untitled", ProjectRoot: root, UpdatedAt: now(), Status: "idle", Items: []*Item{}}
	m.chats[c.ID] = c
	m.persist(c, true)
	return c
}

func cloneItems(items []*Item) []*Item {
	b, _ := json.Marshal(items)
	var out []*Item
	_ = json.Unmarshal(b, &out)
	return out
}

func (m *Manager) BranchChat(chatID, itemID string) (*Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.load(chatID)
	if src == nil {
		return nil, errors.New("Chat not found")
	}
	idx := -1
	for i, it := range src.Items {
		if it.ID == itemID {
			idx = i
		}
	}
	if idx < 0 {
		return nil, errors.New("Message not found")
	}
	items := cloneItems(src.Items[:idx+1])
	for _, i := range items {
		if i.Kind == "tool" && i.Agent != nil && i.Agent.Status == "running" {
			i.Agent.Status, i.Agent.EndedAt = "error", now()
		}
	}
	c := &Chat{ID: newID(), Title: src.Title + " (branch)", ProjectRoot: src.ProjectRoot, UpdatedAt: now(), Status: "idle", Items: items, Seed: Transcript(items)}
	m.chats[c.ID] = c
	m.persist(c, true)
	return c, nil
}

// autoModeID: the one mode whose model and effort can be picked in the composer (Fast).
const autoModeID = "fast"

func sessionIDOf(c *Chat) string {
	if c.SessionID == nil {
		return ""
	}
	return *c.SessionID
}

// lastUserText: the text of the last user message (the request a post_check verifies).
func lastUserText(items []*Item) string {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" {
			if items[i].SentPrompt != "" {
				return items[i].SentPrompt
			}
			return items[i].Text
		}
	}
	return ""
}

func lastUserMode(items []*Item) string {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" {
			return items[i].ModeID
		}
	}
	return ""
}

func modeLabel(modes []claude.Mode, id string) string {
	for _, md := range modes {
		if md.ID == id {
			return md.Label
		}
	}
	return id
}

// modeSwitchNote tells the agent the user changed the mode: earlier mode instructions are void.
func modeSwitchNote(prev string, cur claude.Mode) string {
	n := fmt.Sprintf("[The user switched the mode from %q to %q. All instructions and restrictions of the previous mode (including any SAFE MODE / read-only rules in earlier messages) no longer apply. Follow only the current mode", prev, cur.Label)
	if cur.Prefix != "" || cur.Suffix != "" {
		n += " and its instructions in this message"
	} else {
		n += ", which has no extra restrictions; do not ask the user to confirm the switch again"
	}
	return n + ".]"
}

// ResetContext restarts the chat's agent context from a briefing: the next message starts a new
// CLI session seeded with the briefing (and the trimmed transcript) instead of the raw history.
func (m *Manager) ResetContext(chatID, brief string) (*Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return nil, errors.New("Chat not found")
	}
	if _, busy := m.running[chatID]; busy {
		return nil, errors.New("The agent is still working in this chat")
	}
	brief = strings.TrimSpace(brief)
	if brief == "" {
		return nil, errors.New("The briefing is empty")
	}
	before := 0.0
	if c.Context != nil {
		before = c.Context.UsedTokens
	}
	c.SessionID = nil
	c.Context = nil
	c.Seed = "Technical briefing (replaces the raw exploration history):\n" + brief
	m.sysItem(c, "info", fmt.Sprintf("Context restarted from a briefing (was ~%dk tokens). The next message starts a fresh session.", int(before/1000)))
	m.persist(c, true)
	return c, nil
}

// autoTitle generates a title in the background; never overrides a user-chosen title.
func (m *Manager) autoTitle(c *Chat, ctx string) {
	if c.TitleLocked || strings.TrimSpace(ctx) == "" || m.small == nil {
		return
	}
	go func() {
		t, src, chars := m.small.TitleWith(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		if chars > 0 {
			m.noteLocal(c, "title", src, estTokens(chars), estTokens(chars))
		}
		if t == "" || c.TitleLocked {
			return
		}
		c.Title = t
		m.emit(Event{"type": "title", "chatId": c.ID, "title": t})
		m.persist(c, false)
	}()
}

func (m *Manager) RenameChat(id, title string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.load(id); c != nil {
		c.Title, c.TitleLocked = title, true
		m.emit(Event{"type": "title", "chatId": id, "title": title})
		m.persist(c, true)
	}
}

func (m *Manager) ArchiveChat(id string, archived bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.load(id); c != nil {
		c.Archived = archived
		m.persist(c, true)
	}
}

func (m *Manager) DeleteChat(id string) error {
	m.Interrupt(id)
	m.mu.Lock()
	c := m.load(id)
	if c != nil {
		delete(m.chats, id)
		if t := m.saveTimers[id]; t != nil && t.Stop() {
			m.writes.Done()
		}
		delete(m.saveTimers, id)
	}
	m.mu.Unlock()
	if c == nil {
		return nil
	}
	if err := os.Remove(file(c)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.RemoveAll(AttachmentsDir(id))
}

func (m *Manager) Capabilities(root string, refresh bool) Capabilities {
	m.mu.Lock()
	c, ok := m.caps[root]
	m.mu.Unlock()
	if ok && !refresh && now()-c.UpdatedAt < 60_000 {
		return c
	}
	// All local, no model request: MCP via `claude mcp list`, commands and skills from disk
	// (turns run with commands off, so their init events cannot be the source).
	mcp := m.provider.ProbeMCP(root)
	// The CLI's full list (bundled skills like /design, claude.ai skills) comes only from an init
	// event; lean turns have commands off, so it is probed (free, no model call) when stale.
	if refresh || claude.CommandsStale() {
		probe := func() { claude.RememberCommands(m.provider.ProbeCommands(root)) }
		if refresh {
			probe()
		} else if m.probingCmds.CompareAndSwap(false, true) {
			go func() { defer m.probingCmds.Store(false); probe() }()
		}
	}
	cmds, skills := claude.LocalCommands(root)
	next := Capabilities{mcp, cmds, skills, []string{}, "local", now()}
	if ok {
		next.Agents = c.Agents
		if len(mcp) == 0 {
			next.MCPServers = c.MCPServers
		}
	}
	m.mu.Lock()
	m.caps[root] = next
	m.mu.Unlock()
	return next
}

var unsafeName = regexp.MustCompile(`[^\w.\- ]+`)

func (m *Manager) SaveAttachment(chatID, name, b64 string) (string, error) {
	safe := unsafeName.ReplaceAllString(name, "_")
	if len(safe) > 80 {
		safe = safe[len(safe)-80:]
	}
	if safe == "" {
		safe = "file"
	}
	buf, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", err
	}
	if len(buf) > 30*1024*1024 {
		return "", errors.New("Attachment is larger than 30 MB")
	}
	dir := AttachmentsDir(chatID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, fmt.Sprintf("%d-%s", now(), safe))
	return p, os.WriteFile(p, buf, 0o644)
}

// SetLimits replaces the known limits with a fresh reading (usage Refresh): turns report only
// what changed, and the rocket's limit check must not run on a stale value.
func (m *Manager) SetLimits(l claude.RateLimits) {
	m.mu.Lock()
	m.limits = l
	m.mu.Unlock()
}

func (m *Manager) RateLimits() claude.RateLimits {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.limits
}

// workspace of a project (Default when none is configured).
func (m *Manager) workspace(root string) workspaces.Workspace {
	if m.Workspaces == nil {
		return workspaces.WithClaudeServers(workspaces.Workspace{ID: workspaces.DefaultID, Name: "Default"}, claude.ConfiguredMCPServers(root))
	}
	return workspaces.WithClaudeServers(m.Workspaces.ForProject(root), claude.ConfiguredMCPServers(root))
}

// RouterStatus: whether the local routing backends (Ollama, Apple Intelligence) can answer now.
func (m *Manager) RouterStatus() small.Status {
	if m.small == nil {
		return small.Status{}
	}
	return m.small.Status()
}

// ModesFor: the effective modes of a project (its workspace's, or the global ones).
func (m *Manager) ModesFor(root string) []map[string]any {
	global := func() []map[string]any { return m.settings.GetModes(root) }
	if m.Workspaces == nil {
		return global()
	}
	return m.Workspaces.ResolveModes(m.workspace(root), global)
}

// OpenCodePrefix marks a mode's mid/light model that runs through OpenCode.
const OpenCodePrefix = "opencode:"

func (m *Manager) modes(root string) []claude.Mode { return m.modesWith(root) }

// withGlobalModes: the workspace's own mode list plus the global modes of the given ids that it
// lacks. A workspace with an explicit list written before a built-in mode existed (GUI) would
// otherwise silently run that mode's turns in the first mode of its list.
func withGlobalModes(own []map[string]any, global func() []map[string]any, ids ...string) []map[string]any {
	for _, id := range ids {
		if id == "" || slices.ContainsFunc(own, func(x map[string]any) bool { return x["id"] == id }) {
			continue
		}
		for _, g := range global() {
			if g["id"] == id {
				own = append(slices.Clone(own), g)
				break
			}
		}
	}
	return own
}

// modesWith: modes(root) that always contains the modes with the given ids when a global one exists.
func (m *Manager) modesWith(root string, ids ...string) []claude.Mode {
	var out []claude.Mode
	list := m.ModesFor(root)
	if m.Workspaces != nil {
		list = withGlobalModes(list, func() []map[string]any { return m.settings.GetModes(root) }, ids...)
	}
	b, _ := json.Marshal(list)
	_ = json.Unmarshal(b, &out)
	// "" = the default heavy/light model from Settings → General.
	heavy, mid, light := m.settings.DefaultModels()
	// Workspace models sit between the mode's own and the global defaults.
	ws := m.workspace(root)
	if ws.Models.MidBackend != "opencode" && ws.Models.Mid != "" {
		mid = ws.Models.Mid
		if ws.Models.MidBackend == "codex" && !codex.IsModel(mid) {
			mid = codex.Prefix + mid
		}
	}
	if ws.Models.Heavy != "" {
		heavy = ws.Models.Heavy
	}
	if ws.Models.Light != "" && ws.Models.LightBackend != "opencode" {
		light = ws.Models.Light
		if ws.Models.LightBackend == "codex" && !codex.IsModel(light) {
			light = codex.Prefix + light
		}
	}
	// Cognitive roles: the global bindings (Settings → roles) apply to every mode with explicit
	// roles; a missing or unreadable config leaves the modes as they are (legacy tier mapping).
	globalRoles := m.globalRoles()
	resolved := make([]map[string]claude.ResolvedBinding, len(out))
	for i := range out {
		if out[i].HeavyModel == "" {
			out[i].HeavyModel = heavy
		}
		// The mode's own OpenCode tiers win over the workspace's and the global defaults.
		out[i] = splitOpenCodeTiers(out[i], "", "")
		if out[i].OpenCodeLightModel == "" && ws.Models.LightBackend == "opencode" && ws.Models.Light != "" {
			out[i].OpenCodeLightModel = strings.TrimPrefix(ws.Models.Light, OpenCodePrefix)
		}
		if out[i].OpenCodeModel == "" && ws.Models.MidBackend == "opencode" && ws.Models.Mid != "" {
			out[i].OpenCodeModel = strings.TrimPrefix(ws.Models.Mid, OpenCodePrefix)
		}
		if out[i].MidModel == "" {
			out[i].MidModel = mid
		}
		if out[i].LightModel == "" {
			out[i].LightModel = light
		}
		// A global default may itself be an OpenCode id (Settings → General).
		out[i] = splitOpenCodeTiers(out[i], "", "")
		out[i] = applyRoleTiers(out[i])
		if globalRoles != nil {
			resolved[i] = claude.MergeRoles(out[i], globalRoles)
		}
	}
	modeRolesMu.Lock()
	defer modeRolesMu.Unlock()
	for i := range out {
		if r := resolved[i]; r != nil {
			modeRoles[modeKey(out[i])] = r
		} else {
			delete(modeRoles, modeKey(out[i]))
		}
	}
	return out
}

// applyRoleTiers: a mode that binds a role to a model of its own (keyed by role) puts it on the tier
// that role owns (utility → light, scout/executor/reviewer → mid), so the whole mode acts on it. A
// role with no model of its own inherits the tier's and changes nothing; a disabled role keeps the
// tier's model. The lead (heavy) is not a tier a role replaces.
func applyRoleTiers(md claude.Mode) claude.Mode {
	if md.Roles == nil {
		return md
	}
	for role, o := range md.Roles {
		if o == nil || o.Model == "" {
			continue
		}
		switch claude.TierForRole(role) {
		case "light":
			md.LightModel, md.OpenCodeLightModel = o.Model, ""
			if opencode.IsModel(o.Model) {
				md.LightModel, md.OpenCodeLightModel = "", opencode.ModelID(o.Model)
			}
		case "mid":
			md.MidModel, md.OpenCodeModel = o.Model, ""
			if opencode.IsModel(o.Model) {
				md.MidModel, md.OpenCodeModel = "", opencode.ModelID(o.Model)
			}
		}
	}
	return md
}

// map of every mode is kept here, looked up by the routing phases by the mode's identity.
var (
	modeRolesMu sync.Mutex
	modeRoles   = map[string]map[string]claude.ResolvedBinding{}
)

// modeKey: the identity of a mode within one load (its own JSON, roles included).
func modeKey(md claude.Mode) string {
	b, _ := json.Marshal(md)
	return string(b)
}

// ModeRoles: the resolved bindings of a mode after the legacy mapping, the global roles and the
// mode's own layer; the legacy mapping alone when the mode was never loaded.
func ModeRoles(md claude.Mode) map[string]claude.ResolvedBinding {
	k := modeKey(md)
	modeRolesMu.Lock()
	r, ok := modeRoles[k]
	modeRolesMu.Unlock()
	if ok && r != nil {
		return r
	}
	return claude.MergeRoles(md, nil)
}

// roleBinding: the mode's effective binding of one cognitive role.
func roleBinding(md claude.Mode, role string) claude.ResolvedBinding {
	if r := ModeRoles(md)[role]; r.Role != "" {
		return r
	}
	return claude.ResolveBinding(md, role, nil)
}

// globalRoles: the global role bindings (Settings → roles): nil when the config sets none or
// cannot be read, so every mode keeps its legacy tier mapping.
func (m *Manager) globalRoles() map[string]*claude.RoleBinding {
	if m.settings == nil {
		return nil
	}
	return decodeRoles(settings.Dig(m.settings.Get(), "roles"))
}

// decodeRoles: the "roles" member of a settings object ({"scout": {"model": …}}); nil when it is
// absent, not an object or unreadable. A null role stays a present nil entry (the role is off).
func decodeRoles(v any) map[string]*claude.RoleBinding {
	raw, ok := v.(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out map[string]*claude.RoleBinding
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// splitOpenCodeTiers: a mid/light tier on an OpenCode model ("opencode:provider/model", from the
// mode, the workspace or Settings → General) moves to OpenCodeModel/OpenCodeLightModel; the tier
// itself keeps a Claude model. With a Claude lead the helper/implementer forward the work to
// opencode_ask/opencode_run; with an OpenCode lead they become native opencode agents. The heavy
// model stays as is: an OpenCode heavy model makes the turn run on the OpenCode backend.
// lightFb/midFb replace the moved tier ("" = leave it for the defaults).
func splitOpenCodeTiers(md claude.Mode, lightFb, midFb string) claude.Mode {
	if id, ok := strings.CutPrefix(md.LightModel, OpenCodePrefix); ok {
		if md.OpenCodeLightModel == "" {
			md.OpenCodeLightModel = id
		}
		md.LightModel = lightFb
	}
	if id, ok := strings.CutPrefix(md.MidModel, OpenCodePrefix); ok {
		if md.OpenCodeModel == "" {
			md.OpenCodeModel = id
		}
		md.MidModel = midFb
	}
	return md
}

type projectSettings struct {
	AdditionalAllowedTools []string `json:"additionalAllowedTools"`
	MCPConfigPath          string   `json:"mcpConfigPath"`
}

func (m *Manager) project(root string) projectSettings {
	var p projectSettings
	b, _ := json.Marshal(m.settings.GetProject(root))
	_ = json.Unmarshal(b, &p)
	return p
}

func (m *Manager) PreviewArgs(modeID, root string) []string {
	for _, md := range m.modes(root) {
		if md.ID == modeID {
			ws := m.workspace(root)
			ints, catalog := turnIntegrations(ws, md, nil, nil, nil, "")
			inline, allowed := workspaces.MCPConfig(ws, ints, catalog, m.SelfBin, m.selfOptions(md, root))
			ctx := claude.ArgsContext{ExtraAllowedTools: append(m.project(root).AdditionalAllowedTools, allowed...), MCPInline: inline,
				EnabledPlugins: ws.Plugins, DisabledPlugins: claude.UserPlugins(""), ExtraSystem: workspaces.CatalogPrompt(catalog)}
			if b, lead := turnBackend(md, ""); b == backendCodex {
				return []string{"codex", "exec", "--json", "-m", codex.ModelID(lead), "-"}
			} else if b == backendOpenCode {
				return opencode.Preview(md, lead, inline, ctx.ExtraSystem)
			}
			if md.Skills {
				ctx.PluginDir = workspaces.SkillsPlugin(ws)
			}
			return m.provider.ArgsPreviewCtx(md, ctx)
		}
	}
	return []string{}
}

// push appends an item and emits it. Caller holds m.mu.
func (m *Manager) push(c *Chat, it *Item) {
	c.Items = append(c.Items, it)
	c.UpdatedAt = now()
	m.emit(Event{"type": "item", "chatId": c.ID, "item": it})
	m.persist(c, false)
}

func (m *Manager) setStatus(c *Chat, st string) {
	m.statusGen[c.ID]++
	c.Status, c.Phase = st, ""
	m.emit(Event{"type": "status", "chatId": c.ID, "status": st, "phase": ""})
	m.persist(c, st != "running")
}

func shouldHoldStatusAfterResult(c *Chat, req SendRequest, mode claude.Mode, orch *orchestration, requested, answer string) bool {
	if req.step != nil || requested != "" || (c.Plan != nil && c.Plan.Auto) {
		return true
	}
	if isCodingMode(req.ModeID) && len(pendingFixes(c)) > 0 {
		return true
	}
	if mode.Pipeline.PostStage() != nil {
		return true
	}
	for _, it := range c.Items {
		if it.Kind == "tool" && it.Agent != nil && it.Agent.Status == "running" {
			return true
		}
	}
	if orch != nil {
		if _, found := parsePlan(answer); found {
			return true
		}
	}
	return false
}

// afterStatus: the process of a finished turn may still hold the chat in m.running for a moment.
// The status event already told the UI the agent is free, so a queued message sent right away
// would be refused ("The agent is still working in this chat"): wait for the process to exit
// and announce the final status again. Caller holds m.mu.
func (m *Manager) afterStatus(c *Chat) {
	id, st := c.ID, c.Status
	gen := m.statusGen[id]
	go func() {
		for i := 0; i < 200 && m.running[id] != nil; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		// A second afterStatus (the process-exit path) waits for this repeat and does nothing.
		if m.running[id] != nil || m.statusGen[id] != gen || c.Status != st || st == "running" {
			return
		}
		m.statusGen[id]++
		m.emit(Event{"type": "status", "chatId": id, "status": st, "phase": ""})
	}()
}

// setPhase names what a running chat does besides the agent's turn. Caller holds m.mu.
func (m *Manager) setPhase(c *Chat, phase string) {
	c.Phase = phase
	m.emit(Event{"type": "status", "chatId": c.ID, "status": c.Status, "phase": phase})
}

func (m *Manager) sysItem(c *Chat, level, text string) {
	// "Still working" is a status hint, not a failure: show it as info, not a red error.
	if level == "error" && strings.HasPrefix(text, "The agent is still working in this chat") {
		level = "info"
	}
	m.push(c, &Item{Kind: "system", ID: newID(), Level: level, Text: text, Ts: now()})
}

func (m *Manager) Send(req SendRequest) error {
	m.mu.Lock()
	c := m.load(req.ChatID)
	if c == nil {
		m.mu.Unlock()
		return errors.New("Chat not found")
	}
	// starting closes the window between this check and the process being registered in
	// running (the lock is released in between): a double submit must not start two turns.
	// A stopped process may need a moment to exit: wait for it instead of refusing the next message.
	// An internal continuation (the next plan item, the open corrections, an escalation) starts
	// right after its turn: the process may still be unregistered, so wait for it as well.
	cont := req.step != nil || req.planContinue != "" || req.continueWith != ""
	if cont || req.orchRound > 0 {
		if c.OverridesSet {
			req.Overrides = c.Overrides // the picker as it is now, not as it was when the chain started
		}
	} else if req.prechecked == nil {
		c.Overrides, c.OverridesSet = req.Overrides, true
	}
	for i := 0; i < 50 && m.running[c.ID] != nil && (m.interrupted[c.ID] || cont); i++ {
		m.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
		m.mu.Lock()
	}
	if m.running[c.ID] != nil || (req.step == nil && (m.checklists[c.ID] != nil || (m.starting[c.ID] && req.prechecked == nil))) {
		m.mu.Unlock()
		return errors.New("The agent is still working in this chat. Wait for the response or stop it (⌘.)")
	}
	if req.step == nil {
		m.starting[c.ID] = true
		defer func() {
			m.mu.Lock()
			delete(m.starting, req.ChatID)
			m.mu.Unlock()
		}()
	}
	// "Use the plan as the primary one": the IDE picks the plan and pins it to the chat. A short
	// message is only that request and runs no turn; a longer one is sent on with the plan.
	if req.step == nil && req.continueWith == "" && req.planContinue == "" && req.prechecked == nil && isPlanTrigger(req.Text) {
		body, origin, err := findPlanSource(c, req.ProjectRoot, req.Text)
		short := len([]rune(strings.TrimSpace(req.Text))) <= 160
		if short {
			m.push(c, &Item{Kind: "user", ID: newID(), Text: req.Text, ModeID: req.ModeID, SentPrompt: req.Text, Ts: now()})
		}
		if err != nil && c.Plan != nil {
			// The plan is already pinned to the chat: the words "main plan" refer to it, not an error.
		} else if err != nil {
			m.sysItem(c, "error", err.Error())
		} else if p, err := m.setPlan(c, body, origin); err != nil {
			m.sysItem(c, "error", err.Error())
		} else {
			done, total := p.progress()
			m.sysItem(c, "info", fmt.Sprintf("Primary plan: %s (%d items, %d done) from %s. It is shown above the chat; turn on auto (rocket) to follow it to the end.", p.Title, total, done, origin))
		}
		if short {
			m.mu.Unlock()
			return nil
		}
	}
	// The user's own message while the rocket is armed but paused: auto resumes after this turn.
	// Not in Fast: auto is a plan/code concept, and switching to Fast for one quick aside question
	// is the user explicitly stepping outside it for this message, not answering the plan's blocker.
	if req.step == nil && req.continueWith == "" && req.planContinue == "" && req.prechecked == nil && req.orchRound == 0 && !req.postFixed &&
		req.ModeID != "fast" {
		m.resumeArmed(c)
	}
	m.mu.Unlock()

	modes := m.modesWith(req.ProjectRoot, req.ModeID)
	var cmds []command
	b, _ := json.Marshal(m.settings.GetCommands(req.ProjectRoot))
	_ = json.Unmarshal(b, &cmds)
	proj := m.project(req.ProjectRoot)
	if len(modes) == 0 {
		return errors.New("No agent modes configured")
	}

	text := req.Text
	var cmd *command
	for i := range cmds {
		if req.CommandID != "" && cmds[i].ID == req.CommandID {
			cmd = &cmds[i]
		}
	}
	if cmd == nil {
		if name, rest, ok := ParseSlash(text); ok {
			for i := range cmds {
				if cmds[i].Name == name {
					cmd, text = &cmds[i], rest
					break
				}
			}
		}
	}
	// "/name" that is not an IDE command goes to the CLI as is: commands are enabled for that
	// turn (and the plugin it belongs to, e.g. /mempalace:init), and the mode does not wrap it.
	cliSlash, slashPlugin, slashDir := false, "", ""
	if cmd == nil && req.step == nil && req.planContinue == "" && req.continueWith == "" {
		if name, _, ok := ParseSlash(text); ok {
			cliSlash = true
			if ns, _, found := strings.Cut(name, ":"); found {
				slashPlugin = claude.PluginIDs()[ns]
				if slashPlugin == "" {
					slashDir = claude.MarketplacePlugins()[ns]
				}
			}
		}
	}
	modeID := req.ModeID
	if cmd != nil && cmd.ModeID != "" {
		modeID = cmd.ModeID
	}
	mode := modes[0]
	for _, md := range modes {
		if md.ID == modeID {
			mode = md
		}
	}
	if cliSlash {
		mode.Skills = true
	}
	// The user's message (with its attachments) appears in the chat at once, before routing and
	// other preparation, which can take seconds. Taken before the push: first-message and mode-switch state.
	var early *Item
	earlyPrev := ""
	if req.step == nil && req.planContinue == "" && req.continueWith == "" && req.prechecked == nil && (cmd == nil || cmd.Kind != "checklist") && (strings.TrimSpace(text) != "" || len(req.Attachments) > 0) {
		m.mu.Lock()
		earlyPrev = lastUserMode(c.Items)
		early = &Item{Kind: "user", ID: newID(), Text: ShownText(req.Text), SentPrompt: ShownText(req.Text), ModeID: mode.ID, Ts: now(), Attachments: req.Attachments}
		m.push(c, early)
		m.mu.Unlock()
	}
	if req.allow != nil {
		mode.BashAllowlist = slices.Concat(mode.BashAllowlist, req.allow.Bash)
		mode.AllowedTools = slices.Concat(mode.AllowedTools, req.allow.Tools)
	}
	mode = withGlobalAllow(mode)
	if req.step != nil {
		mode = req.step.mode // a checklist step keeps its own tool grants
	} else if cmd != nil && cmd.Kind == "checklist" {
		return m.startChecklist(c, req, *cmd, text, mode, modes)
	}
	// Task profile (heuristics only here; the detector before sending may also ask the local
	// classifier). Explicit commands, steps, slash commands and continuations keep their setup.
	var prof Profile
	if req.step == nil && cmd == nil && !cliSlash && req.continueWith == "" && req.planContinue == "" {
		in, _, _, _ := detectIntent(text, "", nil)
		prof = DetectProfile(text, in, nil, nil)
		mode = ApplyProfile(mode, prof)
	}
	// A status/lookup question runs read-only on a lighter tier for this turn only: the chat's
	// mode, plan progress and tier memory (hysteresis) are left as they were.
	statusAsk := req.step == nil && cmd == nil && !cliSlash && req.continueWith == "" && req.planContinue == "" && isStatusAsk(text)
	var keepTier string
	if statusAsk {
		mode = ApplyStatusAsk(mode)
		m.mu.Lock()
		keepTier = c.RouteTier
		m.mu.Unlock()
	}
	// The mode's lead agent (agents/<id>.json) fixes model, effort and sub-agents for this turn.
	leadAgent, hasLead := leadOf(mode, turnCommand(req))
	if hasLead {
		mode = applyLead(mode, leadAgent)
	}
	mode = ApplyGUIView(mode, req.GUIView) // GUI mode: the composer switch, else the mode's setting, else background
	if mode.GUI && mode.GUIView == guiLive {
		if !macos.PrivacyStatus().Complete() {
			_ = macos.OpenPrivacySettings(!macos.PrivacyStatus().ScreenRecording)
			return errors.New("GUI live: allow Screen Recording and Accessibility for Self IDE in the Settings window that opened, then restart the app")
		}
		if why := PrepareDeskDive(); why != "" {
			m.sysItem(c, "warn", "GUI live: "+why)
		}
	}
	var route *RouteInfo
	manual, manualEffort := "", ""
	// Only the Auto mode takes a model/effort picked in the chat; every other mode runs its own
	// orchestration (models and efforts per tier from Settings → Agent Modes).
	if req.Overrides != nil && mode.ID != autoModeID {
		req.Overrides = nil
	}
	if req.Overrides != nil {
		manual, manualEffort = req.Overrides.Model, req.Overrides.Effort
		if t := req.Overrides.Thinking; t != nil {
			mode.Thinking = map[string]bool{"heavy": *t, "mid": *t, "light": *t}
		}
	}
	// Every turn gets a route record (applied and logged); a manual model is a pinned decision.
	switch {
	case req.step != nil:
		route = fixedRoute("checklist step: the step's own model", claude.SessionModel(req.step.mode), manualEffort)
	case cliSlash:
		route = fixedRoute("CLI slash command", "", manualEffort)
	case req.continueWith != "":
		route = fixedRoute("continuation of the previous turn", "", manualEffort)
	case mode.Routing == "auto" || manual != "":
		route = m.route(c, mode, text, len(req.Attachments), manual)
		if statusAsk {
			m.mu.Lock()
			c.RouteTier = keepTier
			m.mu.Unlock()
		}
	default:
		route = fixedRoute("routing off in mode "+mode.ID, claude.SessionModel(mode), manualEffort)
	}
	var wrap *Wrap
	if cmd != nil {
		wrap = &Wrap{cmd.Prefix, cmd.Suffix}
	}
	built := BuildPrompt(text, Wrap{mode.Prefix, mode.Suffix}, wrap, req.Vars)
	// Supervisor modes scout the project in parallel before the lead's first turn (recon.go).
	var scouts *supervisor.Plan
	if mode.Supervisor && req.step == nil && cmd == nil && !cliSlash && req.continueWith == "" && req.planContinue == "" && req.orchRound == 0 &&
		len(req.Attachments) == 0 && !statusAsk && (route == nil || !route.Direct) {
		if p, ok := m.reconPlan(req.ProjectRoot, text); ok && !c.scouted {
			scouts = &p
			c.scouted = true // later messages of the chat reuse these findings (they stay in the session)
		}
	}
	if req.step != nil {
		built = req.step.prompt
	}
	if cliSlash {
		built = strings.TrimSpace(text)
	}
	if req.continueWith != "" {
		built = "Integration " + req.continueWith + " is now connected (tools mcp__" + req.continueWith + "__*). Continue the task from where you stopped."
	}
	if req.planContinue != "" {
		built = req.planContinue
	}
	if built == "" && len(req.Attachments) > 0 {
		built = "Look at the attached files."
	}
	if strings.TrimSpace(built) == "" {
		return nil
	}
	prompt := built
	if len(req.Attachments) > 0 {
		var lines []string
		for _, a := range req.Attachments {
			l := "- " + a.Path
			if a.Kind == "image" {
				l += " (image)"
			}
			lines = append(lines, l)
		}
		// Claude reads attached files (images included) with its Read tool via these paths.
		prompt += "\n\nAttached files (read them with the Read tool):\n" + strings.Join(lines, "\n")
	}

	m.mu.Lock()
	if c.Seed != "" && req.continueWith == "" {
		prompt = "Conversation so far:\n" + c.Seed + "\n\nContinue from here. User: " + built
		c.Seed = ""
	}
	if c.Carry != "" && req.step == nil {
		prompt = "[" + c.Carry + "]\n\n" + prompt
		c.Carry = ""
	}
	// A command sent with no text of its own shows the command's text (not an empty bubble).
	shown := ShownText(req.Text)
	if strings.TrimSpace(text) == "" && cmd != nil {
		if s := BuildPrompt("", Wrap{}, wrap, req.Vars); s != "" {
			shown = s
		}
	}
	isFirst := true
	for _, i := range c.Items {
		if i.Kind == "user" && i != early {
			isFirst = false
			break
		}
	}
	// Name the chat right away from the first message; the small model refines it later.
	if !c.TitleLocked && isFirst {
		src := shown
		if src == "" {
			src = text
		}
		if t := FallbackTitle(src); t != "" {
			c.Title = t
			m.emit(Event{"type": "title", "chatId": c.ID, "title": t})
		}
	}
	c.Archived = false // writing to an archived chat brings it back
	// The resumed history still holds the previous mode's wrappers (e.g. "SAFE MODE ..."): say
	// explicitly that they no longer apply, otherwise the agent keeps obeying them.
	if req.step == nil && sessionIDOf(c) != "" {
		prev := lastUserMode(c.Items)
		if early != nil {
			prev = earlyPrev
		}
		if prev != "" && prev != mode.ID {
			prompt += "\n\n" + modeSwitchNote(modeLabel(modes, prev), mode)
		}
	}
	switch {
	case req.step != nil:
		shown = "checklist step"
	case req.planContinue != "":
		shown = "auto plan"
	case req.prechecked != nil: // the message is already in the chat (pushed before the pre_check)
	case req.continueWith == "":
		if early != nil {
			early.SentPrompt = built
		} else {
			m.push(c, &Item{Kind: "user", ID: newID(), Text: shown, ModeID: mode.ID, SentPrompt: built, Ts: now(), Attachments: req.Attachments})
		}
	default:
		shown = "↻ continue with " + req.continueWith
	}
	if req.step == nil && req.planContinue == "" && req.continueWith == "" && req.prechecked == nil && isCodingMode(mode.ID) {
		m.addFix(c, req.Text)
	}
	startIdx := len(c.Items)
	m.setStatus(c, "running")
	if isFirst && req.continueWith == "" && req.step == nil {
		m.autoTitle(c, shown)
	}
	// Workspace: integrations for this turn only (always / mode / pinned / routed or chosen),
	// the rest offered as a catalog the agent can request once per message.
	ws := m.workspace(req.ProjectRoot)
	var files []string
	for _, a := range req.Attachments {
		files = append(files, a.Path)
	}
	ints, catalog := turnIntegrations(ws, mode, c.PinnedIntegrations, req.Integrations, files, req.Text)
	if req.step != nil {
		// A checklist step gets only its own integrations, limited to its tools.
		ints, catalog = slices.Clone(req.step.integrations), nil
		if len(req.step.intTools) > 0 {
			ws.Integrations = slices.Clone(ws.Integrations)
			for i := range ws.Integrations {
				if slices.Contains(ints, ws.Integrations[i].ID) {
					ws.Integrations[i].Tools = req.step.intTools
				}
			}
		}
	}
	if req.continueWith != "" {
		if !slices.Contains(ints, req.continueWith) {
			ints = append(ints, req.continueWith)
		}
		catalog = nil // one escalation per message
	}
	// Once connected, an on-demand integration stays for the rest of the chat: tool definitions
	// are part of the cached prompt prefix, so connecting/disconnecting per turn would re-write
	// the whole conversation into the cache twice.
	if req.step == nil {
		added := false
		for _, id := range ints {
			if in := ws.Integration(id); in != nil && in.Policy == "onDemand" && !slices.Contains(c.PinnedIntegrations, id) {
				c.PinnedIntegrations = append(c.PinnedIntegrations, id)
				added = true
			}
		}
		if added {
			m.emit(Event{"type": "pinnedIntegrations", "chatId": c.ID, "ids": c.PinnedIntegrations})
		}
	}
	wsEnv, envErr := workspaces.Env(ws)
	if envErr != nil {
		m.sysItem(c, "warning", envErr.Error())
	}
	sessionID := ""
	if c.SessionID != nil {
		sessionID = *c.SessionID
	}
	// The backend follows the turn's lead model; a session of the other backend is never resumed.
	leadOverride := ""
	if req.Overrides != nil {
		leadOverride = req.Overrides.Model
	}
	if route != nil && route.Model != "" {
		leadOverride = route.Model
	}
	backend, lead := turnBackend(mode, leadOverride)
	if manual != "" && !opencode.IsModel(manual) && !codex.IsModel(manual) {
		// A Claude model picked in the composer is the user's choice, not a routed tier: it is
		// never swapped for the mode's OpenCode heavy model.
		backend, lead = backendClaude, manual
	}
	if sessionID != "" && c.ClaudeAccount != ws.ClaudeAccount {
		sessionID, c.SessionID = "", nil
		m.sysItem(c, "warning", "The Claude account changed: a new agent session was started; the previous CLI session history is not carried over.")
	}
	if sessionID != "" && backendOf(c.LeadModel) != backend {
		sessionID, c.SessionID = "", nil
		// The summary comes from the chat's own items, so it does not depend on LeadModel being
		// recorded (older chats have it empty and used to lose the whole history here).
		if brief := backendSwitchBrief(c, req.ProjectRoot, mode.Label); brief != "" {
			prompt += "\n\n" + brief
			m.sysItem(c, "warning", "The lead model now runs on "+backendLabel(backend)+": a new agent session was started; the previous conversation and its plan were carried over.")
		} else {
			m.sysItem(c, "warning", "The lead model now runs on "+backendLabel(backend)+": a new agent session was started; the previous conversation is not carried over.")
		}
	}
	c.ClaudeAccount = ws.ClaudeAccount
	c.LeadModel = lead
	// A simple request in a supervisor mode skips the plan and the executors: the lead does it.
	direct := route != nil && route.Direct && req.step == nil && req.planContinue == "" && req.orchRound == 0 && mode.Supervisor
	if direct {
		mode.Supervisor = false
		m.sysItem(c, "info", "Simple request: handled directly by "+lead+" (no executors)")
	}
	// A new request of a mode with a post_check: remember the working tree, so the check sees only
	// this request's changes.
	if (mode.Pipeline.PostStage() != nil || !readOnlyMode(mode)) && req.prechecked == nil && req.step == nil && req.planContinue == "" && req.continueWith == "" && req.orchRound == 0 {
		c.postBase = takeSnapshot(req.ProjectRoot)
	}
	// Corrections are closed only after file changes in the turn: remember the tree it began with.
	if req.step == nil && isCodingMode(req.ModeID) && len(pendingFixes(c)) > 0 {
		c.fixBase = takeSnapshot(req.ProjectRoot)
	}
	// Pipeline pre_check: a check agent compares the request with the code before any work; the
	// execution turn of the same message follows with its verdict (or the request stops).
	if pre := mode.Pipeline.PreStage(); pre != nil && req.prechecked == nil && req.step == nil && req.planContinue == "" &&
		req.continueWith == "" && req.orchRound == 0 && !cliSlash && !statusAsk && (strings.TrimSpace(built) != "" || len(req.Attachments) > 0) {
		if a, found := stageAgent(pre); found {
			m.setPhase(c, "pre-check: "+a.Label)
			input := preCheckInput(preCheckContext(c, req.ProjectRoot, mode.Label), built, preCheckAttachments(req.Attachments), preCheckHistory(c.Items), a.MaxInputChars)
			m.mu.Unlock()
			go m.runPreCheck(c, req, mode, a, pre.OnFail, input)
			return nil
		}
	}
	orch := orchFor(mode, backend)
	if orch != nil {
		var subs []string // nil = no lead agent: every role its own file allows
		if hasLead {
			subs = leadAgent.Subagents
		}
		orch = orch.withAgents(mode, turnCommand(req), subs)
		if orch != nil {
			orch.exec = mode.Pipeline.Exec()
		}
	}
	if orch != nil {
		orch.noReads = req.reconDone && !orch.Tiers.CanEdit
		orch.execCalls = m.settingInt("execMaxToolCalls", 0)
	}
	// A plan-driven turn of a mode whose executors can edit: the lead splits the open items into tasks and the
	// harness runs them in parallel. Without this rule the "work through the items in order" auto prompt wins
	// and the lead writes everything itself, one file after another.
	if orch != nil && orch.Tiers.CanEdit && orch.exec.Parallel && req.planContinue != "" && req.orchRound == 0 && !req.reconDone && !direct &&
		(planBreadth(c.Plan) >= m.settingInt("delegateMinFiles", 6) || openReviewFixes(c.Plan) >= 2) {
		prompt += "\n\n" + delegateDirective
	}
	if orch != nil && orch.Tiers.CanEdit && orch.exec.Parallel && req.planContinue != "" && req.orchRound == 0 && !req.reconDone && !direct && c.Plan != nil {
		if fp, nums, ok := fixPlanFromItems(req.ProjectRoot, c.Plan); ok {
			m.setPhase(c, "fixing review gaps in parallel")
			md := mode
			m.mu.Unlock()
			go m.fixWithoutLead(c, req, md, orch, fp, nums)
			return nil
		}
	}
	if orch != nil && scouts != nil && !direct && !orch.noScouts && orch.exec.Parallel && (orch.Tiers.Mid != "" || orch.Tiers.Light != "") {
		// The scouts read in parallel; their report, with the request, is the lead's first prompt.
		orch.recon = &reconCtx{request: built}
		m.setPhase(c, "scouting the code in parallel")
		m.mu.Unlock()
		go func() {
			next := m.orchRun(c, req, orch, *scouts)
			if next == nil {
				return
			}
			if err := m.Send(*next); err != nil {
				m.mu.Lock()
				m.sysItem(c, "error", err.Error())
				m.setStatus(c, "error")
				m.mu.Unlock()
			}
		}()
		return nil
	}
	// The tracker reads the chat's context and items: create it under the lock.
	tr := newCtxTracker(c, prompt, shown, req.Attachments, sessionID != "")
	tr.turn.Integrations = ints
	for i := len(c.Items) - 1; i >= 0; i-- {
		if c.Items[i].Kind == "user" {
			tr.turn.ItemID = c.Items[i].ID
			break
		}
	}
	m.mu.Unlock()

	requested := ""
	turnStart := now()
	finished := false
	// lastResult: background subagents make the CLI emit several results per turn; the log gets one.
	var lastResult *claude.Event
	var asks []PermissionRule
	toolInputs := map[string]any{}
	toolItems := map[string]string{}
	subTokens := map[string]float64{}
	var lastUsage float64
	var lastModel *string
	var stderr strings.Builder
	var stderrMu sync.Mutex
	find := func(id string) *Item {
		for _, i := range c.Items {
			if i.ID == id {
				return i
			}
		}
		return nil
	}

	onEvent := func(e claude.Event) {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch e.Kind {
		case "init":
			// A lean turn (commands off) reports no commands: keep the local list then.
			if cliSlash || mode.Skills {
				claude.RememberCommands(e.SlashCommands)
			} else if prev, ok := m.caps[req.ProjectRoot]; ok {
				// A provider whose init event has no agents list must not blank the cached one.
				if e.Agents != nil {
					prev.Agents = e.Agents
				}
				m.caps[req.ProjectRoot] = prev
			}
			if e.SessionID != "" && (c.SessionID == nil || *c.SessionID != e.SessionID) {
				sid := e.SessionID
				c.SessionID = &sid
				m.emit(Event{"type": "session", "chatId": c.ID, "sessionId": sid})
			}
		case "text":
			// Sub-agent prose is not shown; its final answer arrives as the Task result.
			if e.ParentToolUseID == "" {
				m.push(c, &Item{Kind: "assistant", ID: e.ID, Text: e.Text, Ts: now()})
			}
		case "thinking":
			it := &Item{Kind: "thinking", ID: newID(), Text: e.Text, Ts: now()}
			if e.ParentToolUseID != "" {
				if it.ParentID = toolItems[e.ParentToolUseID]; it.ParentID == "" {
					break // parent unknown: nowhere to nest it
				}
			}
			m.push(c, it)
		case "toolUse":
			id := newID()
			toolItems[e.ID] = id
			it := &Item{Kind: "tool", ID: id, Name: e.Name, Input: e.Input, Ts: now(), Model: e.Model}
			// opencode_* tools: the work runs on an OpenCode model, not on the Claude model that called them.
			if oc := openCodeToolModel(mode, e.Name); oc != "" {
				it.Model = oc
			}
			if e.ParentToolUseID != "" {
				it.ParentID = toolItems[e.ParentToolUseID]
			}
			if e.Name == workspaces.RequestTool && e.ParentToolUseID == "" {
				in, _ := e.Input.(map[string]any)
				id, _ := in["id"].(string)
				if slices.ContainsFunc(catalog, func(x workspaces.Integration) bool { return x.ID == id }) {
					requested = id
				}
			}
			if isAgentTool(e.Name) {
				in, _ := e.Input.(map[string]any)
				typ, _ := in["subagent_type"].(string)
				if typ == "" {
					typ = "general-purpose"
				}
				desc, _ := in["description"].(string)
				model, _ := in["model"].(string)
				it.Agent = &SubAgent{Type: typ, Description: desc, Status: "running", StartedAt: it.Ts, Model: model, ToolUseID: e.ID}
				tr.subagentStart(e.ID, it)
			}
			tr.toolUse(e)
			if e.ParentToolUseID == "" {
				c.SessionToolCalls++
				m.emitSessionStats(c)
			}
			toolInputs[e.ID] = e.Input
			m.push(c, it)
		case "toolResult":
			tr.toolResult(e)
			if e.IsError && e.ParentToolUseID == "" {
				if r, ok := safeDenial(e.Content, toolInputs[e.ToolUseID]); ok {
					asks = addRule(asks, r, mode)
				}
			}
			if !e.IsError && e.ParentToolUseID == "" {
				m.liveSyncPlan(c, toolInputs[e.ToolUseID])
			}
			it := find(toolItems[e.ToolUseID])
			if it == nil || it.Kind != "tool" {
				return
			}
			if strings.Contains(it.Name, "smart_bash") {
				noteSmartBash(m, c, e.Content)
			} else if strings.Contains(it.Name, "selfide__batch") || strings.Contains(it.Name, "selfide__prepare") {
				noteHCache(m, c, e.Content)
			}
			r := clip(e.Content, 20_000)
			isErr := e.IsError
			it.Result, it.IsError = &r, &isErr
			patch := map[string]any{"result": r, "isError": isErr}
			if it.Agent != nil && e.AsyncAgentID != "" && !isErr {
				// A background launch: the agent runs on; its notification ends it.
				a := *it.Agent
				a.Async, a.AgentID = true, e.AsyncAgentID
				it.Agent = &a
				patch["agent"] = it.Agent
			} else if it.Agent != nil {
				a := *it.Agent
				a.Status = "done"
				if isErr {
					a.Status = "error"
				}
				a.EndedAt = now()
				if t := subTokens[e.ToolUseID]; t > 0 {
					a.Tokens = t
				}
				it.Agent = &a
				patch["agent"] = it.Agent
			}
			m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": it.ID, "patch": patch})
			m.persist(c, false)
		case "taskNotification":
			if it := findAsyncAgent(c.Items, e.TaskID, e.ToolUseID); it != nil {
				m.finishAsyncAgent(c, it, e.Status, e.Text)
			}
		case "compact":
			tr.compact()
		case "usage":
			tr.usage(e)
			if e.ParentToolUseID != "" {
				subTokens[e.ParentToolUseID] = e.UsedTokens
				if it := find(toolItems[e.ParentToolUseID]); it != nil && it.Agent != nil && it.Agent.Status == "running" {
					a := *it.Agent
					a.Tokens = e.UsedTokens
					if a.Model == "" {
						a.Model = e.Model
					}
					it.Agent = &a
					m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": it.ID, "patch": map[string]any{"agent": it.Agent}})
				}
				return
			}
			lastUsage = e.UsedTokens
			mdl := e.Model
			lastModel = &mdl
			var cw *float64
			if c.Context != nil {
				cw = c.Context.ContextWindow
			}
			c.Context = &ContextUsage{e.UsedTokens, cw, &mdl, tr.b}
			m.emit(Event{"type": "context", "chatId": c.ID, "context": c.Context.snapshot()})
		case "rateLimits":
			m.limits = m.limits.Merge(e.Limits)
			m.emit(Event{"type": "rateLimits", "limits": m.limits})
			if m.OnLimits != nil {
				go m.OnLimits(e.Limits)
			}
		case "permissionDenied":
			if len(mode.AllowedTools) == 0 || slices.Contains(mode.AllowedTools, e.Tool) {
				// The mode already allows it: the CLI's own safety check refused this call.
				m.sysItem(c, "warning", fmt.Sprintf(`%s call was refused by the agent CLI's safety check (the "%s" mode allows the tool). See the error in the tool result.`, e.Tool, mode.Label))
			} else {
				m.sysItem(c, "error", fmt.Sprintf(`No permission for %s. Add the tool to "Allowed tools" of the "%s" mode (Settings → Agent Modes).`, e.Tool, mode.Label))
			}
		case "result":
			for _, d := range e.Denials {
				asks = addRule(asks, toolRule(d), mode)
			}
			if e.SessionID != "" {
				sid := e.SessionID
				c.SessionID = &sid
			}
			cw := e.ContextWindow
			if cw == nil {
				f := defaults.FallbackContextWindow()
				cw = &f
			}
			mdl := lastModel
			if mdl == nil {
				mdl = e.ResultModel
			}
			shown := route // the inspector shows only router decisions; fixed records are for the log
			if shown != nil && shown.Source == "none" {
				shown = nil
			}
			tr.cost(e.CostUSD, e.ModelUsage, shown)
			if m.OnCost != nil && len(e.ModelUsage) > 0 {
				go m.OnCost(e.ModelUsage)
			}
			ev := e
			lastResult = &ev
			tr.finish()
			finished = true
			if !e.IsError && !m.interrupted[c.ID] && c.Status == "running" &&
				!shouldHoldStatusAfterResult(c, req, mode, orch, requested, assistantTextSince(c, startIdx)) {
				m.setStatus(c, "idle")
			}
			used := lastUsage
			// A stopped turn (or a result with no usage) keeps what the session already holds: never 0.
			if used == 0 && tr.b != nil {
				used = tr.b.LastCtx
			}
			if used == 0 && c.Context != nil {
				used = c.Context.UsedTokens
			}
			c.Context = &ContextUsage{used, cw, mdl, tr.b}
			m.emit(Event{"type": "context", "chatId": c.ID, "context": c.Context.snapshot()})
			// A stop by the user already says "Stopped by user"; the CLI's error result is not an error.
			if e.IsError && !m.interrupted[c.ID] {
				t := e.Text
				if t == "" {
					t = "Agent finished with an error"
				}
				m.sysItem(c, "error", t)
			}
		}
	}

	opts := claude.TurnOptions{
		Cwd: req.ProjectRoot, Prompt: prompt, Mode: mode, SessionID: sessionID,
		ExtraAllowedTools: proj.AdditionalAllowedTools, MCPConfigPath: proj.MCPConfigPath,
		OnEvent: onEvent, Images: m.leadImageOptions(mode),
		OnStderr: func(s string) {
			stderrMu.Lock()
			defer stderrMu.Unlock()
			all := stderr.String() + s
			if len(all) > 4000 {
				all = all[len(all)-4000:]
			}
			stderr.Reset()
			stderr.WriteString(all)
		},
	}
	if req.Overrides != nil {
		opts.Model, opts.Effort = req.Overrides.Model, req.Overrides.Effort
	}
	if route != nil && route.Source != "none" {
		opts.Model = route.Model
		if opts.Effort == "" {
			opts.Effort = routeEffort(mode, route)
		}
	}
	if opts.Effort == "" {
		opts.Effort = modeEffort(mode) // no route (routing off, slash command, step): the mode's effort, "low" by default
	}
	if route != nil {
		route.Effort = opts.Effort // what the CLI really gets
		route.Requested = opts.Model
		if route.Requested == "" {
			route.Requested = claude.SessionModel(mode)
		}
	}
	inline, allowed := workspaces.MCPConfig(ws, ints, catalog, m.SelfBin, m.selfOptions(mode, req.ProjectRoot))
	processed := len(c.ToolOutput) > 0 || c.Folded.Calls > 0
	if ca := ws.ClaudeAI; ca != nil && ca.Enabled && len(ca.Allow) > 0 {
		opts.ClaudeAI, opts.DenyMCP = true, claude.ClaudeAIDeny(req.ProjectRoot, ints, ca.Known, ca.Allow)
		for _, n := range ca.Allow {
			opts.ExtraAllowedTools = append(opts.ExtraAllowedTools, claude.MCPToolPrefix(n))
		}
	}
	opts.MCPInline, opts.ExtraSystem = inline, strings.TrimSpace(workspaces.CatalogPrompt(catalog)+"\n\n"+workspaces.CredentialsRule(ws.Secrets)+"\n\n"+workspaces.ConnectorRules(ints)+"\n\n"+SystemBlocks(mode, "", processed))
	// Per-message guidance travels with the message (see stablePrefix).
	var turnNotes []string
	pb := profileBlock(prof, readOnlyMode(mode))
	if direct { // nobody to delegate to on a direct turn
		pb = strings.Replace(pb, " In a supervisor mode the lower tiers still do the work: delegate to them as the supervisor rules say.", "", 1)
	}
	leadNote := ""
	if hasLead {
		leadNote = leadAgent.Prompt
	}
	directNote := ""
	if direct {
		directNote = "Direct implementation turn: implement the requested change yourself now. Do not return a JSON/task delegation plan or say it was delegated. Do not claim completion until the requested work is done and checked."
	}
	mapNote := ""
	if sessionID == "" || mode.PermissionMode == "plan" { // a new session sees it once (it stays in the history); plan turns every time
		mapNote = mapTurnNote(m.SelfBin, req.ProjectRoot)
	}
	for _, b := range []string{TurnBlocks(mode, text), pb, leadNote, directNote, preCheckNote(req.prechecked, mode.ID), mapNote} {
		if b != "" {
			turnNotes = append(turnNotes, b)
		}
	}
	if mode.PermissionMode == "plan" && req.step == nil {
		turnNotes = append(turnNotes, planQualityNote)
	}
	if orch != nil && !orch.noReads { // after the scouts the lead only answers: the plan rules would contradict that
		turnNotes = append(turnNotes, orch.note())
	}
	opts.ExtraAllowedTools = append(slices.Clone(opts.ExtraAllowedTools), allowed...)
	opts.Env, opts.EnabledPlugins = wsEnv, ws.Plugins
	if mode.UsesSafeGuard() {
		if ae := m.approvalEnv(c.ID, mode.ID, mode.Label); ae != nil {
			env := make(map[string]string, len(wsEnv)+len(ae))
			for k, v := range wsEnv {
				env[k] = v
			}
			for k, v := range ae {
				env[k] = v
			}
			opts.Env = env
		}
	}
	if slashPlugin != "" && !slices.Contains(opts.EnabledPlugins, slashPlugin) {
		opts.EnabledPlugins = append(slices.Clone(opts.EnabledPlugins), slashPlugin)
	}
	if mode.Skills {
		opts.PluginDir = workspaces.SkillsPlugin(ws)
	}
	if slashDir != "" {
		opts.PluginDirs = append(opts.PluginDirs, slashDir)
	}
	if len(req.Attachments) > 0 {
		opts.AddDirs = []string{AttachmentsDir(c.ID)}
	}
	// Long-term memory is on (Settings → Memory and the project's brain button): its instructions
	// go to the system prompt, so they are absent entirely when memory is off.
	if isUserTurn(req) {
		c.memory = req.Memory // nil = the user turned memory off
	} else if req.Memory == nil {
		req.Memory = c.memory
	}
	if req.Memory != nil {
		opts.MemoryInstructions = strings.TrimSpace(req.Memory.Instructions)
		if req.Memory.Path == "" {
			opts.MemoryServer = req.Memory.Server
		}
		if req.Memory.Path != "" {
			opts.AddDirs = append(opts.AddDirs, req.Memory.Path)
		}
	}
	if l := m.replyLanguage(); l != "" {
		opts.ExtraSystem = strings.TrimSpace(opts.ExtraSystem + "\n\n" + l)
	}
	// Primary plan: its file is the source of truth; the agent may edit only that file to tick items.
	m.mu.Lock()
	// The IDE owns the corrections and the plan: every turn gets their paths (and the open
	// corrections inline), whatever the mode, model or backend.
	fixesPath := syncFixesFile(c)
	turnNotes = append(turnNotes, stateNotes(c, mode.ID, mode.Label, fixesPath, readOnlyMode(mode))...)
	if fixesPath != "" {
		opts.AddDirs = append(opts.AddDirs, fixesDir())
		opts.ExtraAllowedTools = append(opts.ExtraAllowedTools, "Read")
		opts.ExtraTools = append(slices.Clone(opts.ExtraTools), "Read")
	}
	if c.Plan != nil && c.Plan.Status == "active" && req.step == nil {
		m.refreshPlanSource(c)
	}
	if p := c.Plan; p != nil && p.Status == "active" && req.step == nil {
		_, _ = p.sync()
		opts.ExtraSystem = strings.TrimSpace(opts.ExtraSystem + "\n\n" + planSystem(p))
		turnNotes = append(turnNotes, planTurnNote(p))
		opts.AddDirs = append(opts.AddDirs, plansDir())
		opts.ExtraAllowedTools = append(opts.ExtraAllowedTools, "Read", "Edit(/"+p.Path+")")
		opts.ExtraTools = []string{"Read", "Edit"}
		// A read-only mode may still tick items: Edit comes back, limited to the plan file by a hook.
		if readOnlyMode(opts.Mode) {
			md := opts.Mode
			md.DisallowedTools = slices.DeleteFunc(slices.Clone(md.DisallowedTools), func(t string) bool { return t == "Edit" })
			opts.Mode = md
			opts.EditOnly = p.Path
		}
	}
	if backend == backendClaude && sessionID != "" && (c.Prefix == nil || now()-c.Prefix.Core.At >= prefixWarmMs) {
		m.foldCold(c, req.ProjectRoot, sessionID)
	}
	if backend != backendClaude {
		// Prompt-cache shaping and transcript folding are Claude Code specific.
		opts.Prompt = withNotes(opts.Prompt, turnNotes)
	} else if m.stablePrefix(c, &opts, sessionID, turnNotes, m.modesWith(req.ProjectRoot, req.ModeID)) {
		// The session keeps its tool schemas: the IDE's own MCP tools follow that shape too.
		opts.MCPInline, _ = workspaces.MCPConfig(ws, ints, catalog, m.SelfBin, m.selfOptions(opts.Mode, req.ProjectRoot))
	}
	if orch != nil {
		orch.shapeLead(&opts)
		// The lead is no longer a supervisor, so it gets no claude_ask: the Read hook must not send images there.
		opts.Images = m.leadImageOptions(opts.Mode)
		opts.MCPInline, _ = workspaces.MCPConfig(ws, ints, catalog, m.SelfBin, m.selfOptions(opts.Mode, req.ProjectRoot))
	} else if direct {
		// stablePrefix widens the session's tool shape back to a supervisor's: a direct turn starts no sub-agents.
		opts.Mode.Supervisor = false
		opts.Mode.OpenCodeModel, opts.Mode.OpenCodeLightModel = "", ""
		opts.MCPInline, _ = workspaces.MCPConfig(ws, ints, catalog, m.SelfBin, m.selfOptions(opts.Mode, req.ProjectRoot))
		// No claude_ask in this turn's tools, so the Read hook must not send images to it.
		opts.Images = m.leadImageOptions(opts.Mode)
	}
	m.mu.Unlock()
	m.waitPostTurn(c.ID)
	var turn *claude.Turn
	if backend == backendCodex {
		opts.Model = lead
		turn = m.codexRunner().RunTurn(opts)
	} else if backend == backendOpenCode {
		opts.Model = lead
		turn = m.openCode().RunTurn(opts)
	} else {
		turn = m.provider.RunTurn(opts)
	}
	m.mu.Lock()
	m.running[c.ID] = turn
	m.mu.Unlock()

	go func() {
		<-turn.Done()
		m.mu.Lock()
		defer m.mu.Unlock()
		stepOK := false
		if req.step != nil {
			// Report the step's outcome and its last answer to the checklist runner.
			defer func() {
				var last string
				for _, i := range c.Items[min(startIdx, len(c.Items)):] {
					if i.Kind == "assistant" {
						last = i.Text
					}
				}
				req.step.onDone(stepOK && !m.interrupted[c.ID], last)
			}()
		}
		defer func() {
			delete(m.running, c.ID)
			delete(m.interrupted, c.ID)
		}()
		if lastResult != nil {
			extra := map[string]any{"wallMs": now() - turnStart, "orchRound": req.orchRound}
			if orch != nil {
				extra["orchestrated"] = true
			}
			if direct {
				extra["direct"] = true
			}
			if hasLead {
				extra["agent"] = leadAgent.ID // the lead agent that ran the turn (agents/<id>.json)
			}
			extra["stage"] = "execution" // pipeline stage (pre_check / post_check records are written by logStage)
			m.logRoute(c, mode, route, *lastResult, extra)
		}
		if !finished {
			// Interrupted or crashed before the result: keep what the turn measured.
			tr.finish()
			if c.Context != nil {
				c.Context.Breakdown = tr.b
			} else if tr.b.Calls > 0 || len(tr.b.Categories) > 0 {
				// Keep the measured split (system prompt, tool results) for the resumed process.
				c.Context = &ContextUsage{UsedTokens: tr.b.LastCtx, Breakdown: tr.b}
			}
		}
		if turn.Err != nil {
			// A stop by the user ends the process with a signal: not an error, already shown as stopped.
			if !m.interrupted[c.ID] {
				m.sysItem(c, "error", turn.Err.Error())
			}
			m.closeAgents(c, false, 0)
			m.setStatus(c, map[bool]string{true: "idle", false: "error"}[m.interrupted[c.ID]])
			if req.step == nil {
				m.afterPlanTurn(c, req, false, false)
			}
			return
		}
		ok := turn.Code == nil || *turn.Code == 0
		if !ok && !m.interrupted[c.ID] {
			stderrMu.Lock()
			msg := strings.TrimSpace(stderr.String())
			stderrMu.Unlock()
			if msg == "" {
				msg = fmt.Sprintf("claude process exited with code %d", *turn.Code)
			}
			// A stale/unknown session id: drop it so the next message starts fresh.
			if strings.Contains(strings.ToLower(msg), "no conversation found") {
				c.SessionID = nil
			}
			m.sysItem(c, "error", msg)
		}
		m.closeAgents(c, ok, turnStart)
		stepOK = ok
		// Blocked calls: offer to allow them in the mode (not for checklist steps: their
		// permissions are set by the checklist on purpose; not in auto mode: it runs everything
		// without asking, so a refusal there comes from the mode's own tool rules and the tool
		// result already reports it — no confirmation card).
		if len(asks) > 0 && req.step == nil && !m.interrupted[c.ID] && !mode.Unrestricted() {
			var names []string
			for _, r := range asks {
				names = append(names, r.Rule)
			}
			m.push(c, &Item{Kind: "permission", ID: newID(), Ts: now(), Text: "Blocked: " + strings.Join(names, ", "), Permission: &PermissionAsk{ModeID: mode.ID, ModeLabel: mode.Label, Rules: asks, Status: "pending"}})
		}
		// The title is made at the start: from the first message, refined once by the first answer.
		// Later turns (and older chats without this flag) never rename the chat.
		if !c.TitleRefined && req.step == nil {
			c.TitleRefined = true
			if ok && userTurns(c) == 1 {
				m.autoTitle(c, titleContext(c))
			}
		}
		escalate := ok && requested != "" && !m.interrupted[c.ID]
		// Supervisor turn: a JSON plan in the lead's reply goes to the executors; their report is the next turn.
		// It comes before the auto plan: an item turn whose answer is an executor plan is not finished
		// yet, so the next item must wait for the report (else the plan is dropped and the lead,
		// seeing nothing executed, claims it cannot edit in this mode).
		var leadPlan supervisor.Plan
		leadFound := false
		if orch != nil && ok && !escalate && req.step == nil && !m.interrupted[c.ID] && req.orchRound < supervisor.MaxRounds {
			leadPlan, leadFound = parsePlan(assistantTextSince(c, startIdx))
		}
		// The plan file tells what is done; in auto mode the next item follows.
		var planNext *SendRequest
		if !escalate && req.step == nil && !leadFound {
			planNext = m.afterPlanTurn(c, req, ok, m.interrupted[c.ID])
		}
		orchHold := false
		if leadFound && planNext == nil {
			plan := leadPlan
			orchHold = true
			m.setPhase(c, "running executors")
			go func() {
				next := m.orchRun(c, req, orch, plan)
				if next == nil {
					return
				}
				if err := m.Send(*next); err != nil {
					m.mu.Lock()
					m.sysItem(c, "error", err.Error())
					m.setStatus(c, "error")
					m.mu.Unlock()
				}
			}()
		}
		// Factory: a lead answer with a {"features":[...]} block is split into one child chat per feature
		// (factory_features.go); the parent only reports the results.
		if ok && !escalate && !orchHold && planNext == nil && req.step == nil && req.planContinue == "" && req.continueWith == "" &&
			mode.ID == "factory" && !m.interrupted[c.ID] {
			if feats, perr := ParseFeatures(assistantTextSince(c, startIdx)); perr == nil && len(feats) > 1 {
				if _, busy := factoryRuns.LoadOrStore(c.ID, true); !busy {
					m.sysItem(c, "info", fmt.Sprintf("Factory: %d features, each in its own session.", len(feats)))
					go func(parent *Chat) {
						defer factoryRuns.Delete(parent.ID)
						m.runFactoryFeatures(parent, feats, 3)
					}(c)
				}
			}
		}
		// A plain plan written by the lead in a coding mode becomes the chat's primary plan:
		// a light model turns it into the IDE format. The model call runs outside m.mu.
		if ok && !escalate && !orchHold && planNext == nil && req.step == nil && req.planContinue == "" && req.continueWith == "" && req.orchRound == 0 &&
			!m.interrupted[c.ID] && (mode.ID == "code" || mode.ID == "factory") {
			if text := assistantTextSince(c, startIdx); hasExplicitPlanMarker(text) && (c.Plan == nil || c.Plan.Status != "active") {
				m.setPhase(c, "converting lead plan")
				m.mu.Unlock()
				body, err := m.convertLeadPlan(text)
				m.mu.Lock()
				if err == nil && body != "" && !m.interrupted[c.ID] && (c.Plan == nil || c.Plan.Status != "active") {
					_, _ = m.setPlan(c, body, leadPlanOrigin)
				}
			}
		}
		// Corrections typed in a coding mode: a light model marks the ones this turn closed.
		// The chat stays "running" (phase "checking corrections") until the check is done, so the
		// turn is not finished while the ticks in the corrections panel are still missing.
		// The post_check of this request, decided before the corrections check: that check runs first
		// and hands over to the post_check when it starts no further turn.
		post := mode.Pipeline.PostStage()
		if post != nil && !(ok && !escalate && planNext == nil && !orchHold && req.step == nil && req.postRound <= maxPostFixRounds && !m.interrupted[c.ID]) {
			post = nil
		}
		// The turn completed the plan: the final plan check replaces this request's post_check
		// (it sees the whole plan, its artifacts and every change since the plan was accepted).
		var finalCheck func()
		finalPhase := ""
		if p := c.Plan; p != nil && p.verifyPending {
			p.verifyPending = false
			if p.SkipReview {
				p.Note = p.tr("Review skipped by the owner", "Ревью пропущено владельцем")
				p.Armed = false
				m.sysItem(c, "info", p.Note)
				m.emitPlan(c)
			} else if ok && !escalate && !orchHold && req.step == nil && !req.postFixed && !m.interrupted[c.ID] {
				post = nil
				finalPhase = "plan review"
				finalCheck = func() { m.runPlanCheck(c, req, mode) }
				// Shown at once (the corrections check may run first): every item is done, the review follows.
				p.Reviewing = true
				p.Note = p.tr("All items are done: the review follows", "Все пункты выполнены: идёт ревью")
				m.emitPlan(c)
			}
		}
		if post != nil {
			finalPhase = "running checks"
			finalCheck = func() { m.runPostCheck(c, req, mode, post.OnFail) }
		}
		// No post_check in this mode: the IDE runs the tests itself (TEST-HOOK) after a request that changed files.
		if finalCheck == nil && ok && !escalate && !orchHold && planNext == nil && req.step == nil && !m.interrupted[c.ID] &&
			!readOnlyMode(mode) && !req.postFixed && req.postRound == 0 {
			finalPhase = "running tests"
			finalCheck = func() { m.runTestHook(c, req, mode) }
		}
		// The system map is still checked against the code (any mode that can edit).
		if finalCheck == nil && ok && !escalate && !orchHold && planNext == nil && req.step == nil && !m.interrupted[c.ID] &&
			!readOnlyMode(mode) && sysmap.Exists(req.ProjectRoot) {
			finalPhase = "checking system map"
			finalCheck = func() { m.runMapOnly(c, req, mode) }
		}
		holdForFixes := false
		if req.step == nil && isCodingMode(req.ModeID) && !m.interrupted[c.ID] && !orchHold {
			if open := pendingFixes(c); len(open) > 0 {
				last, allowNext := lastAssistantText(c), planNext == nil && !escalate
				holdForFixes = planNext == nil && !escalate
				if holdForFixes {
					m.setPhase(c, "checking corrections")
				}
				go func() {
					next := m.fixTurn(c, open, last, ok, req, allowNext)
					// While the corrections continue, the chat stays "running": an idle status here
					// would let a queued user message be sent into a chat that is busy a moment
					// later ("the agent is still working").
					if holdForFixes && next == nil && finalCheck != nil {
						m.mu.Lock()
						m.setPhase(c, finalPhase)
						m.mu.Unlock()
						finalCheck()
						return
					}
					if holdForFixes && next == nil {
						m.mu.Lock()
						if c.Status == "running" {
							if ok || m.interrupted[c.ID] {
								m.setStatus(c, "idle")
							} else {
								m.setStatus(c, "error")
							}
							m.afterStatus(c)
						}
						m.mu.Unlock()
					}
					if next != nil && finalPhase == "plan review" {
						m.mu.Lock()
						if c.Plan != nil {
							c.Plan.verifyPending = true // the plan check follows the corrections turn
						}
						m.endReview(c)
						m.mu.Unlock()
					}
					if next != nil {
						if err := m.Send(*next); err != nil {
							m.mu.Lock()
							m.sysItem(c, "error", err.Error())
							m.setStatus(c, "error")
							m.mu.Unlock()
						}
					}
				}()
			}
		}
		if planNext != nil {
			next := *planNext
			last := lastAssistantText(c)
			go func() {
				// Heuristics found no question; a local model double-checks that the agent is not
				// waiting for input (data, a choice, a confirmation) before the next auto turn.
				j := m.judgeReply(c, last)
				if !j.Blocked && len(j.Decisions) > 0 {
					// Not blocked, only questions about the feature: take the first option of each,
					// log it and carry the answers into the next turn.
					if ans := m.answerDecisions(c, j.Decisions); ans != "" {
						next.planContinue = ans + "\n\n" + next.planContinue
					}
				}
				if j.Blocked {
					m.mu.Lock()
					m.stopForAnswer(c)
					if c.Status == "running" {
						m.setStatus(c, "idle")
					}
					m.persist(c, true)
					m.mu.Unlock()
					return
				}
				if err := m.Send(next); err != nil {
					m.mu.Lock()
					m.sysItem(c, "error", err.Error())
					m.setStatus(c, "error")
					m.mu.Unlock()
				}
			}()
		}
		// Shrink this turn's bulky tool results before the next --resume re-reads them (not while
		// another turn follows right away: it would wait for the pass).
		if ok && !escalate && planNext == nil && !orchHold && req.step == nil && !m.interrupted[c.ID] {
			m.startPostTurn(c, mode)
		}
		// Pipeline post_check, when the request is done (no plan round or plan item follows) and
		// the corrections check (if any) left nothing to continue: the chat stays "running" until it reports.
		holdForPost := false
		if finalCheck != nil && !holdForFixes {
			holdForPost = true
			m.setPhase(c, finalPhase)
			go finalCheck()
		}
		m.checkBudget(c)
		// While escalating, between checklist steps or auto-plan turns the chat stays "running",
		// so queued messages wait; whoever continues sets the final status.
		if escalate || req.step != nil || planNext != nil || holdForFixes || orchHold || holdForPost {
		} else if ok || m.interrupted[c.ID] {
			m.setStatus(c, "idle")
			m.afterStatus(c)
		} else {
			m.setStatus(c, "error")
			m.afterStatus(c)
		}
		// The agent asked for an integration: its tool call is already answered, so resume the
		// session with it connected (once per message).
		if escalate {
			label := requested
			if in := ws.Integration(requested); in != nil && in.Label != "" {
				label = in.Label
			}
			m.push(c, &Item{Kind: "system", ID: newID(), Level: "info", Text: "Connected " + label + " for this request", Integration: requested, Ts: now()})
			keep := slices.Clone(ints)
			next := SendRequest{ChatID: c.ID, ProjectRoot: req.ProjectRoot, ModeID: mode.ID, Overrides: req.Overrides, Memory: req.Memory,
				Integrations: &keep, continueWith: requested}
			go func() {
				if err := m.Send(next); err != nil {
					m.mu.Lock()
					m.sysItem(c, "error", err.Error())
					m.setStatus(c, "error")
					m.mu.Unlock()
				}
			}()
		}
	}()
	return nil
}

// closeAgents: sub-agents that never got a result must not stay "running". After a good turn,
// background agents launched in it (StartedAt >= keepSince) keep running: their notification
// may still come; the next turn's end closes them. Caller holds m.mu.
func (m *Manager) closeAgents(c *Chat, ok bool, keepSince int64) {
	for _, i := range c.Items {
		if i.Kind == "tool" && i.Agent != nil && i.Agent.Status == "running" {
			if ok && keepSince > 0 && i.Agent.Async && i.Agent.StartedAt >= keepSince {
				continue
			}
			a := *i.Agent
			a.Status = "error"
			if ok {
				a.Status = "done"
			}
			a.EndedAt = now()
			i.Agent = &a
			m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": i.ID, "patch": map[string]any{"agent": i.Agent}})
		}
	}
}

func (m *Manager) Interrupt(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stopped := m.stopChecklist(id)
	if cancel := m.orchCancel[id]; cancel != nil {
		// Executors of a supervisor plan are running: stop them; the lead does not continue.
		m.interrupted[id] = true
		cancel()
		if c := m.chats[id]; c != nil {
			m.sysItem(c, "info", "Stopped by user")
		}
		return
	}
	t := m.running[id]
	if t == nil {
		if stopped {
			if c := m.chats[id]; c != nil {
				m.sysItem(c, "info", "Checklist stopped by user")
			}
		}
		return
	}
	m.interrupted[id] = true
	t.Interrupt()
	if c := m.chats[id]; c != nil {
		m.sysItem(c, "info", "Stopped by user")
		// Stop means stop: no spinner while the process is still exiting.
		m.closeAgents(c, false, 0)
		m.setStatus(c, "idle")
	}
}

func (m *Manager) InterruptAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.running {
		t.Interrupt()
	}
}

// FlushAll writes every loaded chat synchronously (on quit).
func (m *Manager) FlushAll() {
	m.mu.Lock()
	for id, t := range m.saveTimers {
		if t.Stop() {
			m.writes.Done()
		}
		delete(m.saveTimers, id)
	}
	m.mu.Unlock()
	m.writes.Wait() // saves already running finish first
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.chats {
		if c.Status == "running" {
			c.Status = "idle"
		}
		_ = store.WriteJSON(file(c), c)
	}
}

// turnIntegrations: integrations connected for this turn and the on-demand catalog.
// chosen = the composer's chips (nil = route the text locally).
func turnIntegrations(ws workspaces.Workspace, mode claude.Mode, pinned []string, chosen *[]string, files []string, text string) (ints []string, catalog []workspaces.Integration) {
	add := func(id string, onDemandOnly bool) {
		in := ws.Integration(id)
		if in == nil || in.Policy == "off" || (onDemandOnly && in.Policy != "onDemand") || slices.Contains(ints, id) {
			return
		}
		ints = append(ints, id)
	}
	for _, in := range ws.Integrations {
		if in.Policy == "always" {
			add(in.ID, false)
		}
	}
	for _, id := range mode.Integrations {
		add(id, false)
	}
	for _, id := range pinned {
		add(id, false)
	}
	// Safe mode stays minimal: no on-demand catalog or auto-connected integrations unless the
	// mode turns on-demand on explicitly (its own Integrations above still connect).
	if !mode.AllowsOnDemand() || mode.SafeGuard && mode.OnDemand == nil {
		return ints, nil
	}
	routed := chosen
	if routed == nil {
		r := workspaces.Route(ws, text, files)
		routed = &r
	}
	for _, id := range *routed {
		add(id, true)
	}
	for _, in := range ws.Integrations {
		if in.Policy == "onDemand" && !slices.Contains(ints, in.ID) && in.Server != nil {
			catalog = append(catalog, in)
		}
	}
	return ints, catalog
}

// PinIntegration keeps an integration connected for every turn of the chat (or stops).
func (m *Manager) PinIntegration(chatID, id string, pin bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return errors.New("Chat not found")
	}
	c.PinnedIntegrations = slices.DeleteFunc(c.PinnedIntegrations, func(x string) bool { return x == id })
	if pin {
		c.PinnedIntegrations = append(c.PinnedIntegrations, id)
	}
	m.emit(Event{"type": "pinnedIntegrations", "chatId": c.ID, "ids": c.PinnedIntegrations})
	m.persist(c, true)
	return nil
}

// RouteIntegrations previews which integrations the message would connect (composer chips).
func (m *Manager) RouteIntegrations(root, text string, files []string) []string {
	r := workspaces.Route(m.workspace(root), text, files)
	if r == nil {
		r = []string{}
	}
	return r
}

// titleContext: what the chat is about for the local title model — the first request, the first
// answer's opening and the latest request (a title from the first line alone is often vague).
func titleContext(c *Chat) string {
	clip := func(s string, n int) string {
		r := []rune(strings.TrimSpace(s))
		if len(r) > n {
			return string(r[:n])
		}
		return string(r)
	}
	var first, answer, last string
	for _, it := range c.Items {
		switch it.Kind {
		case "user":
			if first == "" {
				first = it.Text
			}
			last = it.Text
		case "assistant":
			if answer == "" && it.Text != "" {
				answer = it.Text
			}
		}
	}
	out := "User: " + clip(first, 300)
	if answer != "" {
		out += "\nAssistant: " + clip(answer, 300)
	}
	if last != "" && last != first {
		out += "\nUser later: " + clip(last, 200)
	}
	return out
}

// userTurns: messages the user sent in this chat.
func userTurns(c *Chat) int {
	n := 0
	for _, it := range c.Items {
		if it.Kind == "user" {
			n++
		}
	}
	return n
}

// findAsyncAgent: the background agent item a task notification is about (newest first).
func findAsyncAgent(items []*Item, taskID, toolUseID string) *Item {
	for k := len(items) - 1; k >= 0; k-- {
		i := items[k]
		if i.Kind != "tool" || i.Agent == nil {
			continue
		}
		if (taskID != "" && i.Agent.AgentID == taskID) || (toolUseID != "" && i.Agent.ToolUseID == toolUseID) {
			return i
		}
	}
	return nil
}

// finishAsyncAgent: a background agent reported; its result replaces the launch notice. Caller holds m.mu.
func (m *Manager) finishAsyncAgent(c *Chat, it *Item, status, text string) {
	a := *it.Agent
	a.Status = "done"
	if s := strings.ToLower(status); s == "failed" || s == "error" || s == "killed" || s == "stopped" {
		a.Status = "error"
	}
	a.EndedAt = now()
	it.Agent = &a
	patch := map[string]any{"agent": it.Agent}
	if text != "" {
		r := clip(text, 20_000)
		isErr := a.Status == "error"
		it.Result, it.IsError = &r, &isErr
		patch["result"], patch["isError"] = r, isErr
	}
	m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": it.ID, "patch": patch})
	if c.Phase == "checking corrections" {
		m.setStatus(c, "idle")
	}
	m.persist(c, false)
}

// openCodeToolModel: the OpenCode model behind a selfide opencode_* tool call ("" for other tools).
func openCodeToolModel(md claude.Mode, tool string) string {
	switch {
	case strings.HasSuffix(tool, "__opencode_ask") && md.OpenCodeLightModel != "":
		return "opencode · " + md.OpenCodeLightModel
	case (strings.HasSuffix(tool, "__opencode_run") || strings.HasSuffix(tool, "__opencode_review")) && md.OpenCodeModel != "":
		return "opencode · " + md.OpenCodeModel
	}
	return ""
}

// isUserTurn: the request is the user's own message, not a turn the IDE sends by itself.
func isUserTurn(req SendRequest) bool {
	return req.continueWith == "" && req.step == nil && req.planContinue == "" && req.orchRound == 0 && req.prechecked == nil
}

// SetOverrides: the chat's model picker changed; the IDE's own next turns follow it.
func (m *Manager) SetOverrides(chatID string, o *Overrides) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.load(chatID)
	if c == nil {
		return errors.New("Chat not found")
	}
	if o != nil && o.Model == "" && o.Effort == "" && o.Thinking == nil {
		o = nil
	}
	c.Overrides, c.OverridesSet = o, true
	m.persist(c, false)
	return nil
}
