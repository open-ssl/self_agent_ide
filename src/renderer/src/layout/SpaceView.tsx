import { askConfirm } from '@/components/PromptHost'
import { useEffect, useRef, useState } from 'react'
import { Bot, Check, ListChecks, FolderTree, GitCommitHorizontal, SquareTerminal, X } from 'lucide-react'
import { prettyKey } from '@shared/keymap'
import { cn } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp, type Space } from '@/store/app'
import { Tip } from '@/components/ui/tooltip'
import { FileTree } from '@/explorer/FileTree'
import { GitPanel } from '@/git/GitPanel'
import { EditorArea } from '@/editor/EditorArea'
import { projectColor, projectInitials } from './TitleBar'
import { TerminalPanel } from '@/terminal/TerminalPanel'
import { AgentPanel } from '@/agent/AgentPanel'
import { PlansWindow } from '@/agent/PlansWindow'
import { usePlans } from '@/store/plans'

/** Vertical list of open projects so switching is always visible. */
/**
 * Open-project badges on the left strip. Hovering the badges slides out a panel with full
 * project names and paths, so switching works even when initials are ambiguous.
 */
function ProjectBadges() {
  const { spaces, activeSpaceId, chatLists, setActiveSpace, closeSpace } = useApp()
  const [open, setOpen] = useState(false)
  const hideTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const show = () => {
    if (hideTimer.current) clearTimeout(hideTimer.current)
    setOpen(true)
  }
  const hide = () => {
    hideTimer.current = setTimeout(() => setOpen(false), 180)
  }
  const isRunning = (root: string) => (chatLists[root] ?? []).some((c) => c.status === 'running')
  return (
    <div className="relative flex flex-col items-center gap-1" onMouseEnter={show} onMouseLeave={hide}>
      {spaces.map((s) => (
        <button
          key={s.id}
          onClick={() => setActiveSpace(s.id)}
          className={cn('relative flex h-7 w-7 items-center justify-center rounded font-mono text-[10px] font-bold text-white', s.id === activeSpaceId ? 'ring-2 ring-primary ring-offset-1 ring-offset-panel' : 'opacity-60 hover:opacity-100')}
          style={{ background: projectColor(s.name) }}
        >
          {projectInitials(s.name)}
          {isRunning(s.root) && <span className="absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full border border-panel bg-success" />}
        </button>
      ))}
      <div className="my-1 h-px w-6 bg-border" />

      {open && (
        <div className="absolute left-9 top-0 z-[80] w-[320px] rounded-lg border border-border bg-panel p-1 shadow-2xl" onMouseEnter={show} onMouseLeave={hide}>
          <div className="px-2 pb-1 pt-1.5 text-[11px] font-semibold text-muted-foreground">Open projects · ⌃⌘← / ⌃⌘→</div>
          {spaces.map((s) => (
            <div
              key={s.id}
              onClick={() => (setActiveSpace(s.id), setOpen(false))}
              className={cn('group flex cursor-default items-center gap-2 rounded px-2 py-1.5 hover:bg-accent', s.id === activeSpaceId && 'bg-primary/15')}
            >
              <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded font-mono text-[10px] font-bold text-white" style={{ background: projectColor(s.name) }}>
                {projectInitials(s.name)}
              </span>
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13px]">{s.name}</div>
                <div className="truncate text-[11px] text-muted-foreground">{s.root.replace(/^\/Users\/[^/]+/, '~')}</div>
              </div>
              {isRunning(s.root) && <span className="text-[11px] text-success">● agent</span>}
              {s.id === activeSpaceId && <Check className="h-3.5 w-3.5 text-primary" />}
              <button
                title="Close project"
                className="rounded p-0.5 text-muted-foreground opacity-0 hover:bg-background hover:text-foreground group-hover:opacity-100"
                onClick={async (e) => {
                  e.stopPropagation()
                  if (isRunning(s.root) && !(await askConfirm('Close Project', 'An agent is running in this project. Close it?', 'Close'))) return
                  closeSpace(s.id)
                }}
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

export const SIZES = { left: 300, agent: 440, terminal: 280 }

function StripButton({ active, onClick, icon, label, hint, side }: { active: boolean; onClick: () => void; icon: JSX.Element; label: string; hint?: string; side: 'left' | 'right' }) {
  return (
    <Tip side={side === 'left' ? 'right' : 'left'} content={`${label}${hint ? ` (${hint})` : ''}`}>
      <button onClick={onClick} className={cn('flex h-9 w-9 items-center justify-center rounded-md', active ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-foreground')}>
        {icon}
      </button>
    </Tip>
  )
}

/** Drag handle that changes a pixel size. `dir` = +1 if dragging right/down grows the panel. */
function Resizer({ axis, value, onChange, min, max, dir }: { axis: 'x' | 'y'; value: number; onChange: (v: number) => void; min: number; max: () => number; dir: 1 | -1 }) {
  const start = (e: React.PointerEvent) => {
    e.preventDefault()
    const s = axis === 'x' ? e.clientX : e.clientY
    const v0 = value
    document.body.style.cursor = axis === 'x' ? 'col-resize' : 'row-resize'
    const move = (ev: PointerEvent) => onChange(Math.round(Math.max(min, Math.min(max(), v0 + dir * ((axis === 'x' ? ev.clientX : ev.clientY) - s)))))
    const up = () => {
      document.body.style.cursor = ''
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
  }
  return (
    <div
      onPointerDown={start}
      className={cn('relative z-10 shrink-0 bg-border hover:bg-primary', axis === 'x' ? 'w-px cursor-col-resize before:absolute before:inset-y-0 before:-left-1 before:w-2' : 'h-px cursor-row-resize before:absolute before:inset-x-0 before:-top-1 before:h-2')}
    />
  )
}

/**
 * One project workspace. Side panels and the terminal have fixed pixel sizes that change only
 * by dragging, so opening/closing files never shifts the layout. The editor takes the rest.
 * Left strip: Project / Commit / Terminal. Right strip: Agent (a tool window like in the IDE).
 */
export function SpaceView({ space, focused }: { space: Space; focused: boolean }) {
  const { updateSpace, keymap, setActiveSpace } = useApp()
  const activePlans = usePlans((s) => s.plans.filter((p) => p.root === space.root && p.status === 'active').length)
  const root = useRef<HTMLDivElement>(null)
  const k = (id: string) => (keymap[id]?.[0] ? prettyKey(keymap[id][0]) : undefined)
  const leftW = space.leftWidth ?? SIZES.left
  const agentW = space.agentWidth ?? SIZES.agent
  const termH = space.terminalHeight ?? SIZES.terminal
  const width = () => root.current?.clientWidth ?? 1200
  const height = () => root.current?.clientHeight ?? 800

  useEffect(
    () =>
      bus.on('cycleFocus', (p) => {
        if (p.spaceId !== space.id || !root.current) return
        const zones = [...root.current.querySelectorAll<HTMLElement>('[data-focus-zone]')]
        if (!zones.length) return
        const cur = zones.findIndex((z) => z.contains(document.activeElement))
        const next = zones[(cur + (p.dir as number) + zones.length) % zones.length]
        next.querySelector<HTMLElement>('textarea, input, [tabindex]')?.focus()
      }),
    [space.id]
  )

  if (space.agentFocus) {
    // Agent-only view: the chat takes the whole workspace, centred like a chat app.
    return (
      <div ref={root} className="relative flex h-full w-full min-w-0 overflow-hidden bg-panel" onMouseDownCapture={() => !focused && setActiveSpace(space.id)}>
        {/* Plans are docked inside the agent panel, above the input. */}
        <div className="mx-auto h-full w-full max-w-[920px]">
          <AgentPanel space={space} />
        </div>
      </div>
    )
  }

  return (
    <div ref={root} className="flex h-full w-full min-w-0 overflow-hidden" onMouseDownCapture={() => !focused && setActiveSpace(space.id)}>
      <div className="flex w-11 shrink-0 flex-col items-center gap-1 border-r border-border bg-panel py-2">
        <ProjectBadges />
        <StripButton side="left" active={space.leftTool === 'project'} onClick={() => updateSpace(space.id, (s) => ({ leftTool: s.leftTool === 'project' ? null : 'project' }))} icon={<FolderTree className="h-[18px] w-[18px]" />} label="Project" hint={k('toggleProject')} />
        <StripButton side="left" active={space.leftTool === 'git'} onClick={() => updateSpace(space.id, (s) => ({ leftTool: s.leftTool === 'git' ? null : 'git' }))} icon={<GitCommitHorizontal className="h-[18px] w-[18px]" />} label="Commit" hint={k('commit')} />
        <div className="flex-1" />
        <StripButton side="left" active={space.showTerminal} onClick={() => updateSpace(space.id, (s) => ({ showTerminal: !s.showTerminal }))} icon={<SquareTerminal className="h-[18px] w-[18px]" />} label="Terminal" hint={k('toggleTerminal')} />
      </div>

      {space.leftTool && (
        <>
          <div className="h-full shrink-0 overflow-hidden" style={{ width: leftW }}>
            {space.leftTool === 'project' ? <FileTree space={space} /> : <GitPanel space={space} />}
          </div>
          <Resizer axis="x" value={leftW} dir={1} min={180} max={() => width() * 0.45} onChange={(v) => updateSpace(space.id, { leftWidth: v })} />
        </>
      )}

      <div className="relative flex h-full min-w-0 flex-1 flex-col overflow-hidden">
        {space.showPlans && <PlansWindow space={space} />}
        <div className="min-h-0 flex-1 overflow-hidden">
          <EditorArea space={space} />
        </div>
        {space.showTerminal && (
          <>
            <Resizer axis="y" value={termH} dir={-1} min={100} max={() => height() * 0.75} onChange={(v) => updateSpace(space.id, { terminalHeight: v })} />
            <div className="shrink-0 overflow-hidden" style={{ height: termH }}>
              <TerminalPanel space={space} />
            </div>
          </>
        )}
      </div>

      {space.showAgent && (
        <>
          <Resizer axis="x" value={agentW} dir={-1} min={320} max={() => width() * 0.55} onChange={(v) => updateSpace(space.id, { agentWidth: v })} />
          <div className="h-full shrink-0 overflow-hidden" style={{ width: agentW }}>
            <AgentPanel space={space} />
          </div>
        </>
      )}

      <div className="flex w-11 shrink-0 flex-col items-center gap-1 border-l border-border bg-panel py-2">
        <StripButton side="right" active={space.showAgent} onClick={() => updateSpace(space.id, (s) => ({ showAgent: !s.showAgent }))} icon={<Bot className="h-[18px] w-[18px]" />} label="Agent" hint={[k('toggleAgent'), k('focusAgent') && `focus ${k('focusAgent')}`].filter(Boolean).join(', ') || undefined} />
        <div className="relative">
          <StripButton side="right" active={!!space.showPlans} onClick={() => updateSpace(space.id, (s) => ({ showPlans: !s.showPlans }))} icon={<ListChecks className="h-[18px] w-[18px]" />} label="Plans" hint={activePlans ? `${activePlans} active` : undefined} />
          {activePlans > 0 && !space.showPlans && <span className="pointer-events-none absolute right-1 top-1 h-2 w-2 rounded-full bg-primary" />}
        </div>
      </div>
    </div>
  )
}
