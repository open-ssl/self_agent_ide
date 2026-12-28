import type { KeymapOverrides } from './types'

/**
 * Key strings use the format "meta+shift+n" (lowercase, '+'-joined, modifiers first in the
 * order meta, ctrl, alt, shift). "shift shift" is the special double-shift gesture.
 */
export interface ActionDef {
  id: string
  label: string
  /** the IDE action id this maps to, for keymap import. */
  jb?: string
  /** Handled by Monaco itself; we only document/override it. */
  editor?: boolean
}

export const ACTIONS: ActionDef[] = [
  { id: 'searchEverywhere', label: 'Search Everywhere', jb: 'SearchEverywhere' },
  { id: 'gotoFile', label: 'Go to File', jb: 'GotoFile' },
  { id: 'openFile', label: 'Open Project/File…', jb: 'OpenFile' },
  { id: 'recentProjects', label: 'Recent Projects', jb: 'ManageRecentProjects' },
  { id: 'recentFiles', label: 'Recent Files', jb: 'RecentFiles' },
  { id: 'toggleProject', label: 'Project tool window', jb: 'ActivateProjectToolWindow' },
  { id: 'toggleTerminal', label: 'Terminal tool window', jb: 'ActivateTerminalToolWindow' },
  { id: 'toggleGit', label: 'Commit tool window', jb: 'ActivateCommitToolWindow' },
  { id: 'commit', label: 'Commit…', jb: 'CheckinProject' },
  { id: 'push', label: 'Push…', jb: 'Vcs.Push' },
  // In the IDE Vcs.ShowMessageHistory (⌘E) works only inside the commit dialog, which handles ⌘E itself.
  { id: 'vcsHistory', label: 'VCS message history' },
  { id: 'save', label: 'Save', jb: 'SaveAll' },
  { id: 'closeTab', label: 'Close Tab', jb: 'CloseContent' },
  { id: 'nextTab', label: 'Next Tab', jb: 'NextTab' },
  { id: 'prevTab', label: 'Previous Tab', jb: 'PreviousTab' },
  { id: 'nextSplitter', label: 'Next Splitter', jb: 'NextSplitter' },
  { id: 'prevSplitter', label: 'Previous Splitter', jb: 'PrevSplitter' },
  { id: 'back', label: 'Navigate Back', jb: 'Back' },
  { id: 'forward', label: 'Navigate Forward', jb: 'Forward' },
  { id: 'findInFiles', label: 'Find in Files', jb: 'FindInPath' },
  { id: 'selectInProject', label: 'Select in Project View', jb: 'SelectInProjectView' },
  { id: 'settings', label: 'Settings', jb: 'ShowSettings' },
  { id: 'newSpace', label: 'Open project in new space' },
  { id: 'splitSpaces', label: 'Split spaces side by side' },
  { id: 'nextProject', label: 'Next open project' },
  { id: 'prevProject', label: 'Previous open project' },
  { id: 'toggleAgent', label: 'Agent tool window' },
  { id: 'focusAgent', label: 'Focus agent input' },
  { id: 'agent.newSession', label: 'New agent session' },
  { id: 'interruptAgent', label: 'Interrupt agent' },
  { id: 'expandComposer', label: 'Expand agent input' },
  { id: 'agentsHub', label: 'Agents hub (toggle)' },
  { id: 'agentsDashboard', label: 'Agents dashboard (toggle)' },
  { id: 'agentFocus', label: 'Agent only view (toggle)' },
  { id: 'dictate', label: 'Dictate into agent input (macOS Dictation)' },
  { id: 'newTerminal', label: 'New terminal tab' },
  // Editor actions forwarded to Monaco
  { id: 'editor.selectWord', label: 'Extend selection (word)', jb: 'EditorSelectWord', editor: true },
  { id: 'editor.redo', label: 'Redo', jb: '$Redo', editor: true },
  { id: 'editor.comment', label: 'Comment line', jb: 'CommentByLineComment', editor: true },
  { id: 'editor.format', label: 'Reformat code', jb: 'ReformatCode', editor: true },
  { id: 'editor.find', label: 'Find', jb: 'Find', editor: true },
  { id: 'editor.replace', label: 'Replace', jb: 'Replace', editor: true },
  { id: 'editor.caretsAtLineStarts', label: 'Add carets to starts of selected lines', editor: true },
  { id: 'editor.expandAll', label: 'Expand all', jb: 'ExpandAll', editor: true },
  { id: 'editor.collapseAll', label: 'Collapse all', jb: 'CollapseAll', editor: true },
  { id: 'editor.toggleFold', label: 'Collapse/expand block at caret', editor: true },
  { id: 'editor.gotoLine', label: 'Go to line', jb: 'GotoLine', editor: true },
  { id: 'editor.duplicate', label: 'Duplicate line', jb: 'EditorDuplicate', editor: true },
  { id: 'editor.deleteLine', label: 'Delete line', jb: 'EditorDeleteLine', editor: true },
  { id: 'editor.rollbackLines', label: 'Rollback changed lines (Git)', jb: 'Vcs.RollbackChangedLines', editor: true },
  { id: 'editor.copyPath', label: 'Copy absolute path of the file', jb: 'CopyPaths', editor: true },
  { id: 'editor.splitRight', label: 'Split editor right', jb: 'SplitVertically', editor: true },
  { id: 'editor.splitDown', label: 'Split editor down', jb: 'SplitHorizontally', editor: true }
]

