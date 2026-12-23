// Package workspaces: a Workspace groups projects and owns what their agents may use — MCP
// integrations, plugins, skills, modes — and the accounts processes run under (Claude account,
// GitHub, Google, Keychain secrets). Isolation is per process (env vars), never via ~/.claude.
package workspaces

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"selfide/internal/store"
)

const DefaultID = "default"

type Triggers struct {
	Keywords []string `json:"keywords"`
	URLs     []string `json:"urls"`
	Files    []string `json:"files"`
}

// Integration is an MCP server the workspace's agents may use.
type Integration struct {
	ID       string         `json:"id"`
	Label    string         `json:"label"`
	Server   map[string]any `json:"server"`  // as in .mcp.json: {command,args,env} or {type,url,headers}
	Summary  string         `json:"summary"` // one line for the on-demand catalog
	Policy   string         `json:"policy"`  // always | onDemand | off
	Triggers Triggers       `json:"triggers"`
	Tools    []string       `json:"tools,omitempty"` // allowlist; empty = all tools of the server
	// Probe: a cheap read-only tool call the IDE uses to verify the connector really works (sign-in
	// included). nil = the status is verified by the first real tool call.
	Probe *IntegrationProbe `json:"probe,omitempty"`
}

type IntegrationProbe struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args,omitempty"`
}

type GitHubAccount struct {
	GHConfigDir string `json:"ghConfigDir,omitempty"`
	GitName     string `json:"gitName,omitempty"`
	GitEmail    string `json:"gitEmail,omitempty"`
	SSHKey      string `json:"sshKey,omitempty"`
}

type GoogleAccount struct {
	CredentialsPath string `json:"credentialsPath,omitempty"`
}

