import { useEffect, useMemo, useState } from 'react'
import { Archive, ChevronDown, ChevronRight, CircleCheck, Circle, CircleDot, FileText, MessageSquarePlus, RotateCcw, Trash2, X } from 'lucide-react'
import type { Space } from '@/store/app'
import { useApp } from '@/store/app'
import { usePlans, planAsContext, type Plan, type PlanStep } from '@/store/plans'
import { attachPlanFile } from './attachments'
import { bus } from '@/lib/bus'
import { api, cn, errMsg } from '@/lib/utils'
import type { ChatPlan } from '@shared/types'
import { ProgressBar } from './ProgressBar'
import { Markdown } from './Markdown'

/** Latest TodoWrite list the agent made in the plan's chat after the plan was approved. */
function useTodos(plan: Plan): PlanStep[] | null {
  const chat = useApp((s) => (plan.chatId ? s.chats[plan.chatId] : undefined))
  return useMemo(() => {
    if (!chat) return null
    const at = chat.items.findIndex((i) => i.id === plan.id)
    if (at < 0) return null
    for (let i = chat.items.length - 1; i > at; i--) {
      const it = chat.items[i]
      if (it.kind !== 'tool' || it.name !== 'TodoWrite') continue
      const todos = (it.input as { todos?: { content?: string; status?: string }[] } | undefined)?.todos
      if (!Array.isArray(todos) || !todos.length) return null
      return todos.map((t) => ({ text: String(t.content ?? ''), status: t.status === 'completed' || t.status === 'in_progress' ? t.status : 'pending' }))
    }
    return null
  }, [chat, plan.id])
}

function StepIcon({ status }: { status: PlanStep['status'] }) {
  if (status === 'completed') return <CircleCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success" />
  if (status === 'in_progress') return <CircleDot className="mt-0.5 h-3.5 w-3.5 shrink-0 text-primary" />
  return <Circle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />
}

/** The chat's primary plan (progress file ticked by the agent), when this plan is it. */
function useChatPlan(plan: Plan): ChatPlan | undefined {
  return useApp((s) => (plan.chatId && plan.status === 'active' ? s.chats[plan.chatId]?.plan : undefined) ?? undefined)
}

function PlanCard({ plan: stored, spaceId }: { plan: Plan; spaceId: string }) {
  const { setStatus, toggleStep, syncTodos, remove } = usePlans()
  const todos = useTodos(stored)
  // Progress comes from the chat's plan file when the plan is followed there (source of truth);
  // TodoWrite is only the fallback for chats without a ChatPlan.
  const cp = useChatPlan(stored)
  const hasFile = !!cp?.items.length
  useEffect(() => {
    if (todos && !hasFile && stored.status === 'active') syncTodos(stored.id, todos)
  }, [todos, hasFile, stored.id, stored.status, syncTodos])
  const plan: Plan & { fromFile?: boolean } = useMemo(() => {
    if (!cp?.items.length) return stored
    const steps: PlanStep[] = cp.items.map((i) => ({
      text: `${i.num} ${i.text}`,
      status: i.state === 'todo' ? 'pending' : 'completed'
    }))
    return { ...stored, steps, tracked: true, fromFile: true }
  }, [stored, cp])
  const [full, setFull] = useState(false)
  const [open, setOpen] = useState(plan.status === 'active')
  // Skipped items leave the denominator (planProgress does the same in the chat panel).
  const skipped = (i: number) => !!plan.fromFile && cp?.items[i]?.state === 'skipped'
  const counted = plan.steps.filter((_, i) => !skipped(i))
  const total = counted.length
  const done = counted.filter((s) => s.status === 'completed').length
  const nextIdx = plan.fromFile ? (cp?.items.findIndex((i) => i.state === 'todo') ?? -1) : plan.steps.findIndex((s) => s.status !== 'completed')
  const archived = plan.status === 'archived'
  const btn = 'rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground'
  return (
    <div className="rounded-xl border border-border bg-background/60 p-3">
      <div className="flex items-start gap-1">
        <button className="flex min-w-0 flex-1 items-start gap-1 text-left" onClick={() => setOpen((o) => !o)}>
          {open ? <ChevronDown className="mt-0.5 h-3.5 w-3.5 shrink-0" /> : <ChevronRight className="mt-0.5 h-3.5 w-3.5 shrink-0" />}
          <div className="min-w-0">
            <div className="text-[13px] font-semibold leading-snug">{plan.title}</div>
            <div className="text-[11px] text-muted-foreground">
              {total ? `Done ${done} of ${total}` : 'No steps'}
              {plan.fromFile ? (cp?.auto ? ' · auto' : ' · live') : plan.tracked && ' · live'}
              {' · '}
              {new Date(plan.createdAt).toLocaleDateString()}
            </div>
          </div>
        </button>
        <button title="Open as document" className={btn} onClick={() => useApp.getState().setOverlay({ kind: 'plan', spaceId, itemId: plan.id, text: plan.text })}>
          <FileText className="h-3.5 w-3.5" />
        </button>
        <button title="Attach plan as a file" className={btn} onClick={() => attachPlanFile(spaceId, plan.title, planAsContext(plan))}>
          <MessageSquarePlus className="h-3.5 w-3.5" />
        </button>
        {archived ? (
          <>
            <button title="Make active again" className={btn} onClick={() => setStatus(plan.id, 'active')}>
              <RotateCcw className="h-3.5 w-3.5" />
            </button>
            <button title="Delete" className={btn} onClick={() => remove(plan.id)}>
              <Trash2 className="h-3.5 w-3.5" />
            </button>
          </>
        ) : (
          <button title="Close plan (move to archive)" className={btn} onClick={() => setStatus(plan.id, 'archived')}>
            <X className="h-3.5 w-3.5" />
          </button>
        )}
      </div>
      {open && (
        <>
          {total > 0 && (
            <ProgressBar className="mt-2" done={done} total={total} />
          )}
          {plan.steps.length > 0 && (
            <ul className="mt-2 space-y-1">
              {plan.steps.map((s, i) => (
                <li
                  key={i}
                  style={{ paddingLeft: (plan.fromFile ? (cp?.items[i]?.depth ?? 0) : 0) * 14 }}
                  className={cn('flex gap-2 text-[12px] leading-snug', i === nextIdx && 'rounded bg-accent/50 font-medium', skipped(i) && 'opacity-50', (plan.fromFile || !plan.tracked) && !archived && 'cursor-pointer')}
                  title={plan.fromFile || !plan.tracked ? 'Toggle done' : undefined}
                  onClick={() => {
                    if (archived) return
                    if (plan.fromFile && cp && plan.chatId) {
                      const it = cp.items[i]
                      void api.agent.setPlanItem(plan.chatId, it.num, it.state === 'todo' ? 'done' : 'todo').catch((e) => useApp.getState().toast(errMsg(e), 'error'))
                    } else if (!plan.tracked) toggleStep(plan.id, i)
                  }}
                >
                  <StepIcon status={s.status} />
                  <span className={cn(s.status === 'completed' && 'text-muted-foreground line-through', s.status === 'in_progress' && 'font-medium')}>{s.text}</span>
                </li>
              ))}
            </ul>
          )}
          <button className="mt-2 text-[11px] text-primary hover:underline" onClick={() => setFull((f) => !f)}>
            {full ? 'Hide full plan' : 'Show full plan'}
          </button>
          {full && (
            <div className="mt-1 max-h-[40vh] overflow-auto rounded-md border border-border p-2 text-[12px]">
              <Markdown text={plan.text} />
            </div>
          )}
        </>
      )}
    </div>
  )
}

