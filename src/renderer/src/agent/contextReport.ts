import type { CacheStats, Chat, LiveContext } from '@shared/types'
import { categoryLabel } from './ContextInspector'

const n = (v: number) => Math.round(v).toLocaleString('en-US')
const usd = (v: number) => `$${v.toFixed(4)}`
const pc = (v: number, t: number) => (t > 0 ? `${((v / t) * 100).toFixed(1)}%` : '—')
const cache = (c: CacheStats) => `uncached ${n(c.input)}, cache read ${n(c.cacheRead)}, cache write ${n(c.cacheWrite)}, output ${n(c.output)}`
const sorted = (o: Record<string, number | undefined> | undefined) =>
  Object.entries(o ?? {}).filter(([, v]) => (v ?? 0) > 0).sort((a, b) => (b[1] ?? 0) - (a[1] ?? 0)) as [string, number][]

/** The full Context usage data as plain Markdown text: totals, then every turn, for analysis. */
export function buildContextReport(chat: Chat, live: LiveContext | null): string {
  const ctx = chat.context
  const b = ctx?.breakdown
  const L: string[] = []
  const used = ctx?.usedTokens ?? 0
  L.push(`# Context usage: ${chat.title || chat.id}`)
  L.push(`chat ${chat.id} · last model ${ctx?.model ?? '?'}`)
  L.push(`context ${n(used)} / ${ctx?.contextWindow ? n(ctx.contextWindow) : '?'} tokens`)
  if (!b) return L.concat('', 'No breakdown yet.').join('\n')
  L.push(`session cost ${usd(b.costUSD ?? 0)} · ${b.calls} API calls · compactions ${b.compactions ?? 0} · trimmed ≈${n(b.trimmed ?? 0)}`)

  L.push('', '## In context now (estimated split, total measured)')
  for (const [k, v] of sorted(b.categories)) L.push(`- ${categoryLabel(k)}: ${n(v)} (${pc(v, used)})`)

  L.push('', '## Tokens and cache')
  L.push(`- last call: ${cache(b.lastCall)}`)
  L.push(`- session total: ${cache(b.totals)}`)
  const lastTotal = b.lastCall.input + b.lastCall.cacheRead + b.lastCall.cacheWrite
  L.push(`- last call cache hit: ${pc(b.lastCall.cacheRead, lastTotal)}`)

  if (Object.keys(b.modelCost ?? {}).length) {
    L.push('', '## Cost by model')
    for (const [m, v] of sorted(b.modelCost)) L.push(`- ${m}: ${usd(v)}`)
  }
  if (Object.keys(b.tools ?? {}).length) {
    L.push('', '## Tool results in context by tool (tokens)')
    for (const [k, v] of sorted(b.tools)) L.push(`- ${k}: ${n(v)}`)
  }
  if (b.top?.length) {
    L.push('', '## Largest items in context')
    for (const t of b.top) L.push(`- #${t.turn} ${categoryLabel(t.category)} · ${t.label}: ${n(t.tokens)}`)
  }

  L.push('', '## Turns (oldest first)')
  for (const t of b.turns ?? []) {
    L.push('', `### #${t.turn} ${new Date(t.ts).toISOString()} · ${(t.prompt || '—').replace(/\s+/g, ' ').slice(0, 200)}`)
    L.push(`- context ${n(t.startCtx)} → ${n(t.endCtx)} (${t.endCtx >= t.startCtx ? '+' : ''}${n(t.endCtx - t.startCtx)})${t.compacted ? ' · compacted' : ''}${t.trimmed ? ` · trimmed ≈${n(t.trimmed)}` : ''}`)
    L.push(`- ${t.calls} API calls · ${t.toolCalls} tool calls · ${t.subagents} sub-agents${t.integrations?.length ? ` · integrations ${t.integrations.join(', ')}` : ''}`)
    L.push(`- tokens: ${cache(t.cache)}`)
    if (t.costUSD) L.push(`- cost ${usd(t.costUSD)}`)
    for (const m of t.models ?? []) L.push(`- model ${m.model}: in ${n(m.inputTokens)}, out ${n(m.outputTokens)}, cache read ${n(m.cacheRead)}, cache write ${n(m.cacheWrite)}, ${usd(m.costUSD)}`)
    if (t.route) L.push(`- route: ${t.route.tier}/${t.route.model}${t.route.effort ? `/${t.route.effort}` : ''} via ${t.route.source} (${t.route.confidence}) · ${t.route.reason}`)
    const g = sorted(t.growth)
    if (g.length) L.push(`- context growth: ${g.map(([k, v]) => `${categoryLabel(k)} +${n(v)}`).join(', ')}`)
  }

  if (b.subagents?.length) {
    L.push('', '## Sub-agents')
    for (const s of b.subagents) L.push(`- #${s.turn} ${s.type}${s.description ? ` · ${s.description}` : ''} · ${s.model ?? '?'} · ${s.calls} calls · peak ${n(s.peakContext)} · handback +${n(s.handback)} · ${s.status} · ${cache(s.cache)}`)
  }

  if (live) {
    L.push('', '## Live CLI transcript')
    L.push(`- last context ${n(live.lastContext)} · ${live.calls} calls · ${live.toolCalls} tool calls · images ${live.images} · sub-agent calls ${live.subCalls}`)
    for (const [k, v] of sorted(live.categories)) L.push(`- category ${categoryLabel(k)}: ${n(v)}`)
    for (const [k, v] of sorted(live.toolsIn)) L.push(`- tool input ${k}: ${n(v)}`)
    for (const [k, v] of sorted(live.toolsOut)) L.push(`- tool output ${k}: ${n(v)}`)
    L.push('- biggest items:')
    for (const it of live.top ?? []) L.push(`  - ${it.kind}${it.tool ? ` ${it.tool}` : ''}${it.target ? ` ${it.target}` : ''}: ${n(it.tokens)}`)
  }
  const to = Object.entries(chat.toolOutput ?? {})
  if (to.length) {
    L.push('', '## Tool output shrinking')
    for (const [k, v] of to) L.push(`- ${k}: ${v.results} results, ${n(v.rawChars)} → ${n(v.outChars)} chars`)
  }
  return L.join('\n')
}