/** the IDE "Mac OS X 10.5+" defaults. */
export const DEFAULT_KEYMAP: Record<string, string[]> = {
  searchEverywhere: ['shift shift'],
  gotoFile: ['meta+shift+o'],
  openFile: [],
  recentProjects: [],
  recentFiles: ['meta+e'],
  toggleProject: ['meta+1'],
  toggleTerminal: ['alt+f12'],
  toggleGit: ['meta+0'],
  commit: ['meta+k'],
  push: ['meta+shift+k'],
  vcsHistory: [],
  save: ['meta+s'],
  closeTab: ['meta+w'],
  nextTab: ['ctrl+right'],
  prevTab: ['ctrl+left'],
  nextSplitter: [],
  prevSplitter: [],
  back: ['meta+['],
  forward: ['meta+]'],
  findInFiles: ['meta+shift+f'],
  selectInProject: [],
  settings: ['meta+,'],
  newSpace: ['meta+shift+t'],
  splitSpaces: ['meta+alt+\\'],
  nextProject: ['meta+ctrl+right'],
  prevProject: ['meta+ctrl+left'],
  toggleAgent: ['meta+3'],
  focusAgent: ['meta+i'],
  'agent.newSession': ['meta+t'],
  interruptAgent: ['meta+.'],
  expandComposer: ['meta+shift+e'],
  dictate: ['meta+shift+d'],
  agentFocus: ['meta+ctrl+a'],
  // ⌘5 was free in every layer (defaults, bundled the IDE copy, mode hotkeys use ⌃1…⌃9).
  agentsHub: ['meta+4'],
  agentsDashboard: ['meta+5'],
  // ⌘T belongs to a new agent session; a new terminal tab is created from the panel's "+".
  newTerminal: [],
  'editor.selectWord': ['alt+up'],
  'editor.redo': ['meta+shift+z'],
  'editor.comment': ['meta+/'],
  'editor.format': ['meta+alt+l'],
  'editor.find': ['meta+f'],
  'editor.expandAll': ['meta+shift+='],
  'editor.collapseAll': ['meta+shift+-'],
  'editor.toggleFold': ['meta+.'],
  'editor.gotoLine': ['meta+l'],
  'editor.duplicate': ['meta+d'],
  'editor.deleteLine': ['meta+backspace'],
  'editor.rollbackLines': ['meta+alt+z'],
  'editor.replace': ['meta+r'],
  'editor.caretsAtLineStarts': ['ctrl+shift+g'],
  'editor.copyPath': ['meta+shift+c'],
  'editor.splitRight': ['meta+='],
  'editor.splitDown': ['meta+-']
}

