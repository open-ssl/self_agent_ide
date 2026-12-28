// Self IDE — Wails v3 entry point. The UI is src/renderer (built to cmd/selfide/dist-web/ by
// config/vite.config.ts); the backend is internal/*. See AGENTS.md.
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"runtime"
	"selfide/internal/agent"
	"selfide/internal/gui"
	"selfide/internal/httpsession"
	"selfide/internal/imgctx"
	"selfide/internal/mcphost"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"selfide/internal/safeguard"
	"selfide/internal/sysmap"
	"selfide/internal/workspaces"
)

//go:embed all:dist-web
var assets embed.FS

// Event channel names; must match IPC_EVENTS in src/shared/api.ts.
const (
	evtAgent        = "evt:agent"
	evtPty          = "evt:pty"
	evtFs           = "evt:fs"
	evtMenu         = "evt:menu"
	evtConfig       = "evt:config"
	evtIntegrations = "evt:integrations"
)

func main() {
	// Claude Code PreToolUse hook for Safe mode: `Self IDE --safe-hook` (see internal/claude).
	if len(os.Args) > 1 && os.Args[1] == "--safe-hook" {
		os.Exit(safeguard.RunHook())
	}
	// PreToolUse hook of read-only modes with a plan: only the plan file may be edited.
	if len(os.Args) > 1 && os.Args[1] == "--edit-only" {
		os.Exit(safeguard.RunEditOnlyHook())
	}
	// PreToolUse hook of a mode switched inside a warm session: the new mode's tool limits.
	if len(os.Args) > 1 && os.Args[1] == "--mode-guard" {
		os.Exit(safeguard.RunModeGuardHook())
	}
	// PreToolUse Read hook: shrinks oversized images and blocks re-reading one already loaded.
	if len(os.Args) > 1 && os.Args[1] == "--image-hook" {
		os.Exit(imgctx.RunHook())
	}
	// Where the context of a CLI session went: `Self IDE --context-report <session.jsonl>`.
	if len(os.Args) > 2 && os.Args[1] == "--context-report" {
		data, err := os.ReadFile(os.Args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(agent.ParseLiveContext(data).Report())
		os.Exit(0)
	}
	// The system map's deterministic part for agents and scripts: `Self IDE --sysmap status|stale|seal|init|impact`.
	if len(os.Args) > 1 && os.Args[1] == "--sysmap" {
		os.Exit(sysmap.CLI(os.Args[2:], os.Stdout, os.Stderr))
	}
	// stdio MCP server with request_integration (on-demand integrations, see internal/workspaces).
	if len(os.Args) > 1 && os.Args[1] == "--mcp-selfide" {
		os.Exit(workspaces.RunSelfServer(os.Stdin, os.Stdout))
	}
	// An agent's stdio connector: a pipe to the IDE's long-lived connector process (internal/mcphost).
	if len(os.Args) > 1 && os.Args[1] == "--mcp-proxy" {
		os.Exit(mcphost.RunProxy(os.Stdin, os.Stdout))
	}
	// stdio MCP server with the GUI control tools (internal/gui).
	if len(os.Args) > 1 && os.Args[1] == "--mcp-gui" {
		os.Exit(gui.RunServer(os.Stdin, os.Stdout))
	}
	// A connector for an internal HTTP service that logs in with a login/password instead of
	// OAuth (internal/httpsession): one long-lived process per workspace integration, config in
	// SELF_IDE_HTTP_SESSION, credentials in the workspace's Keychain secrets.
	if len(os.Args) > 1 && os.Args[1] == "--mcp-http-session" {
		os.Exit(httpsession.RunServer(os.Stdin, os.Stdout))
	}
	// Inherited from editors like VS Code; must not leak into shells/agents spawned by the IDE.
	os.Unsetenv("ELECTRON_RUN_AS_NODE")

	b := &Bridge{}
	app := application.New(application.Options{
		Name:        "Self IDE",
		Description: "Agentic IDE: IDE-like editor + Claude Code agents in one window",
		Services:    []application.Service{application.NewService(b)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	// Serialize now: payloads may reference objects the backend keeps mutating.
	emit := func(name string, data any) {
		b, err := json.Marshal(data)
		if err != nil {
			log.Printf("[emit] %s: %v", name, err)
			return
		}
		app.Event.Emit(name, json.RawMessage(b))
	}
	svc := newServices(emit)
	b.reg = registerHandlers(app, svc)

	app.Menu.SetApplicationMenu(buildMenu(app, func(a string) { emit(evtMenu, a) }))

	winOpts := application.WebviewWindowOptions{
		Title:            "Self IDE",
		Width:            1600,
		Height:           1000,
		MinWidth:         900,
		MinHeight:        600,
		BackgroundColour: application.NewRGB(0x1e, 0x1f, 0x22),
		URL:              "/",
		DevToolsEnabled:  true,
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInset,
			// Esc belongs to the IDE (dialogs, search); never let it leave full screen.
			DisableEscapeExitsFullscreen: true,
			InvisibleTitleBarHeight:      0,
		},
	}
	platformWindowOptions(&winOpts)
	win := app.Window.NewWithOptions(winOpts)
	b.win = win
	// In full screen macOS shows its own title bar; the UI drops its traffic-light padding.
	win.OnWindowEvent(events.Common.WindowFullscreen, func(*application.WindowEvent) { emit(evtMenu, "fullscreen:on") })
	win.OnWindowEvent(events.Common.WindowUnFullscreen, func(*application.WindowEvent) { emit(evtMenu, "fullscreen:off") })

	app.OnShutdown(svc.shutdown)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func buildMenu(app *application.App, action func(string)) *application.Menu {
	m := application.NewMenu()
	appMenu := m.AddSubmenu("Self IDE")
	appMenu.AddRole(application.About)
	appMenu.AddSeparator()
	// Shortcuts are handled by the renderer keymap; the menu only shows the hint.
	appMenu.Add("Settings…").OnClick(func(*application.Context) { action("settings") })
	appMenu.AddSeparator()
	if runtime.GOOS == "darwin" { // Hide/Hide Others are macOS-only roles
		appMenu.AddRole(application.Hide)
		appMenu.AddRole(application.HideOthers)
		appMenu.AddSeparator()
	}
	appMenu.AddRole(application.Quit) // role accelerator is CmdOrCtrl-aware (Cmd+Q / Alt+F4 on Windows)

	file := m.AddSubmenu("File")
	file.Add("Open Project…").OnClick(func(*application.Context) { action("openFile") })
	file.Add("Open Project in New Space…").OnClick(func(*application.Context) { action("newSpace") })
	file.AddSeparator()
	file.Add("Save").OnClick(func(*application.Context) { action("save") })

	// Edit menu without Redo: its ⇧⌘Z would never reach the page (Rollback Lines in the
	// IDE keymap); redo stays on the keymap's shortcut inside the editor.
	edit := m.AddSubmenu("Edit")
	edit.AddRole(application.Undo)
	edit.AddSeparator()
	edit.AddRole(application.Cut)
	edit.AddRole(application.Copy)
	edit.AddRole(application.Paste)
	edit.AddRole(application.SelectAll)
	// No Reload role: its ⌘R belongs to Replace in the editor (IDE keymap).
	view := m.AddSubmenu("View")
	view.AddRole(application.OpenDevTools)
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)
	m.AddRole(application.WindowMenu)
	return m
}
