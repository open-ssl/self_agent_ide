import { useRef, useState } from 'react'
import { Ban, CheckCheck, Copy, Hourglass, ListChecks, ChevronDown, ChevronRight, CircleCheck, Circle, FileText, Loader2, MinusCircle, Rocket, ShieldAlert, ScanSearch, ShieldCheck, Trash2, Undo2, X } from 'lucide-react'
import { chooseOne } from '@/components/PromptHost'
import type { Chat, ChatPlan, PlanDecision, PlanItem } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { usePlans } from '@/store/plans'
import { nextPlanItem, planProgress } from '@shared/planItems'
import { ProgressBar } from './ProgressBar'
import { Button } from '@/components/ui/button'
import { Tip } from '@/components/ui/tooltip'
import { Markdown } from './Markdown'
import { modeAfterPlanAccept } from '../../../shared/planMode'

const next: Record<PlanItem['state'], PlanItem['state']> = { todo: 'done', done: 'skipped', skipped: 'deferred', deferred: 'todo' }

function ItemIcon({ state }: { state: PlanItem['state'] }) {
  if (state === 'done') return <CircleCheck className="h-3.5 w-3.5 shrink-0 text-success" />
  if (state === 'deferred') return <Hourglass className="h-3.5 w-3.5 shrink-0 text-warning" />
  if (state === 'skipped') return <MinusCircle className="h-3.5 w-3.5 shrink-0 text-muted-foreground/60" />
  return <Circle className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
}

export { nextPlanItem, planProgress }

/** The plan's language (its title and items): the proposal box speaks it. */
function planIsRussian(p: ChatPlan): boolean {
  return /[А-Яа-яЁё]/.test(p.title + ' ' + p.items.map((i) => i.text).join(' '))
}

const PANEL_TEXT = {
  ru: {
    reviewNow: 'Ревью выполненных пунктов (без незавершённых)', removeItem: 'Убрать пункт из плана', restoreItem: 'Вернуть пункт в план', finish: 'Завершить план', cancel: 'Отменить план',
    cancelAsk: 'Отменить план и откатить код?\nНезакоммиченные изменения сохранятся в git stash, ветка вернётся к коммиту, с которого начался план.',
    rollback: 'Откатить код', keep: 'Отменить без отката', complete: 'выполнен', cancelled: 'отменён', next: 'далее',
    reviewing: 'идёт ревью', reviewRun: 'Идёт ревью плана', reviewWait: 'все пункты выполнены, ревьюер начинает проверку…',
    passed: 'Ревью пройдено: фича готова', failed: 'Ревью нашло недочёты: план продолжен с правками', unfinished: 'Ревью не завершилось', round: 'раунд',
    approve: 'Принять', approveTip: 'Отложенный пункт: проверьте сами и примите. После последнего пойдёт ревью', decisions: 'Решения агента', noDecisions: 'Решений пока нет', showReport: 'Итог ревью', hideReport: 'Скрыть итог', reviewedOk: 'ревью пройдено'
  },
  en: {
    reviewNow: 'Review what is done so far (open items are left out)', removeItem: 'Remove this item from the plan', restoreItem: 'Put this item back into the plan', finish: 'Finish the plan (mark it done)', cancel: 'Cancel the plan',
    cancelAsk: 'Cancel the plan and roll back the code?\nUncommitted changes are saved to git stash; the branch returns to the commit the plan started from.',
    rollback: 'Roll back the code', keep: 'Cancel without rollback', complete: 'complete', cancelled: 'cancelled', next: 'next',
    reviewing: 'review in progress', reviewRun: 'Plan review in progress', reviewWait: 'all items are done, the reviewer is starting…',
    passed: 'Review passed: the feature is done', failed: 'The review found gaps: the plan goes on with the fixes', unfinished: 'The review did not finish', round: 'round',
    approve: 'Approve', approveTip: 'Deferred item: check it yourself, then approve. After the last one the review runs', decisions: 'Agent decisions', noDecisions: 'No decisions yet', showReport: 'Review summary', hideReport: 'Hide summary', reviewedOk: 'review passed'
  }
}

const PROPOSAL_TEXT = {
  ru: { title: 'Агент предлагает изменить план', accept: 'Добавить в план', reject: 'Отклонить' },
  en: { title: 'The agent proposes a change to the plan', accept: 'Add to plan', reject: 'Reject' }
}

