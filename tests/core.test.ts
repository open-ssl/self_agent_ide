import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { applyAliases, parseAliases } from '../src/shared/aliasParser'
import { buildPrompt, parseSlash } from '../src/shared/prompt'
import { DEFAULT_BASH_ALLOWLIST, DEFAULT_MODES, resolveModeModels } from '../src/shared/defaults'
import { effectiveKeymap, fromJetBrains, parseJetBrainsKeymap } from '../src/shared/keymap'

// Built-in modes use the global default models (opus / haiku) like the app does.
const mode = (id: string) => resolveModeModels(DEFAULT_MODES.find((m) => m.id === id)!, { heavyModel: 'opus', smallModel: 'haiku' })




describe('aliases', () => {
  const rc = `export PATH=/x\n# comment\nalias ll='ls -la'\nalias gs="git status" gp=git\\ push\nalias -g G='| grep'\nfoo() { echo; }\n`
  it('parses', () => {
    const a = parseAliases(rc)
    expect(a.map((x) => [x.name, x.value])).toEqual([['ll', 'ls -la'], ['gs', 'git status'], ['gp', 'git push'], ['G', '| grep']])
  })
  it('rewrites only alias lines, appends new, removes deleted', () => {
    const out = applyAliases(rc, [{ name: 'll', value: 'ls -lah' }, { name: 'gs', value: 'git status' }, { name: 'k', value: "kubectl 'x'" }])
    expect(out).toContain('export PATH=/x')
    expect(out).toContain('foo() { echo; }')
    expect(out).toContain("alias ll='ls -lah'")
    expect(out).not.toContain('gp=')
    expect(parseAliases(out).find((a) => a.name === 'k')?.value).toBe("kubectl 'x'")
  })
  it('rejects bad names', () => {
    expect(() => applyAliases('', [{ name: 'a b', value: 'x' }])).toThrow()
  })
})

describe('prompt', () => {
  it('wraps with prefix/suffix, skipping empty parts', () => {
    expect(buildPrompt('fix bug', { prefix: '', suffix: 'be brief' }, undefined, {})).toBe('fix bug\n\nbe brief')
    expect(buildPrompt('x', { prefix: 'P', suffix: 'S' }, { prefix: 'file {{file}}', suffix: '' }, { file: 'a.ts' })).toBe('P\n\nfile a.ts\n\nx\n\nS')
  })
  it('parses slash commands', () => {
    expect(parseSlash('/review please')).toEqual({ name: 'review', rest: 'please' })
    expect(parseSlash('no slash')).toBeNull()
  })
})

describe('keymap', () => {
  it('converts JetBrains strokes', () => {
    expect(fromJetBrains('shift meta close_bracket')).toBe('meta+shift+]')
    expect(fromJetBrains('shift alt back_space')).toBe('alt+shift+backspace')
    expect(fromJetBrains('meta #10000a7')).toBe('meta+§')
    expect(fromJetBrains('meta #1234')).toBeNull()
  })
  it('parses user keymap XML', () => {
    const xml = `<keymap><action id="GotoFile"><keyboard-shortcut first-keystroke="shift meta n" /></action><action id="EditorDuplicate" /></keymap>`
    expect(parseJetBrainsKeymap(xml)).toEqual({ gotoFile: ['meta+shift+n'], 'editor.duplicate': [] })
  })
  it('higher layer steals a key from lower layer', () => {
    const km = effectiveKeymap({})
    // User keymap moves Go to File to ⌘⇧N; ⇧⌘O is taken by Recent Projects.
    expect(km.gotoFile).toEqual(['meta+shift+n'])
    expect(km.recentProjects).toEqual(['meta+shift+o'])
    expect(km.toggleTerminal).toEqual(['meta+2'])
    // ⌘E is Recent Files (VCS message history uses it only inside the commit dialog).
    expect(km.recentFiles).toEqual(['meta+e'])
    expect(km.vcsHistory).not.toContain('meta+e')
    expect(km['editor.replace']).toEqual(['meta+r'])
  })
})


describe('aliases with unusable names', () => {
  const rc = 'alias ll="ls -la"\nalias "docker compose"="docker-compose"\nexport X=1\n'
  it('parses quoted names as read-only', () => {
    const a = parseAliases(rc)
    expect(a.find((x) => x.name === 'docker compose')?.readonly).toBe(true)
    expect(a.find((x) => x.name === 'll')?.readonly).toBeUndefined()
  })
  it('keeps read-only lines untouched on save', () => {
    const out = applyAliases(rc, [{ name: 'll', value: 'ls -lah' }])
    expect(out).toContain('alias "docker compose"="docker-compose"')
    expect(out).toContain("alias ll='ls -lah'")
    expect(out).toContain('export X=1')
  })
})

describe('mode hotkeys', () => {
  it('only modes shown on the panel get ⌃N, in list order; custom keys win and are skipped', async () => {
    const { withOrderHotkeys } = await import('../src/shared/keymap')
    const r = withOrderHotkeys([
      { id: 'a', pinned: false },
      { id: 'b', pinned: true },
      { id: 'c', pinned: true, customHotkey: 'ctrl+1' },
      { id: 'd', pinned: true }
    ] as { id: string; pinned: boolean; customHotkey?: string; hotkey?: string }[])
    expect(r.map((m) => m.hotkey)).toEqual([undefined, 'ctrl+2', 'ctrl+1', 'ctrl+3'])
  })
})
