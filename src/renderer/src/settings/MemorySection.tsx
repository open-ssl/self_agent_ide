import { useEffect, useState } from 'react'
import { Check, Loader2, Plus, Star, Trash2 } from 'lucide-react'
import { DEFAULT_MEMORY_INSTRUCTIONS } from '@shared/defaults'
import type { AppSettings, McpServer, MemoryStore } from '@shared/types'
import { api, cn, errMsg, uid } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Select } from '@/components/ui/select'
import { StatusBadge } from '@/agent/McpDialog'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

/**
 * Long-term memory stores: MCP servers (e.g. Obsidian) the agent reads before a task and writes
 * a summary to after it. Several can be added; the primary one is used by the brain button.
 */
export function MemorySection({ projectRoot }: { projectRoot?: string }) {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const toast = useApp((s) => s.toast)
  const [s, setS] = useState<AppSettings | null>(null)
  const [servers, setServers] = useState<McpServer[] | null>(null)
  const [loading, setLoading] = useState(false)
  const [vaults, setVaults] = useState<{ path: string; name: string; open: boolean }[]>([])
  useEffect(() => void api.memory.vaults().then(setVaults, () => setVaults([])), [])
  // Projects that can be put in scopes: open ones and recent ones.
  const spaces = useApp((st) => st.spaces)
  const [recent, setRecent] = useState<{ path: string; name: string }[]>([])
  useEffect(() => void api.app.recentProjects().then((r) => setRecent(r.filter((x) => x.exists).slice(0, 30)), () => setRecent([])), [])

  useEffect(() => void api.settings.get().then(setS), [])
  useAutoSave(s, async (v) => {
    await api.settings.set(v)
    await reloadConfig()
    if (projectRoot) void useApp.getState().checkMemory(projectRoot)
  })
  const loadServers = async () => {
    if (!projectRoot) return
    setLoading(true)
    try {
      setServers(await api.mcp.list(projectRoot))
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => void loadServers(), [projectRoot]) // eslint-disable-line react-hooks/exhaustive-deps

  if (!s) return null
  const mem = s.memory ?? { stores: [], primaryId: null }
  const setMem = (m: typeof mem) => setS({ ...s, memory: m })
  const update = (id: string, patch: Partial<MemoryStore>) => setMem({ ...mem, stores: mem.stores.map((x) => (x.id === id ? { ...x, ...patch } : x)) })
  const addVault = () => {
    const v = vaults[0]
    const st: MemoryStore = { id: uid(), name: v ? v.name : 'Obsidian', kind: 'vault', path: v?.path ?? '', server: '', folder: 'MCP Memory', instructions: '' }
    setMem({ stores: [...mem.stores, st], primaryId: mem.primaryId ?? st.id })
  }
  const add = () => {
    const guess = servers?.find((x) => /obsidian|memory|notes/i.test(x.name))?.name ?? servers?.[0]?.name ?? ''
    const st: MemoryStore = { id: uid(), name: guess ? guess[0].toUpperCase() + guess.slice(1) : 'Memory', server: guess, folder: 'MCP Memory', instructions: '' }
    setMem({ stores: [...mem.stores, st], primaryId: mem.primaryId ?? st.id })
  }
  const remove = (id: string) => {
    const stores = mem.stores.filter((x) => x.id !== id)
    setMem({ stores, primaryId: mem.primaryId === id ? (stores[0]?.id ?? null) : mem.primaryId })
  }
  const primary = mem.primaryId ?? mem.stores[0]?.id
  const scopes = mem.scopes ?? []
  const setScopes = (next: NonNullable<typeof mem.scopes>) => setMem({ ...mem, scopes: next })
  const projects = [...new Map([...spaces.map((x) => [x.root, x.name] as const), ...recent.map((r) => [r.path, r.name] as const)]).entries()].map(([root, name]) => ({ root, name }))
  const toggleProject = (scopeId: string, root: string, on: boolean) =>
    setScopes(
      scopes.map((sc) =>
        sc.id === scopeId
          ? { ...sc, projects: on ? [...new Set([...sc.projects, root])] : sc.projects.filter((p) => p !== root) }
          : { ...sc, projects: on ? sc.projects.filter((p) => p !== root) : sc.projects } // one scope per project
      )
    )
  const mainFolder = mem.stores.find((x) => x.id === primary)?.folder || 'MCP Memory'

  return (
    <div className="space-y-4">
      <SectionTitle sub="The agent reads relevant notes before a task and writes a short summary after it. Changes are saved automatically.">
        Memory
      </SectionTitle>

      <div className="flex items-center justify-between rounded-lg border border-border p-3">
        <div>
          <div className="text-[13px] font-medium">Long-term memory for agents</div>
          <div className="text-[11px] text-muted-foreground">
            Off: the agent gets no memory instructions and never mentions a vault. On: the instructions are added to its system prompt, and the brain button in each project turns it on for that project.
          </div>
        </div>
        <Switch checked={!!mem.enabled} onCheckedChange={(v) => setS({ ...s, memory: { ...mem, enabled: v } })} />
      </div>

      {mem.stores.length === 0 && (
        <div className="rounded-lg border border-dashed border-border p-4 text-[13px] text-muted-foreground">
          No memory yet. Add one and pick the MCP server that stores it (for example <span className="font-mono">obsidian</span>). The server must be configured in Claude Code — use{' '}
          <button className="text-primary hover:underline" onClick={() => bus.emit('openMcp', { spaceId: '', root: projectRoot ?? '' })}>
            /mcp
          </button>{' '}
          to add it.
        </div>
      )}

      {mem.stores.map((st) => {
        const srv = servers?.find((x) => x.name === st.server)
        return (
          <div key={st.id} className={cn('space-y-3 rounded-lg border p-3', st.id === primary ? 'border-primary/60' : 'border-border')}>
            <div className="flex items-center gap-2">
              <Input className="max-w-[240px]" value={st.name} onChange={(e) => update(st.id, { name: e.target.value })} placeholder="Name" />
              {st.id === primary ? (
                <span className="flex items-center gap-1 rounded-md bg-primary/15 px-2 py-1 text-[12px] text-primary">
                  <Star className="h-3.5 w-3.5 fill-primary" /> Primary
                </span>
              ) : (
                <Button variant="outline" size="sm" onClick={() => setMem({ ...mem, primaryId: st.id })}>
                  <Star /> Make primary
                </Button>
              )}
              <div className="flex-1" />
              {st.kind === 'vault' ? (
                <span className="rounded-md bg-muted px-2 py-0.5 text-[12px] text-muted-foreground">Obsidian vault</span>
              ) : srv ? (
                <StatusBadge status={srv.status} />
              ) : (
                servers && st.server && <span className="text-[12px] text-destructive">server not found</span>
              )}
              <Button variant="ghost" size="icon" title="Remove memory" onClick={() => remove(st.id)}>
                <Trash2 />
              </Button>
            </div>
            {st.kind === 'vault' ? (
              <div className="grid grid-cols-2 gap-3">
                <Field label="Obsidian vault" hint="Read and written directly — Obsidian plugins are not needed">
                  <Select
                    value={st.path ?? ''}
                    onChange={(v) => update(st.id, { path: v })}
                    placeholder="Pick a vault"
                    options={[...vaults.map((v) => ({ value: v.path, label: v.name, description: v.path.replace(/^\/Users\/[^/]+/, '~') + (v.open ? ' · open in Obsidian' : '') })), ...(st.path && !vaults.some((v) => v.path === st.path) ? [{ value: st.path, label: st.path }] : [])]}
                  />
                </Field>
                <Field label="Folder for project memories" hint={`Each project gets its own subfolder: ${st.folder || 'MCP Memory'}/<project>`}>
                  <Input value={st.folder} onChange={(e) => update(st.id, { folder: e.target.value })} placeholder="MCP Memory" />
                </Field>
              </div>
            ) : (
            <div className="grid grid-cols-2 gap-3">
              <Field label="MCP server" hint="Configured in the agent CLI (/mcp)">
                <Select
                  value={st.server}
                  onChange={(v) => update(st.id, { server: v })}
                  placeholder={servers ? 'Pick a server' : 'Loading servers…'}
                  options={(servers ?? []).map((x) => ({ value: x.name, label: x.name, description: `${x.group} · ${x.status}` }))}
                />
              </Field>
              <Field label="Folder for results" hint="Each project gets its own subfolder: <folder>/<project>">
                <Input value={st.folder} onChange={(e) => update(st.id, { folder: e.target.value })} placeholder="MCP Memory" />
              </Field>
            </div>
            )}
            <Field label="Instructions" hint="Empty = default. {server} and {folder} are filled in.">
              <textarea
                className="h-24 w-full resize-y rounded-md border border-input bg-background px-2.5 py-1.5 text-[12px] outline-none focus:ring-1 focus:ring-ring"
                value={st.instructions}
                placeholder={DEFAULT_MEMORY_INSTRUCTIONS}
                onChange={(e) => update(st.id, { instructions: e.target.value })}
              />
            </Field>
          </div>
        )
      })}

      <div className="space-y-2 rounded-lg border border-border p-3">
        <div className="flex items-center gap-2">
          <div className="flex-1">
            <div className="text-[13px] font-medium">Scopes</div>
            <div className="text-[11px] text-muted-foreground">
              Group projects: each reads the whole scope ({mainFolder}/&lt;scope&gt;/) and writes its own notes to {mainFolder}/&lt;scope&gt;/&lt;project&gt;/. Projects without a scope use only {mainFolder}/&lt;project&gt;/.
            </div>
          </div>
          <Button variant="outline" size="sm" onClick={() => setScopes([...scopes, { id: uid(), name: `scope-${scopes.length + 1}`, projects: [] }])}>
            <Plus /> Add scope
          </Button>
        </div>
        {scopes.map((sc) => (
          <div key={sc.id} className="rounded-md border border-border p-2.5">
            <div className="mb-2 flex items-center gap-2">
              <Input className="max-w-[220px]" value={sc.name} onChange={(e) => setScopes(scopes.map((x) => (x.id === sc.id ? { ...x, name: e.target.value } : x)))} placeholder="Scope name" />
              <span className="truncate text-[11px] text-muted-foreground">
                {mainFolder}/{sc.name || '…'}/ · {sc.projects.length} project{sc.projects.length === 1 ? '' : 's'}
              </span>
              <div className="flex-1" />
              <Button variant="ghost" size="icon" title="Remove scope (notes stay in the vault)" onClick={() => setScopes(scopes.filter((x) => x.id !== sc.id))}>
                <Trash2 />
              </Button>
            </div>
            <div className="grid grid-cols-[repeat(auto-fill,minmax(200px,1fr))] gap-1">
              {projects.map((p) => {
                const other = scopes.find((x) => x.id !== sc.id && x.projects.includes(p.root))
                return (
                  <label key={p.root} className="flex cursor-default items-center gap-2 rounded px-1.5 py-1 text-[12px] hover:bg-accent" title={p.root}>
                    <input type="checkbox" className="h-3.5 w-3.5 accent-primary" checked={sc.projects.includes(p.root)} onChange={(e) => toggleProject(sc.id, p.root, e.target.checked)} />
                    <span className="truncate">{p.name}</span>
                    {other && <span className="truncate text-[10px] text-muted-foreground">in {other.name}</span>}
                  </label>
                )
              })}
            </div>
          </div>
        ))}
      </div>

      <div className="flex items-center gap-2">
        <Button variant="outline" onClick={addVault}>
          <Plus /> Add Obsidian vault
        </Button>
        <Button variant="ghost" onClick={add}>
          <Plus /> Add MCP memory
        </Button>
        <Button variant="ghost" onClick={() => void loadServers()} disabled={loading || !projectRoot}>
          {loading ? <Loader2 className="animate-spin" /> : <Check />} Test connection
        </Button>
        {!projectRoot && <span className="text-[11px] text-muted-foreground">Open a project to check servers</span>}
      </div>
    </div>
  )
}