/** A proposed plan change, shown at the bottom of the chat above the composer (never over the messages). */
export function PlanProposal({ chat }: { chat: Chat }) {
  const toast = useApp((s) => s.toast)
  const p = chat.plan
  if (!p?.proposal) return null
  const t = PROPOSAL_TEXT[planIsRussian(p) ? 'ru' : 'en']
  const run = (f: () => Promise<unknown>) => void f().catch((e) => toast(errMsg(e), 'error'))
  return (
    <div className="mx-2 mb-1 max-h-[30vh] shrink-0 overflow-auto rounded-md border border-warning/50 bg-warning/10 p-2 text-[12px]">
      <div className="mb-1 font-medium">{t.title}</div>
      <div className="selectable whitespace-pre-wrap">{p.proposal}</div>
      <div className="mt-2 flex gap-1.5">
        <Button size="sm" onClick={() => run(() => api.agent.resolvePlanChange(chat.id, true))}>{t.accept}</Button>
        <Button size="sm" variant="outline" onClick={() => run(() => api.agent.resolvePlanChange(chat.id, false))}>{t.reject}</Button>
      </div>
    </div>
  )
}

/** The chat's primary plan: progress, items, rocket, finish / cancel. `side`: a full-height column
 *  next to the chat (items always listed); otherwise a strip above the chat whose list drops down
 *  over the messages. */
