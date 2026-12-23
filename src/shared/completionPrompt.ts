import type { CompletionKind, CompletionRequest } from './types'

export const MAX_BEFORE = 1500
export const MAX_AFTER = 300

export function truncateContext(before: string, after: string): { before: string; after: string } {
  return { before: before.slice(-MAX_BEFORE), after: after.slice(0, MAX_AFTER) }
}

const KIND_HINT: Record<CompletionKind, string> = {
  prose: 'The text is free-form prose. Output at most ~12 words.',
  prompt: 'The text is an instruction being written to an AI coding assistant. Output at most ~12 words.',
  commit: 'The text is a git commit message. Output at most ~12 words, same style as the message so far.',
  code: 'The text is source code. Output one line, or a short block (max 6 lines) only if clearly needed. Code only, no markdown fences.'
}

export function buildSystemPrompt(kind: CompletionKind): string {
  const lead =
    kind === 'code'
      ? 'Output ONLY the code to insert at <CURSOR>, nothing else.'
      : 'Output format: first repeat the last (possibly partially typed) word right before <CURSOR>, completed, then continue the text. Example: for "я пишу текст<CURSOR>" output "текст на русском языке."; for "I am wri<CURSOR>" output "writing a short note."'
  return (
    'You are an inline autocomplete engine inside an IDE. The user is typing; <CURSOR> marks the caret. ' +
    `${KIND_HINT[kind]} ${lead} ` +
    'Never answer, rephrase or comment on the text — only continue it naturally. No quotes, no markdown, no explanations. ' +
    'Write in the same language as the text. If nothing sensible fits, output nothing.'
  )
}

export function buildUserPrompt(req: Pick<CompletionRequest, 'kind' | 'before' | 'after' | 'path' | 'language'>): string {
  const { before, after } = truncateContext(req.before, req.after)
  const meta = req.kind === 'code' ? `File: ${req.path ?? 'unknown'}${req.language ? ` (${req.language})` : ''}\n` : ''
  return `${meta}<TEXT>\n${before}<CURSOR>${after}\n</TEXT>`
}

/** Single-string prompt (for backends without a separate system prompt). */
export function buildPrompt(req: Pick<CompletionRequest, 'kind' | 'before' | 'after' | 'path' | 'language'>): string {
  return `${buildSystemPrompt(req.kind)}\n\n${buildUserPrompt(req)}`
}

/** Clean a raw model answer into a usable continuation for `before`. Returns '' if useless. */
export function cleanCompletion(raw: string, before: string, kind: CompletionKind): string {
  let t = raw.replace(/\r/g, '')
  // Strip markdown fences and wrapping quotes.
  t = t.replace(/^\s*```[\w-]*\n?/, '').replace(/\n?```\s*$/, '')
  t = t.replace(/<\/?CURSOR>|<\/?TEXT>/g, '')
  if (kind !== 'code') {
    t = t.replace(/^\s*\n/, '').split('\n')[0]
    t = t.replace(/^["'«“](.*)["'»”]$/, '$1')
  } else {
    t = t.replace(/^\s*\n/, '').split('\n').slice(0, 6).join('\n').replace(/\s+$/, '')
    // Caret already sits after indentation: don't indent the first line again.
    if (/(^|\n)[ \t]*$/.test(before)) t = t.replace(/^[ \t]+/, '')
  }
  const trimmed = trimOverlap(before, t)
  const echoed = trimmed !== t
  t = trimmed
  // Whitespace at the start: keep one space if needed, avoid double spaces.
  if (kind !== 'code') {
    t = t.replace(/<[^>]+>/g, '')
    if (/\s$/.test(before)) t = t.replace(/^[ \t]+/, '')
    else if (t && /^[ \t]/.test(t)) t = ' ' + t.replace(/^[ \t]+/, '')
    // The model was told to echo the last word; if it didn't, its output starts a new word.
    else if (!echoed && /[\p{L}\p{N}.,!?;:)]$/u.test(before) && /^[\p{L}\p{N}]/u.test(t)) t = ' ' + t
  }
  if (!t.trim()) return ''
  return t
}

/** Remove the leading part of `text` that duplicates the end of `before` (model echoed what is typed). */
export function trimOverlap(before: string, text: string): string {
  const tl = text.trimStart()
  const max = Math.min(before.length, tl.length)
  const b = before.toLowerCase()
  const low = tl.toLowerCase()
  for (let n = max; n >= 3; n--) {
    if (b.endsWith(low.slice(0, n))) return tl.slice(n)
  }
  // Model repeated the last partial word: "я пи" → "пишу" ⇒ "шу".
  const word = /(\S+)$/.exec(before)?.[1]
  if (word && word.length < tl.length && !/\s$/.test(before) && tl.toLowerCase().startsWith(word.toLowerCase())) return tl.slice(word.length)
  return text
}

/** Small LRU keyed by (kind, tail of before). */
export class CompletionCache {
  private map = new Map<string, string>()
  constructor(private max = 50) {}
  static key(kind: string, before: string, after = '') {
    return `${kind}\u0000${before.slice(-200)}\u0000${after.slice(0, 50)}`
  }
  get(k: string): string | undefined {
    const v = this.map.get(k)
    if (v !== undefined) {
      this.map.delete(k)
      this.map.set(k, v)
    }
    return v
  }
  set(k: string, v: string) {
    this.map.delete(k)
    this.map.set(k, v)
    while (this.map.size > this.max) this.map.delete(this.map.keys().next().value as string)
  }
}