const JB_KEY: Record<string, string> = {
  back_space: 'backspace', close_bracket: ']', open_bracket: '[', subtract: '-', minus: '-',
  add: '=', equals: '=', slash: '/', back_slash: '\\', comma: ',', period: '.', semicolon: ';',
  enter: 'enter', escape: 'escape', tab: 'tab', space: 'space', left: 'left', right: 'right',
  up: 'up', down: 'down', delete: 'delete', home: 'home', end: 'end'
}
const MOD_ORDER = ['meta', 'ctrl', 'alt', 'shift']

/** Convert a JetBrains keystroke ("shift meta close_bracket") to our format ("meta+shift+]"). */
export function fromJetBrains(stroke: string): string | null {
  const parts = stroke.trim().toLowerCase().split(/\s+/)
  const mods = parts.filter((p) => MOD_ORDER.includes(p)).sort((a, b) => MOD_ORDER.indexOf(a) - MOD_ORDER.indexOf(b))
  const keys = parts.filter((p) => !MOD_ORDER.includes(p))
  if (keys.length !== 1) return null
  let key = keys[0]
  if (key.startsWith('#')) {
    // "#10000a7" = Unicode char U+00A7 (§); other raw keycodes are not portable.
    const m = /^#1([0-9a-f]{6})$/.exec(key)
    if (!m) return null
    key = String.fromCodePoint(parseInt(m[1], 16)).toLowerCase()
  }
  key = JB_KEY[key] ?? key
  return [...mods, key].join('+')
}

/**
 * Parse a IDE keymap XML. Returns overrides for actions we know. An <action> with no
 * shortcuts means "unbound" and yields [].
 */
export function parseJetBrainsKeymap(xml: string): KeymapOverrides {
  const byAction = new Map(ACTIONS.filter((a) => a.jb).map((a) => [a.jb!, a.id]))
  const out: KeymapOverrides = {}
  const actionRe = /<action id="([^"]+)"\s*(\/>|>([\s\S]*?)<\/action>)/g
  let m: RegExpExecArray | null
  while ((m = actionRe.exec(xml))) {
    const ours = byAction.get(m[1])
    if (!ours) continue
    const body = m[3] ?? ''
    const keys: string[] = []
    for (const k of body.matchAll(/<keyboard-shortcut first-keystroke="([^"]+)"(?: second-keystroke="[^"]+")?\s*\/>/g)) {
      const conv = fromJetBrains(k[1])
      if (conv && !keys.includes(conv)) keys.push(conv)
    }
    out[ours] = keys
  }
  return out
}

/** A the IDE "macOS copy" keymap variant bundled as the default override (change it in Settings → Keymap). */
export const BUNDLED_KEYMAP_OVERRIDES: KeymapOverrides = {
  gotoFile: ['meta+shift+n'],
  openFile: ['meta+o'],
  selectInProject: ['meta+§'],
  recentProjects: ['meta+shift+o'],
  toggleTerminal: ['meta+2'],
  back: ['meta+alt+left'],
  forward: ['meta+alt+right'],
  nextTab: ['meta+shift+]'],
  prevTab: ['meta+shift+['],
  nextSplitter: ['meta+]'],
  prevSplitter: ['meta+['],
  'editor.selectWord': ['meta+d'],
  'editor.redo': ['alt+shift+backspace'],
  'editor.rollbackLines': ['meta+shift+z'],
  'editor.duplicate': []
}

/**
 * Layers: the IDE defaults < user's IDE keymap < overrides from Settings.
 * A key claimed by a higher layer is removed from actions of lower layers, like a standard IDE does
 * when you reassign a shortcut.
 */
