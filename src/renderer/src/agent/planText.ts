interface PlanTask {
  id?: string
  tier?: string
  title?: string
  prompt?: string
  scope?: string[]
  acceptance?: string
  dependsOn?: string[]
  readOnly?: boolean
}

function render(p: { summary?: string; tasks: PlanTask[] }): string {
  const out: string[] = []
  if (p.summary) out.push(`**Plan:** ${p.summary}`)
  p.tasks.forEach((t, i) => {
    const tags = [t.tier, t.readOnly ? 'read-only' : '', t.dependsOn?.length ? `after ${t.dependsOn.join(', ')}` : '']
      .filter(Boolean)
      .join(' · ')
    const head = t.title || (t.prompt ?? '').split('\n')[0].slice(0, 80)
    out.push(`${i + 1}. **${head}**${tags ? ` _(${tags})_` : ''}`)
    if (t.prompt) out.push(`   ${t.prompt.replace(/\n/g, '\n   ')}`)
    if (t.scope?.length) out.push(`   Scope: ${t.scope.map((s) => `\`${s}\``).join(', ')}`)
    if (t.acceptance) out.push(`   Acceptance: ${t.acceptance}`)
  })
  return out.join('\n')
}

function tryPlan(s: string): string | null {
  try {
    const p = JSON.parse(s) as { summary?: string; tasks?: unknown }
    if (p && Array.isArray(p.tasks) && p.tasks.length > 0) return render({ summary: p.summary, tasks: p.tasks as PlanTask[] })
  } catch {
    /* not a plan */
  }
  return null
}

/** Supervisor plan JSON (fenced or bare) -> readable markdown; other text is returned unchanged. */
export function planToMarkdown(text: string): string {
  if (!text.includes('"tasks"')) return text
  const fenced = text.replace(/```(?:json)?\s*(\{[\s\S]*?\})\s*```/g, (m, body: string) => tryPlan(body) ?? m)
  if (fenced !== text) return fenced
  const i = text.indexOf('{')
  const j = text.lastIndexOf('}')
  if (i >= 0 && j > i) {
    const r = tryPlan(text.slice(i, j + 1))
    if (r) return text.slice(0, i) + r + text.slice(j + 1)
  }
  return text
}
