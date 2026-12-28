# Self IDE

An agentic IDE for macOS: a code editor (Monaco, file tree, git, terminals) and Claude Code agent chats in one window. Every project lives in a workspace with its own files, terminals, chats, MCP connectors and secrets.

## Why use it instead of plain Claude Code

Same machine, subscription and repository, one session at a time; the question was *"Explain how request routing and the multi-agent pipeline work in this IDE"* (answers of the same size, both from the code). Tokens come from the CLI session transcripts, sub-agents included. "Weighted" = `input + 0.1·cache read + 1.25·cache write 5m + 2·cache write 1h + 5·output`: a comparison of subscription load, not a price.

| | Claude Code (VS Code extension) | Self IDE (Analysis mode) | Difference |
| --- | --- | --- | --- |
| Model | Opus 5.5 (fixed) | Sonnet 5.5 (auto routing by a local model) | lighter tier |
| API requests / tool calls | 9 / 9 | 3 / 3 | −67% |
| Prompt prefix, first request | 46.6k | 8.6k | −82% |
| Context per request, avg / max | 61.0k / 72.3k | 12.7k / 17.2k | −79% / −76% |
| Cache read | 502.7k | 20.8k | −96% |
| Output | 5.1k | 4.0k | −22% |
| **Weighted load** | **169.0k** | **56.3k** | **−67%** |
| Wall time | 100 s | 31 s | −69% |

A short clarification in Q&A mode cost 23.4k weighted (−86%). Why: a lean prefix (`--strict-mcp-config`, no plugins, no slash commands unless a mode needs them, re-read on every step), targeted reading (search first, then read ranges), and per-message routing that picks the cheapest sufficient model. Coding-task measurements are still to come.

## Features

- **Editor**: bundled Monaco, file tree, git panel with blame, find in files, quick open, terminals, an importable keymap.
- **Agent chats**: each message runs `claude -p --resume <session> --output-format stream-json`; nothing stays running between turns.
- **Modes**: Fast, Plan, Bug, Deep, Code, GUI, Factory. A mode sets prompt, models, tools, permissions and pipeline (pre-check, execution, post-check, GUI check). Safe mode blocks dangerous commands.
- **Factory / supervisor**: a strong model plans, lighter executors work in parallel git worktrees, an independent reviewer accepts or rejects each result; you get accepted work and exceptions.
- **Plans**: an accepted plan becomes a progress file; "auto" runs it to the end.
- **Connectors**: Google Workspace, Jira, internal HTTP services with login/password, any stdio MCP server. Each runs as one long-lived process shared by all agents.
- **System map**: a per-project map of sections, code paths and invariants, checked for staleness after changes.

## Requirements

macOS 12+, Go (see `go.mod`), Node.js 20+, pnpm, Xcode command line tools, the [Claude Code CLI](https://docs.claude.com/claude-code) signed in. Optional: `uv` (Python MCP servers), Ollama. `make doctor` checks them.

## Build

```sh
make setup                   # pnpm install + go mod download
make dev                     # build and run from source
make dmg                     # tests, build, package, install into /Applications
make dmg SKIP_TESTS=1 NO_DESKDIVE=1 INSTALL=0   # no tests, no GUI helper, only dist-wails/
```

The app is signed with a `Self IDE Local` identity if your keychain has one, otherwise ad-hoc (macOS then asks for Screen Recording / Accessibility again after each rebuild). It is not notarized: build it yourself, or run `xattr -dr com.apple.quarantine "Self IDE.app"` on a downloaded copy.

## Building for Windows

Cross-built on macOS, Windows 10+ x64 only, not code-signed (SmartScreen will warn). GUI mode (DeskDive) is not shipped on Windows.

```sh
brew install makensis        # optional: without it you get a zip instead of an installer
make windows                 # UI build -> GOOS=windows go build -> dist-windows/
```

Chain: `gen-defaults` + `vite build` → `scripts/windows-package.sh` → (optional) `go run goversioninfo@v1.4.1` embeds `build/windows/app.manifest`, `icon.ico` and the version → `go build -ldflags "-H windowsgui"` → `dist-windows/SelfIDE.exe` → `makensis build/windows/installer.nsi` → `dist-windows/SelfIDE-Setup.exe` (or `SelfIDE-windows-x64.zip` when `makensis` is missing). The installer puts the app in `%LOCALAPPDATA%\Programs\Self IDE`, adds a Start-menu shortcut and an uninstaller, and downloads the Evergreen WebView2 bootstrapper if the runtime is missing. The version is read from `build/wails/Info.plist`; `make release` uploads the Windows artifact next to the DMG. `build/windows/icon.ico` is a 256px PNG-in-ICO made from `build/icon.png`.

## Configuration

| Where | What |
| --- | --- |
| `~/.self_ide/` (`settings`, `modes`, `commands`, `keymap`, `workspaces`) | global settings, modes, commands, workspaces and integrations |
| `<project>/.self_ide/` | per-project settings, system map, optional `stand.json` for GUI checks |
| Keychain, service `self_ide` | workspace secrets, injected into agents as environment variables |

Add integrations and secrets in Settings → Workspaces. The HTTP-session connector (`--mcp-http-session`) takes its JSON config from `SELF_IDE_HTTP_SESSION`; the session lives only in that process's memory.

## Layout

`cmd/selfide/` app entry and IPC handlers · `internal/` Go backend · `src/` React UI and shared types · `config/` build configs · `native/ai-helper/` optional on-device model helper · `scripts/` packaging · `tests/` vitest.

MIT, see [LICENSE](LICENSE).
