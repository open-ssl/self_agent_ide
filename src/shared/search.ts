// Pure search helpers shared by the backend and the renderer (no Node APIs).
import type { SearchHit, SearchOptions } from './types'

export const IGNORED_DIRS = new Set(['.git', 'node_modules', '.venv', 'venv', '__pycache__', '.idea', 'dist', 'out', 'build', '.next', '.DS_Store'])

const joinPath = (a: string, b: string) => (a.endsWith('/') ? a : a + '/') + b

// ---------- search helpers (pure, unit-tested in tests/search.test.ts) ----------

export const MAX_HITS = 2000

export function normalizeSearchOptions(o: Partial<SearchOptions> = {}): SearchOptions {
  return { matchCase: !!o.matchCase, wholeWords: !!o.wholeWords, regex: !!o.regex, fileMask: o.fileMask ?? '', directory: o.directory ?? '' }
}

/** "*.ts, *.py" → ['*.ts', '*.py']; a leading "!" excludes. */
export function parseFileMask(mask: string): string[] {
  return mask
    .split(/[,;]/)
    .map((m) => m.trim())
    .filter(Boolean)
}

function escapeRe(s: string) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

/** JS RegExp equivalent of the grep query, used to locate column/length of the match. Null if invalid. */
export function compileMatcher(query: string, o: Pick<SearchOptions, 'matchCase' | 'wholeWords' | 'regex'>): RegExp | null {
  let src = o.regex ? query : escapeRe(query)
  if (o.wholeWords) src = `(?<![\\w])(?:${src})(?![\\w])`
  try {
    return new RegExp(src, o.matchCase ? 'g' : 'gi')
  } catch {
    return null
  }
}

/** First match in a line → [column(0-based), length]. */
export function findMatch(line: string, re: RegExp | null, fallbackCol = 0, fallbackLen = 0): [number, number] {
  if (re) {
    re.lastIndex = 0
    let m: RegExpExecArray | null
    while ((m = re.exec(line))) {
      if (m[0].length > 0) return [m.index, m[0].length]
      re.lastIndex++
    }
  }
  return [fallbackCol, fallbackLen]
}

function globPathspec(g: string, dirRel: string): string {
  const neg = g.startsWith('!')
  const pat = neg ? g.slice(1) : g
  const prefix = dirRel ? dirRel.split('/').join('/') + '/' : ''
  const full = pat.includes('/') ? prefix + pat : `${prefix}**/${pat}`
  return `:(${neg ? 'exclude,' : ''}glob)${full}`
}

export function buildGitGrepArgs(query: string, o: SearchOptions, globs: string[], dirRel: string): string[] {
  const args = ['-c', 'core.quotepath=off', 'grep', '-n', '--column', '-I', '--untracked', '--no-color', o.regex ? '-P' : '-F']
  if (!o.matchCase) args.push('-i')
  if (o.wholeWords) args.push('-w')
  args.push('-e', query, '--')
  const includes = globs.filter((g) => !g.startsWith('!'))
  const excludes = globs.filter((g) => g.startsWith('!'))
  if (includes.length) args.push(...includes.map((g) => globPathspec(g, dirRel)))
  else args.push(dirRel ? `:(glob)${dirRel.split('/').join('/')}/**` : '.')
  args.push(...excludes.map((g) => globPathspec(g, dirRel)))
  return args
}

export function buildGrepArgs(query: string, o: SearchOptions, globs: string[]): string[] {
  const args = ['-rnI', o.regex ? '-E' : '-F']
  if (!o.matchCase) args.push('-i')
  if (o.wholeWords) args.push('-w')
  for (const d of IGNORED_DIRS) args.push(`--exclude-dir=${d}`)
  for (const g of globs) args.push(g.startsWith('!') ? `--exclude=${g.slice(1)}` : `--include=${g}`)
  args.push('-e', query, '.')
  return args
}

/** Parses "path:line[:col]:text" output (git grep --column or grep -n). */
export function parseGrepOutput(out: string, base: string, query: string, o: SearchOptions, hasColumn: boolean, cap = MAX_HITS): SearchHit[] {
  const re = compileMatcher(query, o)
  const hits: SearchHit[] = []
  for (const l of out.split('\n')) {
    if (hits.length >= cap) break
    if (!l) continue
    const m = (hasColumn ? /^(.+?):(\d+):(\d+):(.*)$/ : /^(.+?):(\d+):()(.*)$/).exec(l)
    if (!m) continue
    const text = m[4]
    const gitCol = m[3] ? Number(m[3]) - 1 : 0
    const [column, length] = findMatch(text, re, gitCol, o.regex ? 0 : query.length)
    hits.push({ path: joinPath(base, m[1].replace(/^\.\//, '')), line: Number(m[2]), column, length, text: text.length > 1000 ? text.slice(0, 1000) : text })
  }
  return hits
}
