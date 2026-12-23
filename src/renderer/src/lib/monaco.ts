import * as monaco from 'monaco-editor'
import { loader } from '@monaco-editor/react'
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'
import JsonWorker from 'monaco-editor/esm/vs/language/json/json.worker?worker'
import CssWorker from 'monaco-editor/esm/vs/language/css/css.worker?worker'
import HtmlWorker from 'monaco-editor/esm/vs/language/html/html.worker?worker'
import TsWorker from 'monaco-editor/esm/vs/language/typescript/ts.worker?worker'

// Bundle Monaco locally (no CDN): works offline and under the strict CSP.
self.MonacoEnvironment = {
  getWorker(_: unknown, label: string) {
    if (label === 'json') return new JsonWorker()
    if (label === 'css' || label === 'scss' || label === 'less') return new CssWorker()
    if (label === 'html' || label === 'handlebars' || label === 'razor') return new HtmlWorker()
    if (label === 'typescript' || label === 'javascript') return new TsWorker()
    return new EditorWorker()
  }
}
loader.config({ monaco })

monaco.editor.defineTheme('darcula', {
  base: 'vs-dark',
  inherit: true,
  rules: [
    { token: 'comment', foreground: '7A7E85', fontStyle: 'italic' },
    { token: 'keyword', foreground: 'CF8E6D' },
    { token: 'string', foreground: '6AAB73' },
    { token: 'number', foreground: '2AACB8' },
    { token: 'type', foreground: 'BCBEC4' },
    { token: 'function', foreground: '56A8F5' },
    { token: 'variable', foreground: 'BCBEC4' },
    { token: 'constant', foreground: 'C77DBB' },
    { token: 'tag', foreground: 'D5B778' },
    { token: 'attribute.name', foreground: 'BABABA' },
    { token: 'delimiter', foreground: 'BCBEC4' }
  ],
  colors: {
    'editor.background': '#1E1F22',
    'editor.foreground': '#BCBEC4',
    'editorLineNumber.foreground': '#4B5059',
    'editorLineNumber.activeForeground': '#A1A3AB',
    'editor.lineHighlightBackground': '#26282E',
    'editor.selectionBackground': '#214283',
    'editorCursor.foreground': '#CED0D6',
    'editorIndentGuide.background1': '#313438',
    'editorGutter.background': '#1E1F22',
    'diffEditor.insertedTextBackground': '#2A3A2C80',
    'diffEditor.removedTextBackground': '#4A2A2A80'
  }
})

const EDITOR_ACTIONS: Record<string, string> = {
  'editor.selectWord': 'editor.action.smartSelect.expand',
  'editor.redo': 'redo',
  'editor.comment': 'editor.action.commentLine',
  'editor.format': 'editor.action.formatDocument',
  'editor.find': 'actions.find',
  'editor.replace': 'editor.action.startFindReplaceAction',
  'editor.caretsAtLineStarts': 'selfide.caretsAtLineStarts',
  'editor.expandAll': 'editor.unfoldAll',
  'editor.collapseAll': 'editor.foldAll',
  'editor.toggleFold': 'editor.toggleFold',
  'editor.gotoLine': 'editor.action.gotoLine',
  'editor.duplicate': 'editor.action.copyLinesDownAction',
  'editor.deleteLine': 'editor.action.deleteLines',
  'editor.rollbackLines': 'selfide.rollbackLines',
  'editor.copyPath': 'selfide.copyPath',
  'editor.splitRight': 'selfide.splitRight',
  'editor.splitDown': 'selfide.splitDown'
}

const KEYS: Record<string, number> = {
  '[': monaco.KeyCode.BracketLeft, ']': monaco.KeyCode.BracketRight, '-': monaco.KeyCode.Minus, '=': monaco.KeyCode.Equal,
  '/': monaco.KeyCode.Slash, '\\': monaco.KeyCode.Backslash, ',': monaco.KeyCode.Comma, '.': monaco.KeyCode.Period,
  ';': monaco.KeyCode.Semicolon, backspace: monaco.KeyCode.Backspace, enter: monaco.KeyCode.Enter, escape: monaco.KeyCode.Escape,
  tab: monaco.KeyCode.Tab, space: monaco.KeyCode.Space, left: monaco.KeyCode.LeftArrow, right: monaco.KeyCode.RightArrow,
  up: monaco.KeyCode.UpArrow, down: monaco.KeyCode.DownArrow, delete: monaco.KeyCode.Delete, home: monaco.KeyCode.Home, end: monaco.KeyCode.End
}

