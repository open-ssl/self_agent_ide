import { useState } from 'react'
import { CircleCheck, Circle, ListChecks, Loader2, Rocket, ChevronDown, ChevronRight, Trash2, X } from 'lucide-react'
import type { Chat } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Tip } from '@/components/ui/tooltip'

type Filter = 'open' | 'done' | 'all'

/** Corrections typed in a coding mode: open ones; closed ones are shown under the filter "done"/"all". */
export function FixesPanel({ chat }: { chat: Chat }) {
  const [filter, setFilter] = useState<Filter>('open')
  const [hidden, setHidden] = useState(false)
  const toast = useApp((s) => s.toast)
  const fixes = chat.fixes ?? []
  if (fixes.length === 0) return null
  const open = fixes.filter((f) => !f.done).length
  const filtered = fixes.filter((f) => filter === 'all' || (filter === 'open' ? !f.done : f.done))
  const shown = filter === 'done' ? [...filtered].reverse() : filtered
  const run = (p: Promise<void>) => p.catch((e: unknown) => toast(errMsg(e), 'error'))
  // The chip in the chat shows the mode right away; the backend's event confirms it.
  const setFixAuto = (on: boolean) => {
    const patch = (v: boolean) =>
      useApp.setState((s) => (s.chats[chat.id] ? { chats: { ...s.chats, [chat.id]: { ...s.chats[chat.id], fixAuto: v } } } : {}))
    patch(on)
    run(
      api.agent.setFixAuto(chat.id, on).catch((e) => {
        patch(!on)
        throw e
      })
    )
  }
  const toggleAuto = () => setFixAuto(!chat.fixAuto)
  return (
    <div className="shrink-0 border-b border-border bg-panel/80 px-3 py-2">
      <div className="flex items-center gap-2">
        <Tip content={hidden ? 'Показать правки' : 'Скрыть правки'} side="top">
          <button onClick={() => setHidden((h) => !h)} className="flex items-center gap-1.5 text-muted-foreground hover:text-foreground" aria-expanded={!hidden}>
            {hidden ? <ChevronRight className="h-3 w-3" /> : <ChevronDown className="h-3 w-3" />}
            <ListChecks className="h-3.5 w-3.5" />
            <span className="text-[11px] font-semibold uppercase tracking-wide">Правки</span>
          </button>
        </Tip>
        <span className="text-[11px] text-muted-foreground">открыто {open} · всего {fixes.length}</span>
        {chat.status === 'running' && chat.phase === 'checking corrections' && (
          <span className="flex items-center gap-1 text-[11px] text-primary">
            <Loader2 className="h-3 w-3 animate-spin" />
            проверяю, какие правки выполнены…
          </span>
        )}
        <div className="ml-auto flex items-center gap-1 text-[11px]">
        {!hidden && (['open', 'done', 'all'] as Filter[]).map((f) => (
          <button
            key={f}
            onClick={() => setFilter(f)}
            className={cn('rounded px-1.5 py-0.5', filter === f ? 'bg-accent text-foreground' : 'text-muted-foreground hover:text-foreground')}
          >
            {{ open: 'открытые', done: 'закрытые', all: 'все' }[f]}
          </button>
        ))}
        </div>
        <Tip content="Очистить все правки" side="top">
          <button onClick={() => void run(api.agent.deleteFix(chat.id, ''))} className="flex h-7 items-center rounded-md px-1.5 text-muted-foreground hover:bg-accent hover:text-foreground">
            <Trash2 className="h-3.5 w-3.5" />
          </button>
        </Tip>
        <Tip content={chat.fixAuto ? 'Авто-правки: агент закрывает все правки без вопросов · нажмите, чтобы остановить' : 'Закрыть все открытые правки без переспрашивания'} side="top">
          <button
            disabled={open === 0 && !chat.fixAuto}
            onClick={() => void toggleAuto()}
            className={cn('relative flex h-7 items-center rounded-md px-1.5 disabled:opacity-40', chat.fixAuto ? 'bg-primary/10 text-primary' : 'text-muted-foreground hover:bg-accent hover:text-foreground')}
          >
            <Rocket className="h-4 w-4" />
            {chat.fixAuto && (
              <span className="relative ml-1 flex h-2 w-2">
                <span className="absolute inset-0 animate-ping rounded-full bg-primary opacity-50" />
                <span className="relative h-2 w-2 rounded-full bg-primary" />
              </span>
            )}
          </button>
        </Tip>
      </div>
      {!hidden && shown.length > 0 && (
        <ul className="mt-1.5 max-h-40 space-y-1 overflow-y-auto">
          {shown.map((f) => (
            <li key={f.id} className="group flex items-start gap-1.5 text-[12.5px]">
              <button title={f.done ? 'Отметить открытой' : 'Отметить выполненной'} onClick={() => void run(api.agent.setFixDone(chat.id, f.id, !f.done))} className="mt-0.5 shrink-0">
                {f.done ? <CircleCheck className="h-3.5 w-3.5 text-primary" /> : <Circle className="h-3.5 w-3.5 text-muted-foreground hover:text-primary" />}
              </button>
              <span className={cn('min-w-0 flex-1', f.done && 'text-muted-foreground')}>
                {f.text}
                {f.done && f.report && <span className="block text-[11px] text-muted-foreground">{f.report}</span>}
              </span>
              <button title="Удалить правку" onClick={() => void run(api.agent.deleteFix(chat.id, f.id))} className="mt-0.5 shrink-0 text-muted-foreground opacity-0 hover:text-foreground group-hover:opacity-100">
                <X className="h-3.5 w-3.5" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
