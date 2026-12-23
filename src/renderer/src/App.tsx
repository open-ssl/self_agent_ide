import { PlanDocument } from '@/agent/PlanDocument'
import { X } from 'lucide-react'
import { Welcome } from './layout/Welcome'
import { loadModels } from '@/lib/models'
import { Component, useEffect, useRef, useState, type ReactNode } from 'react'
import { TooltipProvider } from '@/components/ui/tooltip'
import { PromptHost } from '@/components/PromptHost'
import { TitleBar } from '@/layout/TitleBar'
import { SpaceView } from '@/layout/SpaceView'
import { AgentsHub } from '@/hub/AgentsHub'
import { StatusBar } from '@/layout/StatusBar'
import { RecentFiles } from '@/palette/RecentFiles'
import { TitleTips } from '@/components/TitleTips'
import { McpDialog } from '@/agent/McpDialog'
import { ImagePreview } from '@/components/ImagePreview'
import { QuickOpen } from '@/palette/QuickOpen'
import { FindInFiles } from '@/palette/FindInFiles'
import { CommitDialog } from '@/git/CommitDialog'
import { PushDialog } from '@/git/PushDialog'
import { SettingsDialog } from '@/settings/SettingsDialog'
import { useGlobalHotkeys } from '@/lib/hotkeys'
import { runAction } from '@/lib/actions'
import { useApp, type Space } from '@/store/app'
import { api, cn } from '@/lib/utils'

class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state: { error: Error | null } = { error: null }
  static getDerivedStateFromError(error: Error) {
    return { error }
  }
  render() {
    if (!this.state.error) return this.props.children
    return (
      <div className="flex h-screen flex-col items-center justify-center gap-4 bg-background p-8 text-foreground">
        <div className="text-lg font-semibold">Something went wrong</div>
        <pre className="max-h-[50vh] max-w-3xl overflow-auto whitespace-pre-wrap rounded border bg-muted p-3 text-xs">
          {`${this.state.error.name}: ${this.state.error.message}\n${this.state.error.stack ?? ''}`}
        </pre>
        <button className="rounded bg-primary px-4 py-2 text-sm text-primary-foreground" onClick={() => this.setState({ error: null })}>
          OK
        </button>
      </div>
    )
  }
}

function Body() {
  const spaces = useApp((s) => s.spaces)
  const activeId = useApp((s) => s.activeSpaceId)
  const zones = useApp((s) => s.zones)
  const [ratios, setRatios] = useState<number[]>([])
  const containerRef = useRef<HTMLDivElement>(null)
  if (spaces.length === 0) return <Welcome />
  const visible = zones.filter((z) => spaces.some((s) => s.id === z))
  if (!visible.length) visible.push(activeId ?? spaces[0].id)
  const n = visible.length
  const r = ratios.length === n ? ratios : Array(n).fill(1 / n)

  // Drag the border between zone i and i+1.
  const startDrag = (i: number) => (e: React.PointerEvent) => {
    e.preventDefault()
    const rect = containerRef.current?.getBoundingClientRect()
    if (!rect) return
    const start = [...r]
    const x0 = e.clientX
    const move = (ev: PointerEvent) => {
      const d = (ev.clientX - x0) / rect.width
      const a = Math.max(0.12, start[i] + d)
      const b = Math.max(0.12, start[i] + start[i + 1] - a)
      const next = [...start]
      next[i] = start[i] + start[i + 1] - b
      next[i + 1] = b
      setRatios(next)
    }
    const up = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
  }

  // All spaces stay mounted (terminals/agents/editors keep state); visible ones are laid out as zones.
  return (
    <div ref={containerRef} className="flex min-h-0 flex-1 overflow-hidden">
      {spaces.map((s) => {
        const zi = visible.indexOf(s.id)
        const style: React.CSSProperties = zi < 0 ? {} : n === 1 ? { flex: '1 1 0%' } : { flex: `0 0 calc(${r[zi] * 100}% - ${((n - 1) * 4) / n}px)`, order: zi * 2 }
        return (
          <div
            key={s.id}
            className={cn('flex min-w-0 overflow-hidden', zi < 0 && 'hidden', n > 1 && 'border-t-2', n > 1 && (s.id === activeId ? 'border-primary' : 'border-transparent'))}
            style={style}
          >
            <SpaceView space={s} focused={s.id === activeId} />
          </div>
        )
      })}
      {visible.slice(1).map((_, i) => (
        <div key={i} className="w-1 shrink-0 cursor-col-resize bg-border hover:bg-primary/50" style={{ order: i * 2 + 1 }} onPointerDown={startDrag(i)} />
      ))}
    </div>
  )
}

function ViewSwitch() {
  const view = useApp((s) => s.view)
  return (
    <>
      {/* Spaces stay mounted while the hub is shown so terminals/editors keep their state. */}
      <div className={cn('flex min-h-0 flex-1 flex-col overflow-hidden', view === 'agents' && 'hidden')}>
        <Body />
      </div>
      {view === 'agents' && <AgentsHub />}
    </>
  )
}

function Toasts() {
  const toasts = useApp((s) => s.toasts)
  return (
    <div className="pointer-events-none fixed bottom-8 right-4 z-50 flex flex-col gap-2">
      {toasts.map((t) => (
        <div
          key={t.id}
          onClick={() => useApp.setState((s) => ({ toasts: s.toasts.filter((x) => x.id !== t.id) }))}
          title="Click to dismiss"
          className={cn(
            'pointer-events-auto flex max-w-sm cursor-pointer items-start gap-2 rounded-md border px-3 py-2 text-sm shadow-lg',
            t.level === 'error' ? 'border-destructive bg-destructive text-destructive-foreground' : 'bg-popover text-popover-foreground'
          )}
        >
          <span className="min-w-0 flex-1">{t.text}</span>
          <X className="mt-0.5 h-3.5 w-3.5 shrink-0 opacity-70 hover:opacity-100" />
        </div>
      ))}
    </div>
  )
}

function Shell() {
  useGlobalHotkeys()
  useEffect(() => {
    loadModels()
    void useApp
      .getState()
      .init()
      .then(() => api.config.problems(useApp.getState().spaces.map((s) => s.root)))
      .then((list) => list.forEach((e) => useApp.getState().applyConfigEvent(e)))
      .catch(() => {})
    const offAgent = api.on.agent((e) => useApp.getState().applyAgentEvent(e))
    const offMenu = api.on.menu((a) => void runAction(a))
    const offConfig = api.on.config((e) => void useApp.getState().applyConfigEvent(e))
    return () => {
      offAgent()
      offMenu()
      offConfig()
    }
  }, [])
  return (
    <div className="flex h-screen flex-col overflow-hidden bg-background text-foreground">
      <TitleBar />
      <ViewSwitch />
      <StatusBar />
      <QuickOpen />
      <RecentFiles />
      <TitleTips />
      <McpDialog />
      <ImagePreview />
      <FindInFiles />
      <CommitDialog />
      <PushDialog />
      <PlanDocument />
      <SettingsDialog />
      <PromptHost />
      <Toasts />
    </div>
  )
}

export function App() {
  return (
    <ErrorBoundary>
      <TooltipProvider>
        <Shell />
      </TooltipProvider>
    </ErrorBoundary>
  )
}
