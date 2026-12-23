import type { ChatItem, ChatPlan, PlanItem } from './types'

type PlanInput = {
  plan?: string
  file_path?: string
  content?: string
  old_string?: string
  new_string?: string
  replace_all?: boolean
  edits?: { old_string: string; new_string: string; replace_all?: boolean }[]
}

/** Plan files: in `claude -p` plan mode the model saves the plan to ~/.claude/plans/*.md. */
export const isPlanPath = (p: string) => p.includes('/.claude/plans/') && p.endsWith('.md')

function applyEdit(text: string, from: string, to: string, all?: boolean): string | null {
  if (!from || !text.includes(from)) return null
  return all ? text.split(from).join(to) : text.replace(from, () => to)
}

export interface PlanVersion {
  id: string
  text: string
  /** An edit could not be applied to the known text (file changed elsewhere): text may be out of date. */
  stale?: boolean
  /** The plan file on disk (Write/Edit of a plan file); absent for ExitPlanMode text. */
  path?: string
}

/**
 * Plan versions of a chat, one per turn: ExitPlanMode, or the full text of a plan file after
 * its Write / Edit / MultiEdit calls in that turn (the last change of the turn wins). Every
 * revision is a new version, so it is shown and asked about again. Turns that change no plan
 * (questions, discussion) give none. `openTurn`: include the turn still running.
 */
export function planVersions(items: ChatItem[], openTurn = true): PlanVersion[] {
  const known: Record<string, string> = {}
  const out: PlanVersion[] = []
  let last: PlanVersion | null = null
  const close = () => {
    if (last) out.push(last)
    last = null
  }
  for (const it of items) {
    if (it.kind === 'user') {
      close()
      continue
    }
    if (it.kind !== 'tool') continue
    const inp = (it.input ?? {}) as PlanInput
    if (it.name === 'ExitPlanMode') {
      last = { id: it.id, text: String(inp.plan ?? '') }
      continue
    }
    const path = inp.file_path ?? ''
    if (!isPlanPath(path)) continue
    if (it.name === 'Write') {
      known[path] = String(inp.content ?? '')
      last = { id: it.id, text: known[path], path }
    } else if (it.name === 'Edit' || it.name === 'MultiEdit') {
      const edits = it.name === 'Edit' ? [{ old_string: inp.old_string ?? '', new_string: inp.new_string ?? '', replace_all: inp.replace_all }] : inp.edits ?? []
      let text: string | null = known[path] ?? ''
      let stale = !(path in known)
      for (const e of edits) {
        const next: string | null = text === null ? null : applyEdit(text, e.old_string, e.new_string, e.replace_all)
        if (next === null) stale = true
        else text = next
      }
      known[path] = text ?? known[path] ?? ''
      last = { id: it.id, text: known[path], stale, path }
    }
  }
  if (openTurn) close()
  return out
}

/** The newest plan version in a chat (only it gets the approve buttons). */
export function latestPlanItem(items: ChatItem[]): PlanVersion | null {
  const v = planVersions(items)
  return v.length ? v[v.length - 1] : null
}

const clean = (s: string) => s.replace(/\*\*|__|`/g, '').replace(/\s+/g, ' ').trim()

/** Title = first heading (or first non-empty line); steps = numbered items, else top-level bullets, else sub-headings. */
export function parsePlan(text: string): { title: string; steps: string[] } {
  const lines = text.split('\n')
  const heading = lines.find((l) => /^#{1,3}\s+\S/.test(l))
  const first = lines.find((l) => l.trim())
  const title = clean((heading ?? first ?? 'Plan').replace(/^#+\s*/, '')).slice(0, 120) || 'Plan'
  const pick = (re: RegExp) => lines.map((l) => re.exec(l)?.[1]).filter((x): x is string => !!x).map(clean)
  let steps = pick(/^\s{0,1}\d+[.)]\s+(.+)/)
  if (!steps.length) steps = pick(/^[-*+]\s+(?:\[[ xX]\]\s+)?(.+)/)
  if (!steps.length) steps = lines.filter((l) => /^#{2,4}\s+\S/.test(l) && l !== heading).map((l) => clean(l.replace(/^#+\s*/, '')))
  return { title, steps: steps.slice(0, 60) }
}

/** First item to do that has no open children (mirrors ChatPlan.next in Go). */
export function nextPlanItem(items: PlanItem[]): PlanItem | undefined {
  return items.find((it, i) => {
    if (it.state !== 'todo') return false
    for (let j = i + 1; j < items.length && items[j].depth > it.depth; j++) if (items[j].state === 'todo' || items[j].state === 'deferred') return false
    return true
  })
}

export function planProgress(p: ChatPlan) {
  const work = p.items.filter((i) => i.state !== 'skipped')
  return { done: work.filter((i) => i.state === 'done').length, total: work.length }
}
