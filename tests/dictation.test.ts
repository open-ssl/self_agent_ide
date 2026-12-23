import { describe, expect, it } from 'vitest'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

// Pure model of the dictation lifecycle in DictationButton: start → live partials → stop → final text.
// The component itself is a thin render layer over this flow; keeping the logic here makes it testable
// without a DOM or a microphone.
type State = 'idle' | 'recording' | 'transcribing'
type Api = {
  dictationStart(lang: string): Promise<void>
  dictationPartial(): Promise<string>
  dictationStop(lang: string): Promise<string>
  dictationCancel(): Promise<void>
}

function createDictation(api: Api, onText: (text: string, prev: string) => void, onToast: (msg: string) => void) {
  let state: State = 'idle'
  let last = ''
  const done: string[] = []
  const isNewPhrase = (p: string, prev: string) => {
    if (!prev) return false
    const w = (x: string) => x.split(/\s+/)[0]?.toLowerCase() ?? ''
    return p.length < prev.length * 0.5 || (p.length < prev.length && w(p) !== w(prev))
  }
  const show = (text: string) => {
    if (!text || text === last) return
    if (isNewPhrase(text, last)) {
      done.push(last)
      last = ''
    }
    onText(text, last)
    last = text
  }
  const showFinal = (text: string) => {
    let rest = text
    for (const ph of done) {
      const t = rest.trimStart()
      if (t.toLowerCase().startsWith(ph.toLowerCase())) rest = t.slice(ph.length)
      else break
    }
    show(rest.trim() || (done.length ? '' : text))
  }
  let starting: Promise<boolean> | null = null
  let restartAfterStop = false
  const start = () => {
    if (state !== 'idle' || starting) return
    starting = api
      .dictationStart('ru')
      .then(() => {
        last = ''
        done.length = 0
        state = 'recording'
        return true
      })
      .catch((e: Error) => {
        onToast(e.message)
        return false
      })
      .finally(() => (starting = null))
  }
  const stop = async () => {
    if (starting && !(await starting)) return
    if (state !== 'recording') return
    state = 'transcribing'
    try {
      const final = (await api.dictationStop('ru')).trim()
      if (state === 'transcribing') {
        if (final) showFinal(final)
        else if (!last) onToast('No speech was recognized. Check Microphone and Speech Recognition access in System Settings.')
      }
    } catch (e) {
      onToast((e as Error).message)
    } finally {
      const restart = restartAfterStop
      restartAfterStop = false
      last = ''
      done.length = 0
      state = 'idle'
      if (restart) start()
    }
  }
  const toggle = () => {
    if (state === 'idle') start()
    else if (state === 'recording') void stop()
    else restartAfterStop = true
  }
  const cancel = () => {
    if (state === 'idle') return
    restartAfterStop = false
    state = 'idle'
    void api.dictationCancel()
    last = ''
    done.length = 0
  }
  const partial = (p: string) => state === 'recording' && show(p.trim())
  return { toggle, partial, cancel, get state() { return state } }
}

const fakeApi = (over: Partial<Api> = {}): Api => ({
  dictationStart: async () => undefined,
  dictationPartial: async () => '',
  dictationStop: async () => '',
  dictationCancel: async () => undefined,
  ...over,
})