export function PlanPanel({ chat, spaceId, side }: { chat: Chat; spaceId: string; side?: boolean }) {
  const [showDecisions, setShowDecisions] = useState(false)
  const [openState, setOpen] = useState(() => localStorage.getItem('planPanelOpen') === '1')
  const open = side || openState
  const toggle = () => setOpen((o) => { localStorage.setItem('planPanelOpen', o ? '0' : '1'); return !o })
  const toast = useApp((s) => s.toast)
  const p = chat.plan
  if (!p) return null
  const { done, total } = planProgress(p)
  const run = (f: () => Promise<unknown>) => void f().catch((e) => toast(errMsg(e), 'error'))
  const nextItem = nextPlanItem(p.items)
  const t = PANEL_TEXT[planIsRussian(p) ? 'ru' : 'en']
  const active = p.status === 'active'
  const cancel = async () => {
    const pick = await chooseOne(t.cancelAsk, [t.rollback, t.keep])
    if (pick === null) return
    run(async () => {
      const summary = await api.agent.cancelPlan(chat.id, pick === 0)
      if (summary) toast(summary, 'info')
    })
  }
  return (
    <div className={side ? 'flex h-full min-h-0 flex-col bg-panel/80 px-3 py-2' : 'relative z-20 shrink-0 border-b border-border bg-panel/80 px-3 py-2'}>
      <div className="flex items-center gap-2">
        <button className="flex min-w-0 flex-1 items-center gap-1.5 text-left" onClick={toggle}>
          {open ? <ChevronDown className="h-3.5 w-3.5 shrink-0" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0" />}
          <span className="shrink-0 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">Plan</span>
          <span className="truncate text-[13px] font-medium">{p.title}</span>
          <span className="shrink-0 text-[11px] text-muted-foreground">
            {done}/{total}
            {p.reviewing
              ? ` · ${t.reviewing}`
              : p.status === 'done'
                ? ` · ${t.complete}${p.verify?.status === 'pass' ? ` · ${t.reviewedOk}` : ''}`
                : p.status === 'cancelled'
                  ? ` · ${t.cancelled}`
                  : nextItem
                    ? ` · ${t.next} ${nextItem.num}`
                    : ''}
          </span>
          {p.reviewing && <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" />}
        </button>
        {active && <RocketButton chat={chat} />}
        {active && <SkipReviewButton chat={chat} />}
        {(p.decisions?.length ?? 0) > 0 && (
          <Tip content={`${t.decisions} (${p.decisions?.length})`}>
            <button
              className={cn('flex items-center gap-0.5 rounded p-1 text-[11px] hover:bg-accent', showDecisions ? 'text-primary' : 'text-muted-foreground hover:text-foreground')}
              onClick={() => setShowDecisions((x) => !x)}
            >
              <ListChecks className="h-3.5 w-3.5" />
              {p.decisions?.length}
            </button>
          </Tip>
        )}
        {active && done > 0 && !p.reviewing && (
          <Tip content={t.reviewNow}>
            <button className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => run(() => api.agent.reviewPlan(chat.id))}>
              <ScanSearch className="h-3.5 w-3.5" />
            </button>
          </Tip>
        )}
        {active && (
          <Tip content={t.finish}>
            <button className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => run(() => api.agent.finishPlan(chat.id))}>
              <CheckCheck className="h-3.5 w-3.5" />
            </button>
          </Tip>
        )}
        {active && (
          <Tip content={t.cancel}>
            <button className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-destructive" onClick={() => void cancel()}>
              <Ban className="h-3.5 w-3.5" />
            </button>
          </Tip>
        )}
        <Tip content="Open the progress file">
          <button className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => useApp.getState().openFile(spaceId, p.path)}>
            <FileText className="h-3.5 w-3.5" />
          </button>
        </Tip>
        <Tip content="Stop using this plan in the chat">
          <button className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => run(() => api.agent.clearPlan(chat.id))}>
            <X className="h-3.5 w-3.5" />
          </button>
        </Tip>
      </div>
      <ProgressBar className="mt-1.5" done={done} total={total} tone={p.status === 'done' ? 'success' : 'primary'} />
      <ReviewBlock p={p} t={t} />
      {showDecisions && <DecisionsBlock p={p} t={t} />}
      {!p.reviewing && (p.note || (p.lastDone?.length ?? 0) > 0) && (
        <div className="mt-1 text-[11px] text-muted-foreground">
          {p.lastDone?.length ? `Last turn closed ${p.lastDone.join(', ')}` : ''}
          {p.lastDone?.length && p.note ? ' · ' : ''}
          {p.note}
        </div>
      )}
      {open && (
        <ol className={side ? 'mt-2 min-h-0 flex-1 space-y-0.5 overflow-auto' : 'absolute inset-x-0 top-full max-h-[50vh] space-y-0.5 overflow-auto border-b border-border bg-panel px-3 py-2 shadow-lg'}>
          {p.items.map((it, idx) => {
            let full = it.state === 'done'
            for (let j = idx + 1; full && j < p.items.length && p.items[j].depth > it.depth; j++) if (p.items[j].state !== 'done' && p.items[j].state !== 'skipped') full = false
            return (
            <li key={it.num} className="flex items-start" style={{ paddingLeft: it.depth * 16 }}>
              <button
                className={cn('flex min-w-0 flex-1 items-start gap-1.5 rounded px-1 py-0.5 text-left text-[12px] hover:bg-accent', it.state === 'skipped' && 'text-muted-foreground/60 line-through', it.state === 'deferred' && 'text-muted-foreground')}
                title="Click: done → skipped → after my check → to do"
                onClick={() => run(() => api.agent.setPlanItem(chat.id, it.num, next[it.state]))}
              >
                <span className="mt-0.5"><ItemIcon state={it.state} /></span>
                <span className="shrink-0 tabular-nums text-muted-foreground">{it.num}</span>
                <span className={cn((full || p.lastDone?.includes(it.num)) && 'text-success')}>{it.text}</span>
              </button>
              {it.state === 'deferred' && active && (
                <Tip content={t.approveTip}>
                  <button className="ml-1 mt-0.5 shrink-0 rounded border border-warning/50 px-1.5 text-[11px] text-warning hover:bg-warning/10" onClick={() => run(() => api.agent.setPlanItem(chat.id, it.num, 'done'))}>
                    {t.approve}
                  </button>
                </Tip>
              )}
              {!p.reviewing && (
                <Tip content={it.state === 'skipped' ? t.restoreItem : t.removeItem}>
                  <button className="ml-1 mt-0.5 shrink-0 rounded p-0.5 text-muted-foreground opacity-40 hover:bg-accent hover:text-destructive hover:opacity-100" onClick={() => run(() => api.agent.removePlanItem(chat.id, it.num))}>
                    {it.state === 'skipped' ? <Undo2 className="h-3 w-3" /> : <Trash2 className="h-3 w-3" />}
                  </button>
                </Tip>
              )}
              <ItemDecisions decisions={(p.decisions ?? []).filter((d) => d.item === it.num)} />
            </li>
            )
          })}
        </ol>
      )}
    </div>
  )
}

