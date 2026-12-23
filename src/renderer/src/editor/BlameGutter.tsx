import { useEffect, useMemo, useReducer } from 'react'
import type { BlameLine } from '@shared/types'
import { monaco } from '@/lib/monaco'

export const BLAME_GUTTER_W = 150

const NOT_COMMITTED = /^0+$/

/** "Today" for today's lines, otherwise d/M/yy like a standard IDE ("7/12/26"). */
function dateLabel(sec: number): string {
  const d = new Date(sec * 1000)
  const now = new Date()
  if (d.toDateString() === now.toDateString()) return 'Today'
  return `${d.getDate()}/${d.getMonth() + 1}/${String(d.getFullYear()).slice(2)}`
}

/** The author's surname (last word), like a standard IDE's annotation. */
function authorLabel(a: string): string {
  const parts = a.trim().split(/\s+/)
  return parts[parts.length - 1] ?? a
}

/**
 * IDE-style "Annotate with Git Blame" column: date and author per line, shaded by age (newer =
 * greener), uncommitted lines left blank. Rows follow the editor's scroll; a click opens the commit.
 */
export function BlameGutter({ editor, lines, onOpen }: { editor: monaco.editor.IStandaloneCodeEditor | null; lines: BlameLine[]; onOpen(hash: string): void }) {
  const [, redraw] = useReducer((x: number) => x + 1, 0)
  useEffect(() => {
    if (!editor) return
    const subs = [editor.onDidScrollChange(() => redraw()), editor.onDidLayoutChange(() => redraw()), editor.onDidChangeModelContent(() => redraw())]
    redraw()
    return () => subs.forEach((s) => s.dispose())
  }, [editor])

  const range = useMemo(() => {
    let lo = Infinity
    let hi = 0
    for (const l of lines) {
      if (NOT_COMMITTED.test(l.hash)) continue
      lo = Math.min(lo, l.date)
      hi = Math.max(hi, l.date)
    }
    return { lo, hi }
  }, [lines])

  if (!editor) return <div style={{ width: BLAME_GUTTER_W }} className="shrink-0 bg-panel" />
  const lineHeight = editor.getOption(monaco.editor.EditorOption.lineHeight)
  const rows: JSX.Element[] = []
  for (const r of editor.getVisibleRanges()) {
    for (let n = r.startLineNumber; n <= r.endLineNumber; n++) {
      const b = lines[n - 1]
      const pos = editor.getScrolledVisiblePosition({ lineNumber: n, column: 1 })
      if (!pos || !b || NOT_COMMITTED.test(b.hash)) continue
      // 0 = the oldest line in the file, 1 = the newest.
      const age = range.hi > range.lo ? (b.date - range.lo) / (range.hi - range.lo) : 1
      rows.push(
        <div
          key={n}
          title={`${b.hash.slice(0, 8)} · ${b.author}\n${b.summary}`}
          onClick={() => onOpen(b.hash)}
          className="absolute left-0 right-0 flex cursor-pointer items-center gap-2 overflow-hidden whitespace-nowrap px-2 font-mono text-[12px] text-muted-foreground hover:text-foreground"
          style={{ top: pos.top, height: lineHeight, background: `hsl(${100 * age} ${8 + 20 * age}% ${20 + 8 * age}%)` }}
        >
          <span className="w-[62px] shrink-0">{dateLabel(b.date)}</span>
          <span className="truncate">{authorLabel(b.author)}</span>
        </div>
      )
    }
  }
  return (
    <div className="relative h-full shrink-0 overflow-hidden border-r border-border bg-background" style={{ width: BLAME_GUTTER_W }}>
      {rows}
    </div>
  )
}
