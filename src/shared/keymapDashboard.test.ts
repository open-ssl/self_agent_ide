import { describe, expect, it } from 'vitest'
import { ACTIONS, DEFAULT_KEYMAP, effectiveKeymap } from './keymap'

describe('dashboard hotkey', () => {
  it('binds meta+5 to agentsDashboard and meta+4 to agentsHub', () => {
    expect(DEFAULT_KEYMAP.agentsDashboard).toEqual(['meta+5'])
    expect(DEFAULT_KEYMAP.agentsHub).toEqual(['meta+4'])
    expect(ACTIONS.some((a) => a.id === 'agentsDashboard')).toBe(true)
  })

  it('gives meta+4 and meta+5 to exactly one action each', () => {
    const km = effectiveKeymap({})
    for (const key of ['meta+4', 'meta+5']) {
      const owners = Object.entries(km).filter(([, keys]) => keys.includes(key)).map(([id]) => id)
      expect(owners, key).toHaveLength(1)
    }
    expect(Object.entries(km).find(([, k]) => k.includes('meta+5'))?.[0]).toBe('agentsDashboard')
  })
})