export function effectiveKeymap(overrides: KeymapOverrides): Record<string, string[]> {
  const result: Record<string, string[]> = { ...DEFAULT_KEYMAP }
  for (const layer of [BUNDLED_KEYMAP_OVERRIDES, overrides]) {
    const claimed = new Set(Object.values(layer).flat())
    for (const id of Object.keys(result)) {
      if (!(id in layer)) result[id] = result[id].filter((k) => !claimed.has(k))
    }
    Object.assign(result, layer)
  }
  return result
}

function nonMac(): boolean {
  return typeof navigator !== 'undefined' && !/mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent || '')
}

/** Normalize a DOM KeyboardEvent to our key format. */
export function eventToKey(e: { metaKey: boolean; ctrlKey: boolean; altKey: boolean; shiftKey: boolean; key: string; code: string }): string {
  const mods: string[] = []
  // Keys are stored in macOS terms: "meta" is the primary modifier, which is Ctrl elsewhere.
  if (nonMac()) {
    if (e.ctrlKey) mods.push('meta')
  } else {
    if (e.metaKey) mods.push('meta')
    if (e.ctrlKey) mods.push('ctrl')
  }
  if (e.altKey) mods.push('alt')
  if (e.shiftKey) mods.push('shift')
  let key: string
  // Use the physical code so alt/shift-modified characters stay stable.
  if (/^Key[A-Z]$/.test(e.code)) key = e.code.slice(3).toLowerCase()
  else if (/^Digit\d$/.test(e.code)) key = e.code.slice(5)
  else if (e.key === '§' || e.key === '±') key = '§'
  else {
    const codeMap: Record<string, string> = {
      BracketLeft: '[', BracketRight: ']', Minus: '-', Equal: '=', Slash: '/', Backslash: '\\',
      Comma: ',', Period: '.', Semicolon: ';', Backspace: 'backspace', Enter: 'enter', Escape: 'escape',
      Tab: 'tab', Space: 'space', ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down',
      Delete: 'delete', Home: 'home', End: 'end', IntlBackslash: '§', Backquote: '`'
    }
    key = codeMap[e.code] ?? e.key.toLowerCase()
  }
  return [...mods, key].join('+')
}

/** Human-readable label like ⇧⌘N. */
export function prettyKey(k: string): string {
  if (k === 'shift shift') return '⇧⇧'
  if (nonMac()) {
    const w: Record<string, string> = { meta: 'Ctrl', ctrl: 'Ctrl', alt: 'Alt', shift: 'Shift', backspace: 'Backspace', enter: 'Enter', left: '←', right: '→', up: '↑', down: '↓', escape: 'Esc' }
    return k.split('+').map((p) => w[p] ?? p.toUpperCase()).join('+')
  }
  const sym: Record<string, string> = { meta: '⌘', ctrl: '⌃', alt: '⌥', shift: '⇧', backspace: '⌫', enter: '⏎', left: '←', right: '→', up: '↑', down: '↓', escape: '⎋' }
  return k.split('+').map((p) => sym[p] ?? p.toUpperCase()).join('')
}

/**
 * Effective mode hotkeys: a custom one wins; otherwise modes shown as buttons on the panel get
 * ⌃1…⌃9 in list order, skipping keys taken by custom ones. Hidden modes get none by default.
 */
export function withOrderHotkeys<T extends { hotkey?: string; customHotkey?: string; pinned?: boolean }>(modes: T[]): T[] {
  const taken = new Set(modes.map((m) => m.customHotkey).filter(Boolean))
  let n = 1
  return modes.map((m) => {
    if (m.customHotkey) return { ...m, hotkey: m.customHotkey }
    if (!m.pinned) return { ...m, hotkey: undefined }
    while (n <= 9 && taken.has(`ctrl+${n}`)) n++
    return { ...m, hotkey: n <= 9 ? `ctrl+${n++}` : undefined }
  })
}
