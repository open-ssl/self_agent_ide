import { Loader2, Rocket, X } from 'lucide-react'
import type { Chat } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Tip } from '@/components/ui/tooltip'

/** Optimistic patch of one chat in the store (the rocket's state is shown before the round-trip). */
function patch(chatId: string, p: Partial<Chat>) {
  useApp.setState((s) => (s.chats[chatId] ? { chats: { ...s.chats, [chatId]: { ...s.chats[chatId], ...p } } } : {}))
}

/**
 * The rocket's mode as a pending message at the end of the chat: shown as soon as it is switched
 * on and removed when the work is done. X switches it off — the iteration in flight finishes and
 * nothing new starts.
 */
export function AutoModeChip({ chat, roomy }: { chat: Chat; roomy?: boolean }) {
  const toast = useApp((s) => s.toast)
  const plan = chat.plan && (chat.plan.auto || (chat.plan.armed && chat.plan.status === 'active')) ? chat.plan : null
  const reviewing = chat.plan?.reviewing ? chat.plan : null
  const paused = !!plan && !plan.auto
  const fixes = chat.fixAuto ? (chat.fixes ?? []).filter((f) => !f.done).length : 0
  if (!plan && !chat.fixAuto && !reviewing) return null
  const stop = async (which: 'plan' | 'fixes') => {
    if (which === 'plan' && plan) patch(chat.id, { plan: { ...plan, auto: false, armed: false } })
    else patch(chat.id, { fixAuto: false })
    try {
      if (which === 'plan') await api.agent.setPlanAuto(chat.id, false)
      else await api.agent.setFixAuto(chat.id, false)
    } catch (e) {
      if (which === 'plan') patch(chat.id, { plan })
      else patch(chat.id, { fixAuto: true })
      toast(errMsg(e), 'error')
    }
  }
  const ru = /[А-Яа-яЁё]/.test(chat.plan?.title ?? '')
  const chips = [
    reviewing && {
      key: 'review',
      text: (ru ? 'Идёт ревью плана' : 'Plan review in progress') + (reviewing.reviewStep ? ` · ${reviewing.reviewStep}` : ''),
      hint: ru ? 'Все пункты выполнены; ревьюер проверяет код, артефакты и тесты' : 'Every item is done; the reviewer checks the code, the artifacts and the tests',
      spin: true
    },
    !reviewing && plan && {
      key: 'plan',
      text: paused ? `Auto plan paused: reply to go on with “${plan.title}”` : `Auto plan: following “${plan.title}”`,
      hint: paused ? 'Your next message resumes the plan · click to turn auto off' : 'Click to stop: the current item finishes and nothing new starts',
      stop: () => void stop('plan')
    },
    chat.fixAuto && {
      key: 'fixes',
      text: `Auto corrections: ${fixes} open`,
      hint: 'Click to stop: the current turn finishes and nothing new starts',
      stop: () => void stop('fixes')
    }
  ].filter(Boolean) as { key: string; text: string; hint: string; stop?: () => void; spin?: boolean }[]
  return (
    <div className={cn('flex min-w-0 max-w-full flex-col gap-1', roomy && 'items-end')}>
      {chips.map((c) => (
        <div
          key={c.key}
          className={cn(
            'flex min-w-0 max-w-full selectable items-center gap-1.5 border border-primary/40 bg-primary/10 px-2.5 py-1 text-[12px] text-primary',
            roomy ? 'rounded-2xl' : 'rounded-md'
          )}
        >
          {c.spin ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" /> : <Rocket className="h-3.5 w-3.5 shrink-0" />}
          <span className="min-w-0 truncate" title={c.hint}>{c.text}</span>
          {c.stop && (
            <Tip content={c.hint} side="top">
              <button className="rounded p-0.5 hover:bg-primary/15 hover:text-foreground" onClick={c.stop}>
                <X className="h-3 w-3" />
              </button>
            </Tip>
          )}
        </div>
      ))}
    </div>
  )
}