function toMonaco(k: string): number | null {
  const parts = k.split('+')
  const key = parts.pop()!
  let code: number | undefined = KEYS[key]
  if (code === undefined && /^[a-z]$/.test(key)) code = monaco.KeyCode[`Key${key.toUpperCase()}` as keyof typeof monaco.KeyCode] as number
  if (code === undefined && /^\d$/.test(key)) code = monaco.KeyCode[`Digit${key}` as keyof typeof monaco.KeyCode] as number
  if (code === undefined && /^f\d+$/.test(key)) code = monaco.KeyCode[key.toUpperCase() as keyof typeof monaco.KeyCode] as number
  if (code === undefined) return null
  let mods = 0
  if (parts.includes('meta')) mods |= monaco.KeyMod.CtrlCmd
  if (parts.includes('ctrl')) mods |= monaco.KeyMod.WinCtrl
  if (parts.includes('alt')) mods |= monaco.KeyMod.Alt
  if (parts.includes('shift')) mods |= monaco.KeyMod.Shift
  return mods | code
}

let applied: monaco.IDisposable | null = null

/**
 * Apply IDE-style editor shortcuts and unbind Monaco defaults that clash with IDE-level
 * shortcuts (e.g. ⌘E, ⌘1, ⌘K chords), so global actions win.
 */
/**
 * Diagnostics: only real syntax errors. The editor has no project (no node_modules, path
 * aliases or tsconfig), so type/semantic checks would mark valid code red (unresolved imports,
 * JSX types). Syntax checks run with JSX and modern syntax enabled.
 */
const tsCompilerOptions: monaco.languages.typescript.CompilerOptions = {
  target: monaco.languages.typescript.ScriptTarget.ESNext,
  module: monaco.languages.typescript.ModuleKind.ESNext,
  moduleResolution: monaco.languages.typescript.ModuleResolutionKind.NodeJs,
  jsx: monaco.languages.typescript.JsxEmit.Preserve,
  allowJs: true,
  allowNonTsExtensions: true,
  esModuleInterop: true,
  experimentalDecorators: true,
  isolatedModules: true
}
for (const d of [monaco.languages.typescript.typescriptDefaults, monaco.languages.typescript.javascriptDefaults]) {
  d.setCompilerOptions(tsCompilerOptions)
  d.setDiagnosticsOptions({ noSemanticValidation: true, noSyntaxValidation: false, noSuggestionDiagnostics: true })
}
// tsconfig/jsconfig/.vscode settings are JSON with comments and trailing commas: not errors.
monaco.languages.json.jsonDefaults.setDiagnosticsOptions({ validate: true, allowComments: true, trailingCommas: 'ignore', schemaValidation: 'ignore', enableSchemaRequest: false })
// CSS: don't flag unknown/vendor properties (Tailwind and friends).
for (const d of [monaco.languages.css.cssDefaults, monaco.languages.css.scssDefaults, monaco.languages.css.lessDefaults]) {
  d.setOptions({ validate: true, lint: { unknownProperties: 'ignore', unknownVendorSpecificProperties: 'ignore' } })
}

