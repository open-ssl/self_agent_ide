import { describe, expect, it } from 'vitest'
import { normalizeIntegration } from './integrations'

describe('normalizeIntegration', () => {
  it('turns null triggers and lists from the backend into empty ones (Integrations tab crash)', () => {
    const raw = { id: 'x', triggers: { keywords: null, urls: null, files: null }, server: null, tools: null } as never
    const i = normalizeIntegration(raw)
    expect(() => i.triggers.keywords.join(', ') + i.triggers.urls.join('') + i.triggers.files.join('') + (i.tools ?? []).join('')).not.toThrow()
    expect(i.server).toEqual({})
  })

  it('survives a missing triggers object', () => {
    expect(normalizeIntegration({ id: 'y' }).triggers).toEqual({ keywords: [], urls: [], files: [] })
  })
})
