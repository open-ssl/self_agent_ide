import * as React from 'react'
import type { CompletionKind } from '@shared/types'
import { api, cn } from '@/lib/utils'
import { useApp } from '@/store/app'

export interface GhostOptions {
  /** What kind of text this field holds (affects the prompt). */
  kind?: CompletionKind
  /** Which settings toggle controls this field. */
  scope?: 'agent' | 'forms'
  /** Turn suggestions off temporarily (e.g. while a popup menu owns Tab). */
  ghostDisabled?: boolean
  /** Extra context prepended to the text sent to the model (not shown). */
  ghostContext?: string
  wrapperClassName?: string
}

type Props = React.TextareaHTMLAttributes<HTMLTextAreaElement> & GhostOptions

const MIRROR_PROPS = [
  'boxSizing', 'fontFamily', 'fontSize', 'fontWeight', 'fontStyle', 'letterSpacing', 'lineHeight', 'textTransform', 'textIndent',
  'wordSpacing', 'tabSize', 'paddingTop', 'paddingRight', 'paddingBottom', 'paddingLeft', 'borderTopWidth', 'borderRightWidth',
  'borderBottomWidth', 'borderLeftWidth', 'direction'
] as const

let seq = 0
const nextId = () => `ghost-${Date.now().toString(36)}-${++seq}`

/** Caret is at the end of a line (or text) and nothing is selected. */
function caretAtLineEnd(el: HTMLTextAreaElement): boolean {
  const { selectionStart: s, selectionEnd: e, value } = el
  return s === e && (s === value.length || value[s] === '\n')
}

/**
 * Textarea with Cursor-style inline AI suggestions: after a short pause a grey continuation
 * appears at the caret. Tab accepts, ⌥→ accepts a word, Esc / typing / moving the caret dismisses.
 */
