package claude

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// Memory off: no memory text anywhere in the argv. Memory on: it is in the system prompt flag.
func TestMemoryInstructionsOnlyWhenOn(t *testing.T) {
	m := Mode{ID: "code", HeavyModel: "opus", LightModel: "haiku", Primary: "heavy", PermissionMode: "default"}
	const mem = "Long-term memory: an Obsidian vault"

	off, _, err := BuildArgs(m, ArgsContext{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(off, "\n"), "Obsidian") {
		t.Fatalf("memory off must not add instructions: %v", off)
	}

	on, _, err := BuildArgs(m, ArgsContext{MemoryInstructions: mem})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(on, "--append-system-prompt")
	if i < 0 || i+1 >= len(on) || !strings.Contains(on[i+1], mem) {
		t.Fatalf("memory on must put instructions into --append-system-prompt: %v", on)
	}
}

// Supervisor + memory: one --append-system-prompt flag carrying both texts.
func TestSupervisorAndMemoryShareOneFlag(t *testing.T) {
	m := Mode{ID: "sup", HeavyModel: "opus", LightModel: "haiku", Primary: "heavy", Supervisor: true, PermissionMode: "default"}
	args, _, err := BuildArgs(m, ArgsContext{MemoryInstructions: "MEMTEXT"})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range args {
		if a == "--append-system-prompt" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want exactly one --append-system-prompt, got %d", n)
	}
	i := slices.Index(args, "--append-system-prompt")
	if !strings.Contains(args[i+1], "MEMTEXT") || !strings.Contains(args[i+1], "Verification loop limit") {
		t.Fatalf("flag must carry both texts: %q", args[i+1])
	}
}

// Lean launch: no global MCP/skills, plugins off and Safe hook merged into one --settings,
// read-only modes get --tools so other tool schemas are not loaded.
func TestLeanArgs(t *testing.T) {
	dir := t.TempDir()
	safe := dir + "/safe.json"
	_ = os.WriteFile(safe, []byte(`{"hooks":{"PreToolUse":[]}}`), 0o644)
	m := Mode{HeavyModel: "opus", Primary: "heavy", PermissionMode: "default", SafeGuard: true, AllowedTools: []string{"Read", "Grep", "LS", "Bash(git:*)", "mcp__x__y"}}
	args, _, err := BuildArgs(m, ArgsContext{SafeSettingsPath: safe, DisabledPlugins: []string{"p@m"}, MemoryMCPConfig: "/mem.json"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"--strict-mcp-config", "--disable-slash-commands"} {
		if !slices.Contains(args, f) {
			t.Fatalf("missing %s: %v", f, args)
		}
	}
	if i := slices.Index(args, "--tools"); i < 0 || args[i+1] != "Read,Grep,Bash" {
		t.Fatalf("tools: %v", args)
	}
	n := 0
	for i, a := range args {
		if a == "--settings" {
			n++
			if !strings.Contains(args[i+1], `"p@m":false`) || !strings.Contains(args[i+1], "PreToolUse") {
				t.Fatalf("settings must merge plugins and hook: %s", args[i+1])
			}
		}
	}
	if n != 1 || !slices.Contains(args, "/mem.json") {
		t.Fatalf("want one --settings and memory mcp config: %v", args)
	}
	full, _, _ := BuildArgs(Mode{HeavyModel: "opus", PermissionMode: "auto"}, ArgsContext{})
	if slices.Contains(full, "--tools") {
		t.Fatalf("modes without a tool list keep the default set: %v", full)
	}
}

// Skills only where the mode allows them; explicit tools win; workspace plugins stay on.
func TestWorkspaceArgs(t *testing.T) {
	m := Mode{HeavyModel: "opus", PermissionMode: "auto", Skills: true, Tools: []string{"Read", "Edit"}, Supervisor: true}
	args, _, _ := BuildArgs(m, ArgsContext{PluginDir: "/ws/plugin", MCPInline: `{"mcpServers":{}}`, ExtraSystem: "CATALOG",
		DisabledPlugins: []string{"a@x", "b@y"}, EnabledPlugins: []string{"b@y"}})
	if slices.Contains(args, "--disable-slash-commands") || !slices.Contains(args, "/ws/plugin") {
		t.Fatalf("skills mode: %v", args)
	}
	if i := slices.Index(args, "--tools"); args[i+1] != "Read,Edit" {
		t.Fatalf("tools: %v", args[i+1])
	}
	i := slices.Index(args, "--settings")
	if !strings.Contains(args[i+1], `"a@x":false`) || !strings.Contains(args[i+1], `"b@y":true`) {
		t.Fatal(args[i+1])
	}
	if j := slices.Index(args, "--append-system-prompt"); !strings.Contains(args[j+1], "CATALOG") {
		t.Fatal(args)
	}
	off, _, _ := BuildArgs(Mode{HeavyModel: "opus", PermissionMode: "auto"}, ArgsContext{PluginDir: "/ws/plugin"})
	if !slices.Contains(off, "--disable-slash-commands") || slices.Contains(off, "/ws/plugin") {
		t.Fatalf("no-skills mode: %v", off)
	}
}
