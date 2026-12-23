import { Globe, MonitorPlay } from 'lucide-react'
import type { GuiView } from '@shared/types'
import { cn } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Tip } from '@/components/ui/tooltip'

const VIEWS: { id: GuiView; label: string; icon: typeof Globe; tip: string }[] = [
  { id: 'background', label: 'Background', icon: Globe, tip: 'Headless browser: nothing on your screen, web pages only' },
  { id: 'live', label: 'Live', icon: MonitorPlay, tip: 'DeskDive on your real screen: you watch and can take over' }
]

/** GUI mode: how the agent works. Manual; the chosen view is used as it is (default Background). */
export function GuiViewSwitch({ spaceId, fallback }: { spaceId: string; fallback?: GuiView }) {
  const view = useApp((s) => s.spaces.find((x) => x.id === spaceId)?.guiView) ?? fallback ?? 'background'
  const set = (v: GuiView) => useApp.getState().updateSpace(spaceId, { guiView: v })
  return (
    <div className="flex h-7 items-center rounded-md border border-border p-0.5" role="group" aria-label="GUI view">
      {VIEWS.map((v) => (
        <Tip key={v.id} content={v.tip}>
          <button
            type="button"
            aria-pressed={view === v.id}
            onClick={() => set(v.id)}
            className={cn('flex h-full items-center gap-1 rounded px-1.5 text-[11px]', view === v.id ? 'bg-accent text-foreground' : 'text-muted-foreground hover:text-foreground')}
          >
            <v.icon className="size-3.5" />
            {v.label}
          </button>
        </Tip>
      ))}
    </div>
  )
}