/** Floating mini-window with the project's current (approved) plans and the plan archive. */
export function PlansWindow({ space, className, docked }: { space: Space; className?: string; docked?: boolean }) {
  const all = usePlans((s) => s.plans)
  const updateSpace = useApp((s) => s.updateSpace)
  const [tab, setTab] = useState<'active' | 'archived'>('active')
  const plans = all.filter((p) => p.root === space.root && p.status === tab)
  const archivedCount = all.filter((p) => p.root === space.root && p.status === 'archived').length
  return (
    <div
      className={cn(
        docked
          ? 'mx-3 mb-2 flex max-h-[40vh] shrink-0 flex-col rounded-xl border border-border bg-panel'
          : 'absolute right-2 top-2 z-40 flex max-h-[min(560px,calc(100%-16px))] w-[320px] flex-col rounded-xl border border-border bg-panel shadow-2xl',
        className
      )}
    >
      <div className="flex shrink-0 items-center gap-1 border-b border-border px-2 py-1.5">
        {(['active', 'archived'] as const).map((t) => (
          <button
            key={t}
            onClick={() => setTab(t)}
            className={cn('flex items-center gap-1 rounded-md px-2 py-1 text-[12px]', tab === t ? 'bg-accent font-semibold' : 'text-muted-foreground hover:text-foreground')}
          >
            {t === 'archived' && <Archive className="h-3 w-3" />}
            {t === 'active' ? 'Current plan' : `Archive${archivedCount ? ` (${archivedCount})` : ''}`}
          </button>
        ))}
        <div className="flex-1" />
        <button title="Hide" className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => updateSpace(space.id, { showPlans: false })}>
          <X className="h-3.5 w-3.5" />
        </button>
      </div>
      <div className="min-h-0 flex-1 space-y-2 overflow-auto p-2">
        {plans.length ? (
          plans.map((p) => <PlanCard key={p.id} plan={p} spaceId={space.id} />)
        ) : (
          <div className="px-2 py-6 text-center text-[12px] text-muted-foreground">
            {tab === 'active' ? 'No approved plan yet. Approve a plan in the chat and it appears here.' : 'Archive is empty.'}
          </div>
        )}
      </div>
    </div>
  )
}