export const GhostTextarea = React.forwardRef<HTMLTextAreaElement, Props>(function GhostTextarea(
  { kind = 'prose', scope = 'forms', ghostDisabled, ghostContext, wrapperClassName, onKeyDown, onChange, onSelect, onBlur, onScroll, ...props },
  fwd
) {
  const cfg = useApp((s) => s.settings?.autocomplete)
  const enabled = !ghostDisabled && !props.disabled && !props.readOnly && !!cfg?.enabled && !!cfg[scope]
  const ref = React.useRef<HTMLTextAreaElement | null>(null)
  const mirror = React.useRef<HTMLDivElement | null>(null)
  const [ghost, setGhost] = React.useState<{ text: string; value: string; caret: number } | null>(null)
  const timer = React.useRef<ReturnType<typeof setTimeout> | null>(null)
  const pending = React.useRef<string | null>(null)

  const setRef = (el: HTMLTextAreaElement | null) => {
    ref.current = el
    if (typeof fwd === 'function') fwd(el)
    else if (fwd) fwd.current = el
  }

  const cancel = React.useCallback(() => {
    if (timer.current) clearTimeout(timer.current)
    timer.current = null
    if (pending.current) void api.ai.cancel(pending.current).catch(() => {})
    pending.current = null
  }, [])

  const schedule = React.useCallback(() => {
    cancel()
    const el = ref.current
    if (!enabled || !el || !caretAtLineEnd(el)) return
    const value = el.value
    const caret = el.selectionStart
    if (value.slice(0, caret).trim().length < 3) return
    timer.current = setTimeout(async () => {
      timer.current = null
      const cur = ref.current
      if (!cur || cur.value !== value || cur.selectionStart !== caret || document.activeElement !== cur) return
      const requestId = nextId()
      pending.current = requestId
      const before = (ghostContext ? ghostContext + '\n\n' : '') + value.slice(0, caret)
      const r = await api.ai.complete({ kind, before, after: value.slice(caret), requestId }).catch(() => null)
      if (pending.current !== requestId) return
      pending.current = null
      const now = ref.current
      if (!r?.text || !now || now.value !== value || now.selectionStart !== caret || now.selectionEnd !== caret) return
      setGhost({ text: r.text, value, caret })
    }, 120)
  }, [cancel, enabled, kind, ghostContext])

  React.useEffect(() => () => cancel(), [cancel])
  React.useEffect(() => {
    if (!enabled) {
      cancel()
      setGhost(null)
    }
  }, [enabled, cancel])

  // Drop the ghost if the controlled value changed from outside (history, slash menu, reset).
  React.useEffect(() => {
    if (ghost && props.value !== undefined && props.value !== ghost.value) setGhost(null)
  }, [props.value, ghost])

  const accept = (all: boolean) => {
    const el = ref.current
    if (!el || !ghost) return
    const piece = all ? ghost.text : (/^\s*\S+/.exec(ghost.text)?.[0] ?? ghost.text)
    const rest = ghost.text.slice(piece.length)
    el.focus()
    // execCommand keeps native undo and fires a real input event (React onChange).
    if (!document.execCommand('insertText', false, piece)) {
      el.setRangeText(piece, el.selectionStart, el.selectionEnd, 'end')
      el.dispatchEvent(new Event('input', { bubbles: true }))
    }
    setGhost(rest.trim() ? { text: rest, value: el.value, caret: el.selectionStart } : null)
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (ghost && !e.nativeEvent.isComposing) {
      if (e.key === 'Tab' && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) {
        e.preventDefault()
        accept(true)
        return
      }
      if (e.key === 'ArrowRight' && e.altKey && !e.metaKey && !e.ctrlKey) {
        e.preventDefault()
        accept(false)
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        setGhost(null)
        return
      }
      if (!['Shift', 'Alt', 'Meta', 'Control'].includes(e.key)) setGhost(null)
    }
    onKeyDown?.(e)
  }

  const handleChange = (e: React.ChangeEvent<HTMLTextAreaElement>) => {
    const el = e.target
    // Typed exactly what the ghost suggested: keep the rest of it.
    if (ghost && el.selectionStart === el.selectionEnd) {
      const typed = el.value.slice(ghost.caret, el.selectionStart)
      const same = el.value.slice(0, ghost.caret) === ghost.value.slice(0, ghost.caret) && el.value.slice(el.selectionStart) === ghost.value.slice(ghost.caret)
      if (same && typed && ghost.text.startsWith(typed) && ghost.text.length > typed.length) {
        setGhost({ text: ghost.text.slice(typed.length), value: el.value, caret: el.selectionStart })
        onChange?.(e)
        return
      }
    }
    setGhost(null)
    onChange?.(e)
    schedule()
  }

  const handleSelect = (e: React.SyntheticEvent<HTMLTextAreaElement>) => {
    const el = e.currentTarget
    if (ghost && (el.selectionStart !== ghost.caret || el.selectionEnd !== ghost.caret || el.value !== ghost.value)) setGhost(null)
    if (timer.current && (el.selectionStart !== el.selectionEnd || !caretAtLineEnd(el))) cancel()
    onSelect?.(e)
  }

  // Sync mirror geometry/typography with the textarea each time a ghost shows.
  React.useLayoutEffect(() => {
    const el = ref.current
    const m = mirror.current
    if (!ghost || !el || !m) return
    const cs = getComputedStyle(el)
    for (const p of MIRROR_PROPS) (m.style as unknown as Record<string, string>)[p] = cs[p] as string
    m.style.borderColor = 'transparent'
    m.style.borderStyle = 'solid'
    m.style.top = `${el.offsetTop}px`
    m.style.left = `${el.offsetLeft}px`
    m.style.width = `${el.offsetWidth}px`
    m.style.height = `${el.offsetHeight}px`
    // Account for a vertical scrollbar in the textarea.
    const sb = el.offsetWidth - el.clientWidth - parseFloat(cs.borderLeftWidth) - parseFloat(cs.borderRightWidth)
    if (sb > 0) m.style.paddingRight = `${parseFloat(cs.paddingRight) + sb}px`
    m.scrollTop = el.scrollTop
  }, [ghost])

  return (
    <div className={cn('relative', wrapperClassName)}>
      <textarea
        ref={setRef}
        {...props}
        onKeyDown={handleKeyDown}
        onChange={handleChange}
        onSelect={handleSelect}
        onBlur={(e) => {
          cancel()
          setGhost(null)
          onBlur?.(e)
        }}
        onScroll={(e) => {
          if (mirror.current) mirror.current.scrollTop = e.currentTarget.scrollTop
          onScroll?.(e)
        }}
      />
      {ghost && (
        <div
          ref={mirror}
          aria-hidden
          className="pointer-events-none absolute overflow-hidden whitespace-pre-wrap break-words"
          style={{ overflowWrap: 'break-word' }}
        >
          <span style={{ color: 'transparent' }}>{ghost.value.slice(0, ghost.caret)}</span>
          <span className="text-muted-foreground/60">{ghost.text}</span>
          <span style={{ color: 'transparent' }}>{ghost.value.slice(ghost.caret)}</span>
        </div>
      )}
    </div>
  )
})
