import { describe, expect, it, vi } from 'vitest'

async function load(platform: string) {
  vi.resetModules()
  vi.stubGlobal('navigator', { platform, userAgent: platform })
  return import('./platform')
}

describe('modKey', () => {
  it('uses metaKey on mac', async () => {
    const p = await load('MacIntel')
    expect(p.isMac).toBe(true)
    expect(p.modKey({ metaKey: true, ctrlKey: false })).toBe(true)
    expect(p.modKey({ metaKey: false, ctrlKey: true })).toBe(false)
  })
  it('uses ctrlKey on Windows', async () => {
    const p = await load('Win32')
    expect(p.isWindows).toBe(true)
    expect(p.modKey({ metaKey: false, ctrlKey: true })).toBe(true)
    expect(p.modKey({ metaKey: true, ctrlKey: false })).toBe(false)
  })
})
