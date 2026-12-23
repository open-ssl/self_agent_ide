import { create } from 'zustand'
import { parsePlan } from '@shared/planItems'

/** One step of a plan; `status` comes from the agent's TodoWrite list or a manual toggle. */
export interface PlanStep {
  text: string
  status: 'pending' | 'in_progress' | 'completed'
}

/** A plan approved via ExitPlanMode. Active plans show in the Plans window; closed ones go to the archive. */
export interface Plan {
  id: string
  root: string
  chatId: string | null
  title: string
  text: string
  steps: PlanStep[]
  /** True once steps were taken from the agent's TodoWrite list (live progress). */
  tracked?: boolean
  status: 'active' | 'archived'
  createdAt: number
  closedAt?: number
}

const KEY = 'self_ide.plans'
const MAX = 200

function load(): Plan[] {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '[]')
    return Array.isArray(v) ? (v as Plan[]) : []
  } catch {
    return []
  }
}
function save(plans: Plan[]) {
  try {
    localStorage.setItem(KEY, JSON.stringify(plans.slice(0, MAX)))
  } catch {
    /* quota: ignore */
  }
}

interface PlansState {
  plans: Plan[]
  add: (p: { id: string; root: string; chatId: string | null; text: string }) => void
  setStatus: (id: string, status: Plan['status']) => void
  toggleStep: (id: string, index: number) => void
  syncTodos: (id: string, todos: PlanStep[]) => void
  remove: (id: string) => void
}

export const usePlans = create<PlansState>((set, get) => {
  const commit = (plans: Plan[]) => (save(plans), set({ plans }))
  const patch = (id: string, f: (p: Plan) => Plan) => commit(get().plans.map((p) => (p.id === id ? f(p) : p)))
  return {
    plans: load(),
    add: ({ id, root, chatId, text }) => {
      if (get().plans.some((p) => p.id === id)) return patch(id, (p) => ({ ...p, status: 'active', closedAt: undefined }))
      const { title, steps } = parsePlan(text)
      const plan: Plan = { id, root, chatId, title, text, steps: steps.map((t) => ({ text: t, status: 'pending' })), status: 'active', createdAt: Date.now() }
      commit([plan, ...get().plans])
    },
    setStatus: (id, status) => patch(id, (p) => ({ ...p, status, closedAt: status === 'archived' ? Date.now() : undefined })),
    toggleStep: (id, i) =>
      patch(id, (p) => ({ ...p, steps: p.steps.map((s, j) => (j === i ? { ...s, status: s.status === 'completed' ? 'pending' : 'completed' } : s)) })),
    syncTodos: (id, todos) => {
      const p = get().plans.find((x) => x.id === id)
      if (!p || (p.tracked && JSON.stringify(p.steps) === JSON.stringify(todos))) return
      patch(id, (x) => ({ ...x, steps: todos, tracked: true }))
    },
    remove: (id) => commit(get().plans.filter((p) => p.id !== id))
  }
})

/** Plan text + current progress, ready to paste into the composer as context. */
export function planAsContext(p: Plan): string {
  const mark = (s: PlanStep) => (s.status === 'completed' ? '[x]' : s.status === 'in_progress' ? '[~]' : '[ ]')
  const progress = p.steps.length ? `\n\nProgress:\n${p.steps.map((s) => `- ${mark(s)} ${s.text}`).join('\n')}` : ''
  return `Current development plan "${p.title}":\n\n${p.text}${progress}`
}


export { parsePlan, planVersions, latestPlanItem, type PlanVersion } from '@shared/planItems'
