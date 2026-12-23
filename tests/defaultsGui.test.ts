import { describe, expect, it } from 'vitest'
import { DEFAULT_MODES } from '../src/shared/defaults'

describe('DEFAULT_MODES', () => {
  it('ships one GUI mode, led by the gui agent (DeskDive)', () => {
    const gui = DEFAULT_MODES.filter((m) => m.id === 'gui' || m.gui === true)
    expect(gui.map((m) => m.id)).toEqual(['gui'])
    expect(gui[0]).toMatchObject({ gui: true, supervisor: false, safeGuard: false, guiView: 'background', pipeline: { execution: { agent: 'gui' } } })
  })

  it('keeps all defined hotkeys unique', () => {
    const hotkeys = DEFAULT_MODES.map((m) => m.hotkey).filter((h): h is string => Boolean(h))
    expect(new Set(hotkeys).size).toBe(hotkeys.length)
  })

  it('keeps all mode ids unique', () => {
    const ids = DEFAULT_MODES.map((m) => m.id)
    expect(new Set(ids).size).toBe(ids.length)
  })
})