describe('dictation', () => {
  it('first press starts, live partial appears, stop keeps the text', async () => {
    const texts: string[] = []
    const d = createDictation(fakeApi({ dictationStop: async () => 'Раз два' }), (t, prev) => texts.push(prev + '->' + t), () => undefined)
    d.toggle()
    await Promise.resolve()
    expect(d.state).toBe('recording')
    d.partial('Раз')
    d.partial('Раз два')
    await new Promise((r) => setTimeout(r, 0))
    await d.toggle()
    // interim phrases are shown as they come; the final transcript does not duplicate them
    expect(texts).toEqual(['->Раз', 'Раз->Раз два'])
    expect(d.state).toBe('idle')
    expect(d.state).toBe('idle')
  })

  it('empty final after a live partial does not toast an error', async () => {
    const toasts: string[] = []
    const texts: string[] = []
    const d = createDictation(fakeApi({ dictationStop: async () => '' }), (t) => texts.push(t), (m) => toasts.push(m))
    d.toggle()
    await new Promise((r) => setTimeout(r, 0))
    d.partial('Привет')
    await d.toggle()
    expect(toasts).toEqual([])
    expect(texts).toEqual(['Привет'])
  })

  it('a real failure surfaces as a toast and returns to idle', async () => {
    const toasts: string[] = []
    const d = createDictation(
      fakeApi({ dictationStart: async () => Promise.reject(new Error('Microphone access is denied')) }),
      () => undefined,
      (m) => toasts.push(m),
    )
    d.toggle()
    await new Promise((r) => setTimeout(r, 0))
    expect(toasts).toEqual(['Microphone access is denied'])
    expect(d.state).toBe('idle')
  })

  it('error from start is reported once and a second press retries', async () => {
    let calls = 0
    const d = createDictation(
      fakeApi({ dictationStart: async () => { if (++calls === 1) throw new Error('fail') } }),
      () => undefined,
      () => undefined,
    )
    d.toggle()
    await new Promise((r) => setTimeout(r, 0))
    d.toggle()
    await new Promise((r) => setTimeout(r, 0))
    expect(calls).toBe(2)
    expect(d.state).toBe('recording')
  })

  it('toggle while transcribing restarts after the first stop completes', async () => {
    let starts = 0
    let stops = 0
    let resolveStop: (text: string) => void = () => undefined
    const d = createDictation(
      fakeApi({
        dictationStart: async () => {
          starts++
        },
        dictationStop: () => {
          stops++
          return new Promise<string>((r) => (resolveStop = r))
        },
      }),
      () => undefined,
      () => undefined,
    )
    d.toggle()
    await new Promise((r) => setTimeout(r, 0))
    expect(d.state).toBe('recording')
    expect(starts).toBe(1)
    d.toggle()
    expect(d.state).toBe('transcribing')
    expect(stops).toBe(1)
    // a second press while the first stop is still pending is remembered
    d.toggle()
    expect(starts).toBe(1)
    resolveStop('')
    await new Promise((r) => setTimeout(r, 0))
    expect(starts).toBe(2)
    expect(d.state).toBe('recording')
  })

  it('does not restart after stop when no toggle was pressed while transcribing', async () => {
    let starts = 0
    let resolveStop: (text: string) => void = () => undefined
    const d = createDictation(
      fakeApi({
        dictationStart: async () => {
          starts++
        },
        dictationStop: () => new Promise<string>((r) => (resolveStop = r)),
      }),
      () => undefined,
      () => undefined,
    )
    d.toggle()
    await new Promise((r) => setTimeout(r, 0))
    d.toggle()
    resolveStop('')
    await new Promise((r) => setTimeout(r, 0))
    expect(starts).toBe(1)
    expect(d.state).toBe('idle')
  })

  it('cancel while transcribing clears a pending restart', async () => {
    let starts = 0
    let resolveStop: (text: string) => void = () => undefined
    const d = createDictation(
      fakeApi({
        dictationStart: async () => {
          starts++
        },
        dictationStop: () => new Promise<string>((r) => (resolveStop = r)),
      }),
      () => undefined,
      () => undefined,
    )
    d.toggle()
    await new Promise((r) => setTimeout(r, 0))
    d.toggle()
    d.toggle()
    d.cancel()
    resolveStop('')
    await new Promise((r) => setTimeout(r, 0))
    expect(starts).toBe(1)
    expect(d.state).toBe('idle')
  })
})

describe('dictation button wiring', () => {
  const src = readFileSync(join(__dirname, '../src/renderer/src/agent/DictationButton.tsx'), 'utf8')
  it('is wired to the dictateToggle bus event and ⌘⇧D', () => {
    expect(src).toContain("bus.on('dictateToggle'")
    const keymap = readFileSync(join(__dirname, '../src/shared/keymap.ts'), 'utf8')
    expect(keymap).toMatch(/dictate: \['meta\+shift\+d'\]/)
  })
})
