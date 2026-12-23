import { useEffect, useMemo, useRef, useState } from 'react'
import { Bot, Command, FolderCog, Keyboard, Plug, Settings2, SquareTerminal, Brain, Cable, Boxes, ScrollText, ShieldCheck } from 'lucide-react'
import { cn } from '@/lib/utils'
import { useApp } from '@/store/app'
import { loadModels, reloadCatalog } from '@/lib/models'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { GeneralSection } from './GeneralSection'
import { ProvidersSection } from './ProvidersSection'
import { ModesSection } from './ModesSection'
import { MemorySection } from './MemorySection'
import { ConnectorsSection } from './ConnectorsSection'
import { CommandsSection } from './CommandsSection'
import { TerminalSection } from './TerminalSection'
import { PermissionsSection } from './PermissionsSection'
import { RulesSection } from './RulesSection'
import { KeymapSection } from './KeymapSection'
import { ProjectSection } from './ProjectSection'
import { AgentsSection } from './AgentsSection'
import { WorkspacesSection } from './WorkspacesSection'

const SECTIONS = [
  { id: 'general', label: 'General', icon: Settings2, group: 'self_ide' },
  { id: 'providers', label: 'Providers', icon: Plug, group: 'self_ide' },
  { id: 'workspaces', label: 'Workspaces', icon: Boxes, group: 'self_ide' },
  { id: 'modes', label: 'Agent Modes', icon: Bot, group: 'self_ide' },
  { id: 'agents', label: 'Agents', icon: ScrollText, group: 'self_ide' },
  { id: 'rules', label: 'Prompt Rules', icon: ScrollText, group: 'self_ide' },
  { id: 'memory', label: 'Memory', icon: Brain, group: 'self_ide' },
  { id: 'connectors', label: 'Connectors', icon: Cable, group: 'self_ide' },
  { id: 'commands', label: 'Commands', icon: Command, group: 'self_ide' },
  { id: 'permissions', label: 'Permissions', icon: ShieldCheck, group: 'self_ide' },
  { id: 'terminal', label: 'Terminal', icon: SquareTerminal, group: 'self_ide' },
  { id: 'keymap', label: 'Keymap', icon: Keyboard, group: 'self_ide' },
  { id: 'project', label: 'Project', icon: FolderCog, group: 'project' }
] as const

/** Debounced auto-save helper used by all sections. */
export function useAutoSave<T>(value: T | null, save: (v: T) => Promise<unknown>, delay = 400) {
  const first = useRef(true)
  const saveRef = useRef(save)
  saveRef.current = save
  useEffect(() => {
    if (value === null) return
    if (first.current) {
      first.current = false
      return
    }
    const t = setTimeout(() => void saveRef.current(value), delay)
    return () => clearTimeout(t)
  }, [value, delay])
}

export function SettingsDialog() {
  const { overlay, setOverlay, spaces, activeSpaceId, configVersion } = useApp()
  const open = overlay?.kind === 'settings'
  const requested = open ? overlay.section : undefined
  const [section, setSection] = useState<string>('general')
  const [sub, setSub] = useState<string | undefined>()
  // Model lists are re-read every time settings open: a list that failed earlier is never stuck empty.
  useEffect(() => {
    if (!open) return
    loadModels()
    reloadCatalog()
  }, [open])
  const space = spaces.find((s) => s.id === activeSpaceId)

  useEffect(() => {
    if (!open) return
    const [sec, arg] = (requested ?? 'general').split(':')
    setSection(sec)
    setSub(arg)
  }, [open, requested])

  const body = useMemo(() => {
    switch (section) {
      case 'providers':
        return <ProvidersSection />
      case 'modes':
        return <ModesSection initialId={sub} projectRoot={space?.root} />
      case 'workspaces':
        return <WorkspacesSection projectRoot={space?.root} />
      case 'connectors':
        return <ConnectorsSection projectRoot={space?.root} />
      case 'agents':
        return <AgentsSection />
      case 'rules':
        return <RulesSection />
      case 'memory':
        return <MemorySection projectRoot={space?.root} />
      case 'commands':
        return <CommandsSection />
      case 'permissions':
        return <PermissionsSection />
      case 'terminal':
        return <TerminalSection />
      case 'keymap':
        return <KeymapSection />
      case 'project':
        return space ? <ProjectSection root={space.root} /> : <div className="text-muted-foreground">Open a project to configure it.</div>
      default:
        return <GeneralSection />
    }
  }, [section, sub, space])

  return (
    <Dialog open={open} onOpenChange={(o) => !o && setOverlay(null)}>
      {/* Focus the dialog itself on open, not the first nav button (it showed a focus ring on General). */}
      <DialogContent
        className="flex h-[min(760px,88vh)] w-[min(1100px,92vw)] overflow-hidden p-0"
        onOpenAutoFocus={(e) => {
          e.preventDefault()
          ;(e.currentTarget as HTMLElement | null)?.focus()
        }}
      >
        <div className="w-52 shrink-0 border-r border-border bg-background/40 p-2">
          <DialogTitle className="px-2 pb-2 pt-1 text-xs font-semibold text-muted-foreground">Self IDE</DialogTitle>
          {SECTIONS.filter((s) => s.group === 'self_ide').map((s) => (
            <NavItem key={s.id} active={section === s.id} onClick={() => (setSection(s.id), setSub(undefined))} icon={<s.icon className="h-4 w-4" />} label={s.label} />
          ))}
          <div className="truncate px-2 pb-2 pt-4 text-xs font-semibold text-muted-foreground">{space?.name ?? 'Project'}</div>
          <NavItem active={section === 'project'} onClick={() => setSection('project')} icon={<FolderCog className="h-4 w-4" />} label="Project" />
        </div>
        {/* Remounted when a config file is edited by hand, so the sections show what is on disk. */}
        <div key={configVersion} className="min-w-0 flex-1 overflow-auto p-6">{body}</div>
      </DialogContent>
    </Dialog>
  )
}

function NavItem({ active, onClick, icon, label }: { active: boolean; onClick: () => void; icon: JSX.Element; label: string }) {
  return (
    <button onClick={onClick} className={cn('flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px]', active ? 'bg-accent text-foreground' : 'text-muted-foreground hover:bg-accent/50 hover:text-foreground')}>
      {icon}
      {label}
    </button>
  )
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="space-y-1.5">
      <div className="text-xs font-medium text-muted-foreground">{label}</div>
      {children}
      {hint && <div className="text-[11px] text-muted-foreground">{hint}</div>}
    </div>
  )
}

export function SectionTitle({ children, sub }: { children: React.ReactNode; sub?: string }) {
  return (
    <div className="mb-5">
      <h2 className="text-base font-semibold">{children}</h2>
      {sub && <p className="mt-1 text-[12px] text-muted-foreground">{sub}</p>}
    </div>
  )
}
