import { useEffect, useRef, useState } from 'react'
import { isMac } from '@/lib/platform'
import { Loader2, Mic } from 'lucide-react'
import { api, cn, errMsg } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'

/** A press shorter than this is a click: recording stays on until the next click. */
const CLICK_MS = 350

/**
 * Dictation like the Claude Code extension: the text appears in the input while you speak.
 * Click to start and click again to stop, or hold to talk and release to stop. The IDE records
 * and transcribes itself (Apple Speech), so there are no macOS dictation sounds. ⌘⇧D toggles.
 */
export function DictationButton({ spaceId, onText, cancelRef, flushRef, onIdle }: { spaceId: string; onText(text: string, prev: string): void; cancelRef?: { current: (() => void) | null }; flushRef?: { current: (() => boolean) | null }; onIdle?: () => void }) {
  const [state, setState] = useState<'idle' | 'recording' | 'transcribing'>('idle')
  const toast = useApp((s) => s.toast)
  // Refs, not state: the composer re-renders constantly while an agent works, and the live
  // transcript must not depend on those renders.
  const stateRef = useRef(state)
  const setStatus = (next: typeof state) => {
    stateRef.current = next
    setState(next)
  }
  const last = useRef('')
  const onTextRef = useRef(onText)
  onTextRef.current = onText
  const holdTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const holdFired = useRef(false)
  const suppressClick = useRef(false)
  const removeUp = useRef<(() => void) | null>(null)
  const starting = useRef<Promise<boolean> | null>(null)
  const restartAfterStop = useRef(false)
  const lang = () => (useApp.getState().settings as { language?: string } | null)?.language ?? ''

  // Phrases already finalized in the input (in order); `last` is the current interim phrase.
  const done = useRef<string[]>([])

  /** The recognizer starts over after a pause: the new partial no longer continues the previous one. */
  const isNewPhrase = (p: string, prev: string) => {
    if (!prev) return false
    const w = (x: string) => x.split(/\s+/)[0]?.toLowerCase() ?? ''
    return p.length < prev.length * 0.5 || (p.length < prev.length && w(p) !== w(prev))
  }

  const show = (text: string) => {
    if (!text || text === last.current) return
    if (isNewPhrase(text, last.current)) {
      // The previous phrase is final: keep it, the new one goes after it.
      done.current.push(last.current)
      last.current = ''
    }
    onTextRef.current(text, last.current)
    last.current = text
  }

  /** The final transcript may repeat earlier phrases: only the part after them replaces the interim one. */
  const showFinal = (text: string) => {
    let rest = text
    for (const ph of done.current) {
      const t = rest.trimStart()
      if (t.toLowerCase().startsWith(ph.toLowerCase())) rest = t.slice(ph.length)
      else break
    }
    show(rest.trim() || (done.current.length ? '' : text))
  }

  const cancel = () => {
    if (stateRef.current === 'idle') return
    restartAfterStop.current = false
    setStatus('idle')
    void api.app.dictationCancel().catch(() => undefined)
    last.current = ''
    done.current = []
  }
  if (cancelRef) cancelRef.current = state !== 'idle' ? cancel : null
  // Send while recording: finish the transcript first (its text lands in the input), then the caller sends.
  if (flushRef) {
    flushRef.current = () => {
      if (stateRef.current !== 'recording') return false
      void stop()
      return true
    }
  }

  const start = () => {
    if (stateRef.current !== 'idle' || starting.current) return
    starting.current = api.app
      .dictationStart(lang())
      .then(() => {
        last.current = ''
        done.current = []
        setStatus('recording')
        return true
      })
      .catch((e) => {
        toast(errMsg(e), 'error')
        return false
      })
      .finally(() => (starting.current = null))
  }

  const stop = async () => {
    // A release during start-up stops right after the microphone opens.
    if (starting.current && !(await starting.current)) return
    if (stateRef.current !== 'recording') return
    setStatus('transcribing')
    try {
      const final = (await api.app.dictationStop(lang())).trim()
      // Typing during transcription cancelled dictation: the final text is not inserted then.
      if ((stateRef.current as string) === 'transcribing') {
        if (final) showFinal(final)
        // The transcript may already be finalized in the input by the live partial results.
        else if (!last.current) toast('No speech was recognized. Check Microphone and Speech Recognition access in System Settings.', 'error')
      }
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      const restart = restartAfterStop.current
      restartAfterStop.current = false
      last.current = ''
      done.current = []
      setStatus('idle')
      onIdle?.()
      if (restart) start()
    }
  }

  const toggle = () => {
    if (stateRef.current === 'idle') start()
    else if (stateRef.current === 'recording') void stop()
    else restartAfterStop.current = true
  }

  // Live transcript: one poll loop per recording, independent of the composer's renders.
  useEffect(() => {
    if (state !== 'recording') return
    let alive = true
    const tick = () => {
      if (!alive) return
      api.app
        .dictationPartial()
        .then((p) => alive && stateRef.current === 'recording' && show(p.trim()))
        .catch(() => undefined)
        .finally(() => alive && setTimeout(tick, 200))
    }
    tick()
    return () => {
      alive = false
    }
  }, [state]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => bus.on('dictateToggle', (p) => p.spaceId === spaceId && toggle()))
  // Leaving the composer (chat switch, unmount) must not leave the microphone on.
  useEffect(() => () => void api.app.dictationCancel().catch(() => undefined), [])

  const clearHold = () => {
    if (holdTimer.current !== null) {
      clearTimeout(holdTimer.current)
      holdTimer.current = null
    }
    removeUp.current?.()
    removeUp.current = null
  }
  useEffect(
    () => () => {
      clearHold()
    },
    [], // eslint-disable-line react-hooks/exhaustive-deps
  )

  return (
    <button
      type="button"
      title={state === 'recording' ? `Stop recording (${isMac ? '⌘⇧D' : 'Ctrl+Shift+D'})` : state === 'transcribing' ? 'Transcribing…' : `Dictate: click, or hold to talk (${isMac ? '⌘⇧D' : 'Ctrl+Shift+D'})`}
      onClick={() => {
        if (suppressClick.current) {
          suppressClick.current = false
          return
        }
        toggle()
      }}
      onMouseDown={(e) => {
        e.preventDefault() // keep the caret in the input
        clearHold()
        holdFired.current = false
        suppressClick.current = false
        // Hold to talk: releasing anywhere (not only over the button) ends a long press.
        const up = () => {
          clearHold()
          if (holdFired.current) {
            holdFired.current = false
            suppressClick.current = true
            void stop()
          }
        }
        removeUp.current = () => window.removeEventListener('mouseup', up)
        window.addEventListener('mouseup', up)
        holdTimer.current = setTimeout(() => {
          holdTimer.current = null
          holdFired.current = true
          if (stateRef.current === 'idle') start()
        }, CLICK_MS)
      }}
      className={cn(
        'flex h-7 w-7 items-center justify-center rounded-md transition-colors',
        state === 'recording' ? 'bg-green-500 text-white' : 'text-muted-foreground hover:bg-accent hover:text-foreground'
      )}
    >
      {state === 'transcribing' ? <Loader2 className="h-4 w-4 animate-spin" /> : <Mic className="h-4 w-4" />}
    </button>
  )
}