type Workspace struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Color    string   `json:"color,omitempty"`
	Projects []string `json:"projects"`
	// ClaudeAccount: "" = the shared login (~/.claude); otherwise an account id (own CLAUDE_CONFIG_DIR).
	ClaudeAccount string            `json:"claudeAccount,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Secrets       []string          `json:"secrets,omitempty"` // env names whose values live in the Keychain
	GitHub        *GitHubAccount    `json:"github,omitempty"`
	Google        *GoogleAccount    `json:"google,omitempty"`
	Integrations  []Integration     `json:"integrations"`
	// ClaudeAI: claude.ai connectors (Google Drive, …) the agents of this workspace may use.
	ClaudeAI *ClaudeAIConnectors `json:"claudeAi,omitempty"`
	Plugins      []string          `json:"plugins"`   // enabled plugin ids; all others are off
	SkillDirs     []string          `json:"skillDirs"` // folders with skills (SKILL.md); used by modes that allow skills
	// Modes: nil = the global modes (Settings → Agent Modes).
	Modes         []map[string]any `json:"modes,omitempty"`
	DefaultModeID string           `json:"defaultModeId,omitempty"`
	// Models: per-workspace tier models; "" = the global default. Priority: mode > workspace > global.
	Models WorkspaceModels `json:"models,omitempty"`
}

// ClaudeAIConnectors: Allow = connector names (as `claude mcp list` shows them) that load; Known = all
// connectors seen when the choice was made (the rest are blocked by name).
type ClaudeAIConnectors struct {
	Enabled bool     `json:"enabled"`
	Allow   []string `json:"allow"`
	Known   []string `json:"known"`
}

// WorkspaceModels overrides the global tier models for one workspace.
type WorkspaceModels struct {
	Heavy string `json:"heavy,omitempty"`
	Mid   string `json:"mid,omitempty"`
	Light string `json:"light,omitempty"`
	// MidBackend: "" / "claude" = the mid tier is a Claude model; "opencode" = the implementer
	// delegates to the opencode_run tool, and Mid is an opencode "provider/model".
	MidBackend string `json:"midBackend,omitempty"`
	// LightBackend: "opencode" = the helper forwards lookups to opencode_ask; Light is an opencode "provider/model".
	LightBackend string `json:"lightBackend,omitempty"`
}

type file struct {
	Workspaces []Workspace `json:"workspaces"`
}

type Service struct {
	mu   sync.Mutex
	file string // "" = ~/.self_ide/workspaces.json
}

func New() *Service { return &Service{} }

// NewAt stores workspaces in file (tests).
func NewAt(file string) *Service { return &Service{file: file} }

func (s *Service) path() string {
	if s.file != "" {
		return s.file
	}
	return filepath.Join(store.AppDir(), "workspaces.json")
}

// Dir holds generated files of a workspace (gitconfig, skills plugin).
func Dir(id string) string { return filepath.Join(store.AppDir(), "workspaces", id) }

func defaultWorkspace() Workspace {
	return Workspace{ID: DefaultID, Name: "Default", Projects: []string{}, Integrations: []Integration{}, Plugins: []string{}, SkillDirs: []string{}}
}

// List returns all workspaces; "Default" always exists and is first.
func (s *Service) List() []Workspace {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list()
}

func (s *Service) list() []Workspace {
	var f file
	store.ReadJSON(s.path(), &f)
	if !slices.ContainsFunc(f.Workspaces, func(w Workspace) bool { return w.ID == DefaultID }) {
		f.Workspaces = append([]Workspace{defaultWorkspace()}, f.Workspaces...)
	}
	for i := range f.Workspaces {
		w := &f.Workspaces[i]
		if w.Projects == nil {
			w.Projects = []string{}
		}
		if w.Integrations == nil {
			w.Integrations = []Integration{}
		}
		if w.Plugins == nil {
			w.Plugins = []string{}
		}
		if w.SkillDirs == nil {
			w.SkillDirs = []string{}
		}
		for j := range w.Integrations {
			tr := &w.Integrations[j].Triggers
			if tr.Keywords == nil {
				tr.Keywords = []string{}
			}
			if tr.URLs == nil {
				tr.URLs = []string{}
			}
			if tr.Files == nil {
				tr.Files = []string{}
			}
			if w.Integrations[j].Policy == "" {
				w.Integrations[j].Policy = "always" // connected = available in every session
			}
		}
	}
	return f.Workspaces
}

// A hand-edited workspaces.json is checked with the same rules as Save.
func init() {
	store.RegisterValidator("workspaces.json", func(b []byte) error {
		var f file
		if err := json.Unmarshal(b, &f); err != nil {
			return errors.New(`must be {"workspaces": [...]}`)
		}
		return validate(f.Workspaces, false)
	})
}

// Save validates and writes all workspaces.
func (s *Service) Save(list []Workspace) error {
	if err := validate(list, true); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return store.WriteJSONLocked(s.path(), file{list})
}

// validate: unique ids and names, a project in one workspace, valid integration ids.
// needDefault: the list must contain Default (a hand-edited file may omit it; it is added).
func validate(list []Workspace, needDefault bool) error {
	ids := map[string]bool{}
	owner := map[string]string{}
	for _, w := range list {
		if w.ID == "" || ids[w.ID] {
			return fmt.Errorf("workspace id %q is empty or duplicated", w.ID)
		}
		ids[w.ID] = true
		if strings.TrimSpace(w.Name) == "" {
			return errors.New("workspace name is empty")
		}
		for _, p := range w.Projects {
			if o, ok := owner[p]; ok && o != w.ID {
				return fmt.Errorf("project %s is in two workspaces", p)
			}
			owner[p] = w.ID
		}
		iids := map[string]bool{}
		for _, in := range w.Integrations {
			if !validID(in.ID) || iids[in.ID] || in.ID == SelfServer {
				return fmt.Errorf("integration id %q in %s must be unique, [a-z0-9_-] only", in.ID, w.Name)
			}
			iids[in.ID] = true
		}
	}
	if needDefault && !ids[DefaultID] {
		return errors.New("the Default workspace cannot be deleted")
	}
	return nil
}

func validID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// ForProject: the workspace that lists root (or a parent of it); Default otherwise.
func (s *Service) ForProject(root string) Workspace {
	all := s.List()
	best, bestLen := -1, -1
	for i, w := range all {
		for _, p := range w.Projects {
			if (root == p || strings.HasPrefix(root, strings.TrimRight(p, "/")+"/")) && len(p) > bestLen {
				best, bestLen = i, len(p)
			}
		}
	}
	if best >= 0 {
		return all[best]
	}
	for _, w := range all {
		if w.ID == DefaultID {
			return w
		}
	}
	return defaultWorkspace()
}

func (s *Service) Get(id string) (Workspace, bool) {
	for _, w := range s.List() {
		if w.ID == id {
			return w, true
		}
	}
	return Workspace{}, false
}

func (w Workspace) Integration(id string) *Integration {
	for i := range w.Integrations {
		if w.Integrations[i].ID == id {
			return &w.Integrations[i]
		}
	}
	return nil
}

// Target returns the command line (stdio) or URL of an integration, as `claude mcp list` shows it.
func (in Integration) Target() string {
	if u, _ := in.Server["url"].(string); u != "" {
		return u
	}
	cmd, _ := in.Server["command"].(string)
	out := cmd
	if args, ok := in.Server["args"].([]any); ok {
		for _, a := range args {
			if s, ok := a.(string); ok {
				out += " " + s
			}
		}
	}
	return out
}

func expand(p string) string {
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(store.Home(), p[2:])
	}
	return p
}

// Env: variables every process of the workspace gets (agents, terminals, git).
func Env(w Workspace) (map[string]string, error) {
	env := map[string]string{}
	for k, v := range w.Env {
		env[k] = v
	}
	if w.ClaudeAccount != "" {
		env["CLAUDE_CONFIG_DIR"] = AccountDir(w.ClaudeAccount)
	}
	if g := w.GitHub; g != nil {
		if g.GHConfigDir != "" {
			env["GH_CONFIG_DIR"] = expand(g.GHConfigDir)
		}
		if g.GitName != "" || g.GitEmail != "" {
			p, err := gitConfig(w)
			if err != nil {
				return nil, err
			}
			env["GIT_CONFIG_GLOBAL"] = p
		}
		if g.SSHKey != "" {
			env["GIT_SSH_COMMAND"] = "ssh -i " + shellQuote(expand(g.SSHKey)) + " -o IdentitiesOnly=yes"
		}
	}
	if g := w.Google; g != nil && g.CredentialsPath != "" {
		env["GOOGLE_APPLICATION_CREDENTIALS"] = expand(g.CredentialsPath)
	}
	var missing []string
	for _, name := range w.Secrets {
		v, err := SecretGet(w.ID, name)
		if err != nil {
			missing = append(missing, name)
			continue
		}
		env[name] = v
	}
	if len(missing) > 0 {
		return env, fmt.Errorf("Keychain secrets not found for workspace %s: %s", w.Name, strings.Join(missing, ", "))
	}
	return env, nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// gitConfig writes a global gitconfig that includes the user's own and overrides the identity.
func gitConfig(w Workspace) (string, error) {
	var b strings.Builder
	if _, err := os.Stat(filepath.Join(store.Home(), ".gitconfig")); err == nil {
		b.WriteString("[include]\n\tpath = " + filepath.Join(store.Home(), ".gitconfig") + "\n")
	}
	b.WriteString("[user]\n")
	if w.GitHub.GitName != "" {
		b.WriteString("\tname = " + w.GitHub.GitName + "\n")
	}
	if w.GitHub.GitEmail != "" {
		b.WriteString("\temail = " + w.GitHub.GitEmail + "\n")
	}
	p := filepath.Join(Dir(w.ID), "gitconfig")
	return p, store.WriteAtomic(p, []byte(b.String()))
}

// EnvList is Env as KEY=VALUE pairs; errors are dropped (callers that must report use Env).
func EnvList(w Workspace) []string {
	env, _ := Env(w)
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}