export function applyEditorKeymap(keymap: Record<string, string[]>, globalKeys: string[]) {
  applied?.dispose()
  const rules: monaco.editor.IKeybindingRule[] = []
  for (const [action, cmd] of Object.entries(EDITOR_ACTIONS)) {
    for (const k of keymap[action] ?? []) {
      const kb = toMonaco(k)
      if (kb === null) continue
      rules.push({ keybinding: kb, command: cmd })
      // ⇧⌘Z is Monaco's redo on macOS; a IDE keymap may give it to Rollback Lines.
      if (kb === (monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.KeyZ) && cmd !== 'redo') rules.push({ keybinding: kb, command: '-redo' })
    }
  }
  for (const k of globalKeys) {
    const kb = toMonaco(k)
    if (kb !== null) rules.push({ keybinding: kb, command: null })
  }
  // Chord prefix ⌘K would swallow the commit shortcut.
  rules.push({ keybinding: monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyK, command: null })
  // ⌘G / ⇧⌘G must not open the find widget (search is ⌘F, replace ⌘R).
  rules.push({ keybinding: monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyG, command: '-editor.action.nextMatchFindAction' })
  rules.push({ keybinding: monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.KeyG, command: '-editor.action.previousMatchFindAction' })
  rules.push({ keybinding: monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyG, command: null })
  rules.push({ keybinding: monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.KeyG, command: null })
  applied = monaco.editor.addKeybindingRules(rules)
}

/**
 * Route "Format Document" for every language to the main-process formatter (Prettier, ruff,
 * gofmt, …). Registered per language so it wins over Monaco's built-in JSON/TS formatters.
 */
let formatRegistered = false
export function registerFormatter(format: (path: string, text: string) => Promise<{ content: string | null; error?: string }>, onError: (msg: string) => void) {
  if (formatRegistered) return
  formatRegistered = true
  const provider: monaco.languages.DocumentFormattingEditProvider = {
    displayName: 'Self IDE',
    async provideDocumentFormattingEdits(model) {
      if (model.uri.scheme !== 'file') return []
      const r = await format(model.uri.fsPath, model.getValue())
      if (r.content === null) {
        onError(r.error ?? 'Nothing to format')
        return []
      }
      return r.content === model.getValue() ? [] : [{ range: model.getFullModelRange(), text: r.content }]
    }
  }
  const ids = new Set(monaco.languages.getLanguages().map((l) => l.id).concat(['toml', 'dotenv', 'makefile', 'caddyfile', 'ignore', 'log', 'plaintext']))
  ids.forEach((id) => monaco.languages.registerDocumentFormattingEditProvider(id, provider))
}

/**
 * Inline AI ghost-text completions for every language (Tab accepts, ⌥→ / ⌘→ accepts a word).
 * Debounced; a new keystroke cancels the pending request via Monaco's cancellation token.
 */
let inlineRegistered = false
let inlineSeq = 0
export function registerInlineCompletions(
  complete: (req: { kind: 'code'; before: string; after: string; path?: string; language?: string; requestId: string }) => Promise<{ text: string }>,
  cancel: (requestId: string) => void,
  isEnabled: () => boolean
) {
  if (inlineRegistered) return
  inlineRegistered = true
  monaco.languages.registerInlineCompletionsProvider('*', {
    async provideInlineCompletions(model, position, context, token) {
      if (!isEnabled() || model.uri.scheme !== 'file') return { items: [] }
      // Only at the end of a line (ignoring trailing whitespace).
      const line = model.getLineContent(position.lineNumber)
      if (line.slice(position.column - 1).trim()) return { items: [] }
      const explicit = context.triggerKind === monaco.languages.InlineCompletionTriggerKind.Explicit
      if (!explicit) {
        await new Promise((r) => setTimeout(r, 150))
        if (token.isCancellationRequested) return { items: [] }
      }
      const full = model.getValue()
      const offset = model.getOffsetAt(position)
      const before = full.slice(Math.max(0, offset - 1500), offset)
      if (before.trim().length < 3) return { items: [] }
      const requestId = `code-${++inlineSeq}`
      const sub = token.onCancellationRequested(() => cancel(requestId))
      try {
        const r = await complete({ kind: 'code', before, after: full.slice(offset, offset + 300), path: model.uri.fsPath, language: model.getLanguageId(), requestId })
        if (token.isCancellationRequested || !r.text) return { items: [] }
        return { items: [{ insertText: r.text, range: new monaco.Range(position.lineNumber, position.column, position.lineNumber, position.column) }] }
      } catch {
        return { items: [] }
      } finally {
        sub.dispose()
      }
    },
    freeInlineCompletions() {}
  })
}

export { monaco }
