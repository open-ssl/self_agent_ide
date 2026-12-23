import { useEffect, useMemo, useState } from 'react'
import { Pin, Plug, X } from 'lucide-react'
import type { Integration, Workspace } from '@shared/types'
import { api, cn } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Tip } from '@/components/ui/tooltip'

/**
 * Integrations for the next turn: matched locally from the text (trigger words, URLs, file
 * names, @id), plus ones added by hand, minus ones removed. Pinned ones stay for the whole chat.
 */
export function useTurnIntegrations(projectRoot: string | undefined, text: string, files: string[]) {
  const [ws, setWs] = useState<Workspace | null>(null)
  const [routed, setRouted] = useState<string[]>([])
  const [added, setAdded] = useState<string[]>([])
  const [removed, setRemoved] = useState<string[]>([])
  const settingsOpen = useApp((s) => s.overlay?.kind === 'settings')
  const configVersion = useApp((s) => s.configVersion)

  useEffect(() => {
    if (!projectRoot || settingsOpen) return
    void api.workspaces.forProject(projectRoot).then(setWs, () => setWs(null))
  }, [projectRoot, settingsOpen, configVersion])

  const onDemand = useMemo(() => (ws?.integrations ?? []).filter((i) => i.policy === 'onDemand'), [ws])
  const filesKey = files.join('\n')
  useEffect(() => {
    if (!projectRoot || !onDemand.length) return setRouted([])
    const t = setTimeout(() => void api.workspaces.route(projectRoot, text, files).then(setRouted, () => setRouted([])), 250)
    return () => clearTimeout(t)
  }, [projectRoot, text, filesKey, onDemand.length]) // eslint-disable-line react-hooks/exhaustive-deps

  const chosen = [...routed.filter((id) => !removed.includes(id)), ...added.filter((id) => !routed.includes(id) || removed.includes(id))]
  return {
    ws,
    onDemand,
    routed,
    chosen: Array.from(new Set(chosen)),
    add: (id: string) => (setAdded((a) => [...a, id]), setRemoved((r) => r.filter((x) => x !== id))),
    remove: (id: string) => (setRemoved((r) => [...r, id]), setAdded((a) => a.filter((x) => x !== id))),
    reset: () => (setAdded([]), setRemoved([])),
    /** What the backend gets: undefined when the workspace has nothing on demand. */
    forSend: () => (onDemand.length ? Array.from(new Set(chosen)) : undefined)
  }
}

export function IntegrationChips({ t, chatId, pinned }: { t: ReturnType<typeof useTurnIntegrations>; chatId: string | null; pinned: string[] }) {
  if (!t.ws || (!t.chosen.length && !pinned.length)) return null
  const byId = (id: string): Integration | undefined => t.ws!.integrations.find((i) => i.id === id)
  const chip = 'inline-flex h-6 items-center gap-1 rounded-full border border-border bg-background px-2 text-[11px]'
  return (
    <div className="flex flex-wrap items-center gap-1.5 border-b border-border px-2 py-1.5">
      <Plug className="h-3.5 w-3.5 text-muted-foreground" />
      {pinned.map((id) => (
        <Tip key={id} content="Connected on every turn of this chat · click to unpin" side="top">
          <button className={cn(chip, 'border-primary/50 text-primary')} onClick={() => chatId && void api.agent.pinIntegration(chatId, id, false)}>
            <Pin className="h-3 w-3" /> {byId(id)?.label || id}
          </button>
        </Tip>
      ))}
      {t.chosen
        .filter((id) => !pinned.includes(id))
        .map((id) => (
          <span key={id} className={chip}>
            {byId(id)?.label || id}
            {t.routed.includes(id) && <span className="text-muted-foreground">auto</span>}
            <button title="Don't connect for this message" className="text-muted-foreground hover:text-foreground" onClick={() => t.remove(id)}>
              <X className="h-3 w-3" />
            </button>
          </span>
        ))}
    </div>
  )
}
