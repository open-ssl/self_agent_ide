import { useCallback, useEffect, useRef, useState, type RefObject } from 'react'
import { ChevronDown, ChevronUp, X } from 'lucide-react'
import { Input } from '@/components/ui/input'
import { modKey } from '@/lib/platform'

type Highlights = { set(name: string, h: unknown): void; delete(name: string): void }
type HighlightCtor = new (...ranges: Range[]) => unknown

const cssHighlights = (): { reg: Highlights; Ctor: HighlightCtor } | null => {
  const reg = (globalThis.CSS as unknown as { highlights?: Highlights } | undefined)?.highlights
  const Ctor = (globalThis as unknown as { Highlight?: HighlightCtor }).Highlight
  return reg && Ctor ? { reg, Ctor } : null
}

/** Case-insensitive matches of q in the text nodes under root (a match does not span nodes). */
export function findRanges(root: Node, q: string): Range[] {
  const needle = q.toLowerCase()
  if (!needle) return []
  const out: Range[] = []
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const text = (n.nodeValue ?? '').toLowerCase()
    for (let i = text.indexOf(needle); i >= 0; i = text.indexOf(needle, i + needle.length)) {
      const r = document.createRange()
      r.setStart(n, i)
      r.setEnd(n, i + needle.length)
      out.push(r)
    }
  }
  return out
}

/**
 * ⌘F inside a rendered (non-Monaco) view: opens a find bar over `target`, highlights the matches
 * and steps through them (Enter / ⇧Enter), Esc closes. `scope` is where ⌘F is listened for.
 */
export function FindBar({ scope, target }: { scope: RefObject<HTMLElement>; target: RefObject<HTMLElement> }) {
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState('')
  const [idx, setIdx] = useState(0)
  const [count, setCount] = useState(0)
  const ranges = useRef<Range[]>([])
  const input = useRef<HTMLInputElement>(null)

  const clear = () => {
    const h = cssHighlights()
    h?.reg.delete('find-match')
    h?.reg.delete('find-current')
  }

  const show = useCallback((i: number) => {
    const rs = ranges.current
    const h = cssHighlights()
    if (!rs.length) {
      clear()
      return
    }
    const cur = rs[((i % rs.length) + rs.length) % rs.length]
    if (h) {
      h.reg.set('find-match', new h.Ctor(...rs))
      h.reg.set('find-current', new h.Ctor(cur))
    }
    const el = cur.startContainer.parentElement
    el?.scrollIntoView({ block: 'center' })
  }, [])

  const search = useCallback(
    (text: string) => {
      ranges.current = target.current ? findRanges(target.current, text) : []
      setCount(ranges.current.length)
      setIdx(0)
      show(0)
    },
    [target, show]
  )

  useEffect(() => {
    const el = scope.current
    if (!el) return
    const onKey = (e: KeyboardEvent) => {
      if (modKey(e) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'f') {
        e.preventDefault()
        e.stopPropagation()
        const sel = window.getSelection()?.toString().trim()
        setOpen(true)
        if (sel && !sel.includes('\n')) {
          setQ(sel)
          search(sel)
        }
        setTimeout(() => input.current?.select(), 0)
      }
    }
    el.addEventListener('keydown', onKey)
    return () => el.removeEventListener('keydown', onKey)
  }, [scope, search])

  useEffect(() => clear, [])

  if (!open) return null
  const step = (d: number) => {
    if (!count) return
    const n = (idx + d + count) % count
    setIdx(n)
    show(n)
  }
  const close = () => {
    setOpen(false)
    clear()
  }
  return (
    <div className="absolute right-4 top-2 z-10 flex items-center gap-1 rounded-md border border-border bg-panel px-2 py-1 shadow-md">
      <Input
        ref={input}
        value={q}
        placeholder="Find"
        className="h-7 w-52 text-[12px]"
        onChange={(e) => {
          setQ(e.target.value)
          search(e.target.value)
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault()
            step(e.shiftKey ? -1 : 1)
          } else if (e.key === 'Escape') {
            e.preventDefault()
            close()
          }
        }}
      />
      <span className="min-w-[48px] text-center text-[11px] text-muted-foreground">{q ? (count ? `${idx + 1}/${count}` : '0/0') : ''}</span>
      <button title="Previous (⇧Enter)" className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => step(-1)}>
        <ChevronUp className="h-3.5 w-3.5" />
      </button>
      <button title="Next (Enter)" className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => step(1)}>
        <ChevronDown className="h-3.5 w-3.5" />
      </button>
      <button title="Close (Esc)" className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={close}>
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  )
}