/** Rocket: follow the primary plan automatically; lit like the brain when on. */
export function RocketButton({ chat }: { chat: Chat | undefined }) {
  const toast = useApp((s) => s.toast)
  const space = useApp((s) => s.spaces.find((x) => x.activeChatId === chat?.id))
  const spaceMode = space?.modeId
  const p = chat?.plan
  // Without a primary plan the rocket takes the project's current plan from the Plans window.
  const fallback = usePlans((s) => {
    if (!chat || p) return undefined
    const act = s.plans.filter((x) => x.root === chat.projectRoot && x.status === 'active')
    return act.find((x) => x.chatId === chat.id) ?? act.sort((a, b) => b.createdAt - a.createdAt)[0]
  })
  const on = !!p?.auto
  // Armed but paused: the agent stopped (waits for an answer, a blocker); the next message resumes it.
  const paused = !on && !!p?.armed && p.status === 'active'
  const disabled = (!p && !fallback) || p?.status === 'done'
  const tip = !p
    ? fallback
      ? `Auto plan: follow "${fallback.title}" until it is complete`
      : 'Auto plan: no plan yet (approve one in Plan mode or type "use the plan as primary")'
    : p.status === 'done'
      ? 'The plan is complete'
      : on
        ? 'Auto plan on: the next item is sent after every turn · click to stop'
        : paused
          ? 'Auto plan paused: your next message resumes it · click to turn it off'
          : 'Auto plan: follow the plan until it is complete'
  const toggle = async () => {
    if (!chat) return
    try {
      if (!p && fallback) await api.agent.setPlanText(chat.id, fallback.text)
      // The rocket runs the plan in Code: switch the space's mode before the first auto turn,
      // so it starts in supervisor mode with the team (the backend's last mode would stay Plan).
      const st = useApp.getState()
      if (!on && !paused && spaceMode === 'plan') {
        const target = modeAfterPlanAccept(spaceMode, st.modes.find((m) => m.id === 'code')?.id)
        if (!target || !space) {
          toast('Code mode not found: cannot start the rocket from Plan', 'error')
          return
        }
        if (target !== spaceMode) st.updateSpace(space.id, { modeId: target })
        await new Promise((r) => setTimeout(r, 0))
      }
      // Sending the request first lets the backend start the auto turn in the new mode.
      await api.agent.setPlanAuto(chat.id, !(on || paused))
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }
  return (
    <Tip content={tip} side="top">
      <button
        disabled={disabled}
        onClick={() => void toggle()}
        onContextMenu={(e) => (e.preventDefault(), useApp.getState().setOverlay({ kind: 'settings', section: 'general' }))}
        className={cn(
          'relative flex h-8 shrink-0 items-center gap-1 rounded-md px-1.5 text-[12px] disabled:opacity-40',
          on || paused ? 'text-primary hover:bg-primary/10' : 'text-muted-foreground hover:bg-accent hover:text-foreground'
        )}
      >
        <Rocket className="h-4 w-4" />
        {paused && <span className="h-2 w-2 rounded-full border border-primary" />}
        {on && (
          <span className="relative flex h-2 w-2">
            <span className="absolute inset-0 animate-ping rounded-full bg-primary opacity-50" />
            <span className="relative h-2 w-2 rounded-full bg-primary" />
          </span>
        )}
      </button>
    </Tip>
  )
}

/**
 * The final review in the panel: while it runs, a live line of what the reviewer does; after it,
 * the verdict with the reviewer's summary (collapsible).
 */
function ReviewBlock({ p, t }: { p: ChatPlan; t: (typeof PANEL_TEXT)['ru'] }) {
  const [show, setShow] = useState(true)
  const round = (p.reviews?.length ?? 0) + (p.reviewing ? 1 : 0)
  if (p.reviewing) {
    return (
      <div className="mt-1.5 rounded-md border border-primary/40 bg-primary/10 px-2 py-1.5 text-[12px]">
        <div className="flex items-center gap-1.5 font-medium text-primary">
          <Loader2 className="h-3.5 w-3.5 animate-spin" /> {t.reviewRun} · {t.round} {round}
        </div>
        <div className="mt-0.5 truncate text-muted-foreground" title={p.reviewStep}>
          {p.reviewStep || t.reviewWait}
        </div>
      </div>
    )
  }
  const v = p.verify
  if (!v) return null
  const tone = v.status === 'pass' ? 'success' : v.status === 'fail' ? 'destructive' : 'warning'
  const head = v.status === 'pass' ? t.passed : v.status === 'fail' ? t.failed : `${t.unfinished} (${v.status})`
  return (
    <div
      className={cn(
        'mt-1.5 rounded-md border px-2 py-1.5 text-[12px]',
        tone === 'success' && 'border-success/40 bg-success/10',
        tone === 'destructive' && 'border-destructive/40 bg-destructive/10',
        tone === 'warning' && 'border-warning/50 bg-warning/10'
      )}
    >
      <div className="flex items-center gap-1.5">
        {v.status === 'pass' ? <ShieldCheck className="h-3.5 w-3.5 text-success" /> : <ShieldAlert className={cn('h-3.5 w-3.5', tone === 'destructive' ? 'text-destructive' : 'text-warning')} />}
        <span className="min-w-0 flex-1 font-medium">
          {head} · {t.round} {p.reviews?.length ?? 1}
        </span>
        {v.text && (
          <button className="shrink-0 rounded px-1 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => setShow((x) => !x)}>
            {show ? t.hideReport : t.showReport}
          </button>
        )}
      </div>
      {show && v.text && (
        <div className="selectable mt-1 max-h-60 overflow-auto text-[12px]">
          <Markdown text={v.text} />
        </div>
      )}
    </div>
  )
}

const decisionLine = (d: PlanDecision) => `${d.question} → ${d.answer}`

function copyDecision(d: PlanDecision) {
  void navigator.clipboard
    .writeText(decisionLine(d))
    .then(() => useApp.getState().toast('Copied', 'info'))
    .catch((e) => useApp.getState().toast(errMsg(e), 'error'))
}

function DecisionRow({ d }: { d: PlanDecision }) {
  return (
    <div className="group flex items-start gap-1">
      <div className="selectable min-w-0 flex-1">
        <div>{d.question}</div>
        <div className="text-primary">→ {d.answer}</div>
      </div>
      <button className="shrink-0 rounded p-0.5 text-muted-foreground opacity-60 hover:bg-accent hover:text-foreground group-hover:opacity-100" title="Copy" onClick={() => copyDecision(d)}>
        <Copy className="h-3 w-3" />
      </button>
    </div>
  )
}

/** A small counter beside a plan item; hovering it shows (and lets you copy) the decisions taken within that item. */
function ItemDecisions({ decisions }: { decisions: PlanDecision[] }) {
  const [rect, setRect] = useState<DOMRect | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout>>()
  if (decisions.length === 0) return null
  const open = (el: HTMLElement) => {
    clearTimeout(timer.current)
    setRect(el.getBoundingClientRect())
  }
  const close = () => {
    timer.current = setTimeout(() => setRect(null), 150)
  }
  return (
    <span onMouseEnter={(e) => open(e.currentTarget)} onMouseLeave={close} className="relative shrink-0">
      <span className="ml-1 mt-0.5 inline-flex h-4 min-w-4 cursor-default items-center justify-center rounded-full bg-primary/15 px-1 text-[10px] font-medium text-primary">{decisions.length}</span>
      {rect && (
        <div
          className="fixed z-[200] max-h-72 w-72 max-w-[calc(100vw-16px)] space-y-1.5 overflow-auto rounded-md border border-border bg-panel p-2 text-[12px] shadow-lg"
          style={{ top: Math.min(rect.bottom + 2, window.innerHeight - 296), left: Math.max(8, Math.min(rect.left - 240, window.innerWidth - 296)) }}
        >
          {decisions.map((d, i) => (
            <DecisionRow key={i} d={d} />
          ))}
        </div>
      )}
    </span>
  )
}

/** The log of questions auto mode answered itself, grouped by the plan item it was working on. */
function DecisionsBlock({ p, t }: { p: ChatPlan; t: (typeof PANEL_TEXT)['ru'] }) {
  const ds = p.decisions ?? []
  const nums = [...new Set(ds.map((d) => d.item))]
  return (
    <div className="mt-1.5 max-h-60 overflow-auto rounded-md border border-border bg-background/40 px-2 py-1.5 text-[12px]">
      <div className="mb-1 font-medium">{t.decisions}</div>
      {ds.length === 0 && <div className="text-muted-foreground">{t.noDecisions}</div>}
      {nums.map((n) => (
        <div key={n} className="mb-1.5">
          <div className="text-[11px] text-muted-foreground">
            {n}
            {p.items.find((i) => i.num === n)?.text ? ` · ${p.items.find((i) => i.num === n)?.text}` : ''}
          </div>
          <div className="space-y-1">
            {ds.filter((d) => d.item === n).map((d, i) => (
              <DecisionRow key={i} d={d} />
            ))}
          </div>
        </div>
      ))}
    </div>
  )
}

/** Switch the final review of the plan off or on: auto mode then finishes without it. */
function SkipReviewButton({ chat }: { chat: Chat | undefined }) {
  const toast = useApp((st) => st.toast)
  const plan = chat?.plan
  if (!chat || !plan) return null
  const skip = !!plan.skipReview
  const toggle = async () => {
    try {
      await api.agent.setPlanSkipReview(chat.id, !skip)
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }
  return (
    <Tip content={skip ? 'Final review is off for this plan: click to turn it on' : 'Skip the final review for this plan'} side="top">
      <Button size="icon" variant={skip ? 'default' : 'ghost'} className="h-6 w-6" onClick={() => void toggle()}>
        <ShieldCheck className={cn('h-4 w-4', skip && 'opacity-60')} />
      </Button>
    </Tip>
  )
}
