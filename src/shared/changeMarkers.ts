// Git change markers in the editor gutter (IDE-style): added / modified / deleted line blocks
// against HEAD, with per-block rollback. The diff is computed here (line based).

export interface Hunk {
  /** 0-based, end-exclusive line ranges in the base (HEAD) and the current text. */
  oStart: number
  oEnd: number
  mStart: number
  mEnd: number
  /** Shown as an addition although it absorbed blank base lines (see mergeAcrossBlanks). */
  added?: boolean
}

export type HunkKind = 'added' | 'modified' | 'deleted'

export const hunkKind = (h: Hunk): HunkKind => (h.added || h.oStart === h.oEnd ? 'added' : h.mStart === h.mEnd ? 'deleted' : 'modified')

const MAX_CELLS = 4_000_000

/** Line diff as the IDE shows it: blocks separated only by blank lines form one block. */
export function lineDiff(a: string[], b: string[]): Hunk[] {
  return mergeAcrossBlanks(rawDiff(a, b), a, b)
}

const blank = (l: string | undefined) => l === undefined || l.trim() === ''

/**
 * LCS happily matches typed empty lines with blank lines of the base, splitting one typed block
 * into pieces. Join neighbours whose gap is only blank lines; a block that took in only blank
 * base lines and grew is still an addition.
 */
export function mergeAcrossBlanks(hunks: Hunk[], a: string[], b: string[]): Hunk[] {
  const out: Hunk[] = []
  for (const h of hunks) {
    const prev = out[out.length - 1]
    if (prev) {
      let gapBlank = true
      for (let i = prev.mEnd; i < h.mStart; i++) if (!blank(b[i])) gapBlank = false
      if (gapBlank) {
        out[out.length - 1] = { oStart: prev.oStart, oEnd: h.oEnd, mStart: prev.mStart, mEnd: h.mEnd }
        continue
      }
    }
    out.push({ ...h })
  }
  for (const h of out) {
    let baseBlank = true
    for (let i = h.oStart; i < h.oEnd; i++) if (!blank(a[i])) baseBlank = false
    if (h.oEnd > h.oStart && baseBlank && h.mEnd - h.mStart > h.oEnd - h.oStart) h.added = true
  }
  return out
}

function rawDiff(a: string[], b: string[]): Hunk[] {
  let pre = 0
  while (pre < a.length && pre < b.length && a[pre] === b[pre]) pre++
  let suf = 0
  while (suf < a.length - pre && suf < b.length - pre && a[a.length - 1 - suf] === b[b.length - 1 - suf]) suf++
  const A = a.slice(pre, a.length - suf)
  const B = b.slice(pre, b.length - suf)
  if (!A.length && !B.length) return []
  if (!A.length || !B.length || A.length * B.length > MAX_CELLS) return [{ oStart: pre, oEnd: pre + A.length, mStart: pre, mEnd: pre + B.length }]

  // LCS lengths from the end: dp[i][j] = LCS of A[i..] and B[j..].
  const n = A.length
  const m = B.length
  const dp = new Uint32Array((n + 1) * (m + 1))
  const w = m + 1
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      dp[i * w + j] = A[i] === B[j] ? dp[(i + 1) * w + j + 1] + 1 : Math.max(dp[(i + 1) * w + j], dp[i * w + j + 1])
    }
  }
  const hunks: Hunk[] = []
  let i = 0
  let j = 0
  let open: Hunk | null = null
  const flush = () => {
    if (open) hunks.push(open)
    open = null
  }
  while (i < n || j < m) {
    if (i < n && j < m && A[i] === B[j]) {
      flush()
      i++
      j++
    } else {
      if (!open) open = { oStart: pre + i, oEnd: pre + i, mStart: pre + j, mEnd: pre + j }
      if (j < m && (i >= n || dp[i * w + j + 1] >= dp[(i + 1) * w + j])) {
        j++
        open.mEnd = pre + j
      } else {
        i++
        open.oEnd = pre + i
      }
    }
  }
  flush()
  return hunks
}

/** Lines of `current` with one hunk restored from `base`. */
export function rollbackHunk(base: string[], current: string[], h: Hunk): string[] {
  return [...current.slice(0, h.mStart), ...base.slice(h.oStart, h.oEnd), ...current.slice(h.mEnd)]
}

/** The hunk shown at a 1-based editor line (a deletion sits on the line after it). */
export function hunkAtLine(hunks: Hunk[], line: number): Hunk | undefined {
  const l = line - 1
  return hunks.find((h) => (h.mStart === h.mEnd ? Math.max(h.mStart - 1, 0) === l || h.mStart === l : l >= h.mStart && l < h.mEnd))
}

/** Hunks touching 1-based lines [from, to] (cursor or selection). */
export function hunksInRange(hunks: Hunk[], from: number, to: number): Hunk[] {
  return hunks.filter((h) => {
    if (h.mStart === h.mEnd) return h.mStart + 1 >= from && h.mStart <= to
    return h.mStart + 1 <= to && h.mEnd >= from
  })
}
