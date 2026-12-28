import { createElement } from 'react'
import { renderToString } from 'react-dom/server'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { queryDictationAvailable, useDictationAvailable } from './dictationGate'

function Probe() {
  return useDictationAvailable() ? createElement('button') : null
}

afterEach(() => vi.unstubAllGlobals())

describe('dictation gate', () => {
  it('renders nothing before/without availability', () => {
    expect(renderToString(createElement(Probe))).toBe('')
  })
  it('is false when the API method is absent', async () => {
    vi.stubGlobal('window', { api: {} })
    expect(await queryDictationAvailable()).toBe(false)
  })
  it('is false when the backend says no, true when yes', async () => {
    vi.stubGlobal('window', { api: { dictationAvailable: async () => false } })
    expect(await queryDictationAvailable()).toBe(false)
    vi.stubGlobal('window', { api: { dictationAvailable: async () => true } })
    expect(await queryDictationAvailable()).toBe(true)
  })
})
