import { useEffect, useMemo, useState } from 'react'
import { Copy, FolderPlus, Import, Plus, Trash2, X } from 'lucide-react'
import type { AgentMode, ClaudeAccount, ConnectorStatus, Integration, IntegrationPolicy, McpSource, Workspace } from '@shared/types'
import { api, cn, uid } from '@/lib/utils'
import { useApp } from '@/store/app'
import { useCodexModels, useModels, useOpenCodeEntries } from '@/lib/models'
import { askConfirm, askText } from '@/components/PromptHost'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Badge } from '@/components/ui/badge'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'
import { ModesSection } from './ModesSection'
import { normalizeIntegration } from './integrations'

const TABS = ['General', 'Accounts', 'Integrations', 'Plugins & Skills', 'Modes'] as const
type Tab = (typeof TABS)[number]

const list = (s: string) => s.split(/[,\n]/).map((x) => x.trim()).filter(Boolean)
const POLICIES: { value: IntegrationPolicy; label: string }[] = [
  { value: 'onDemand', label: 'On demand — only on turns that need it' },
  { value: 'always', label: 'Always — every turn (costs context)' },
  { value: 'off', label: 'Off' }
]
const slug = (s: string) => s.toLowerCase().replace(/[^a-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '') || 'integration'

/** Workspaces group projects and own their integrations, accounts, plugins, skills and modes. */
export function WorkspacesSection({ projectRoot }: { projectRoot?: string }) {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const toast = useApp((s) => s.toast)
  const [all, setAll] = useState<Workspace[] | null>(null)
  const [selId, setSelId] = useState<string>('default')
  const [tab, setTab] = useState<Tab>('General')

  useEffect(() => {
    void api.workspaces.list().then((l) => {
      setAll(l)
      if (projectRoot) void api.workspaces.forProject(projectRoot).then((w) => setSelId(w.id))
    })
  }, [projectRoot])

  useAutoSave(all, async (l) => {
    try {
      await api.workspaces.save(l)
      await reloadConfig()
    } catch (e) {
      toast(String((e as Error).message ?? e), 'error')
    }
  })

  if (!all) return null
  const ws = all.find((w) => w.id === selId) ?? all[0]
  const update = (patch: Partial<Workspace>) => setAll((l) => l!.map((w) => (w.id === ws.id ? { ...w, ...patch } : w)))

  const add = async () => {
    const name = await askText('New workspace name')
    if (!name?.trim()) return
    const w: Workspace = { id: uid(), name: name.trim(), projects: [], integrations: [], plugins: [], skillDirs: [] }
    setAll([...all, w])
    setSelId(w.id)
  }
  const remove = async () => {
    if (ws.id === 'default' || !(await askConfirm('Delete', `Delete workspace "${ws.name}"? Its projects move to Default.`, 'Delete'))) return
    setAll(all.filter((w) => w.id !== ws.id))
    setSelId('default')
  }

  return (
    <div>
      <SectionTitle sub="A workspace groups projects and decides what their agents may use: MCP integrations, plugins, skills, modes, and the accounts processes run under. Changes are saved automatically.">Workspaces</SectionTitle>
      <div className="flex gap-5">
        <div className="w-44 shrink-0 space-y-1">
          {all.map((w) => (
            <button key={w.id} onClick={() => setSelId(w.id)} className={cn('flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px]', w.id === ws.id ? 'bg-accent' : 'hover:bg-accent/50')}>
              <span className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ background: w.color || 'hsl(var(--muted-foreground))' }} />
              <span className="min-w-0 flex-1 truncate">{w.name}</span>
              <span className="text-[11px] text-muted-foreground">{w.id === 'default' ? '' : w.projects.length}</span>
            </button>
          ))}
          <div className="flex gap-1 pt-2">
            <Button size="icon" variant="outline" title="Add workspace" onClick={add}><Plus /></Button>
            <Button size="icon" variant="outline" title="Delete workspace" disabled={ws.id === 'default'} onClick={remove}><Trash2 /></Button>
          </div>
        </div>

        <div className="min-w-0 flex-1">
          <div className="mb-4 flex gap-1 border-b border-border">
            {TABS.map((t) => (
              <button key={t} onClick={() => setTab(t)} className={cn('-mb-px border-b-2 px-3 py-1.5 text-[13px]', tab === t ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground')}>
                {t}
              </button>
            ))}
          </div>
          {tab === 'General' && <General ws={ws} all={all} update={update} setAll={setAll} projectRoot={projectRoot} />}
          {tab === 'Accounts' && <Accounts ws={ws} update={update} />}
          {tab === 'Integrations' && <Integrations ws={ws} update={update} projectRoot={projectRoot} />}
          {tab === 'Plugins & Skills' && <PluginsSkills ws={ws} update={update} />}
          {tab === 'Modes' && <WsModes ws={ws} update={update} projectRoot={projectRoot} />}
        </div>
      </div>
    </div>
  )
}

type Props = { ws: Workspace; update(p: Partial<Workspace>): void }

function General({ ws, all, update, setAll, projectRoot }: Props & { all: Workspace[]; setAll(f: (l: Workspace[] | null) => Workspace[] | null): void; projectRoot?: string }) {
  // A project belongs to one workspace: adding it here removes it elsewhere.
  const addProject = (p: string) =>
    setAll((l) => l!.map((w) => (w.id === ws.id ? { ...w, projects: [...w.projects.filter((x) => x !== p), p] } : { ...w, projects: w.projects.filter((x) => x !== p) })))
  const owner = projectRoot ? all.find((w) => w.projects.includes(projectRoot)) : undefined
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-[1fr_auto] gap-3">
        <Field label="Name">
          <Input value={ws.name} onChange={(e) => update({ name: e.target.value })} />
        </Field>
        <Field label="Color">
          <input type="color" className="h-8 w-12 cursor-pointer rounded border border-border bg-background" value={ws.color || '#6b7280'} onChange={(e) => update({ color: e.target.value })} />
        </Field>
      </div>
      <Field label="Projects" hint={ws.id === 'default' ? 'Projects that are not in another workspace belong to Default.' : 'A project belongs to one workspace; a folder also covers its subfolders.'}>
        <div className="space-y-1">
          {ws.projects.map((p) => (
            <div key={p} className="flex items-center gap-2 rounded border border-border px-2 py-1 text-[12px]">
              <span className="min-w-0 flex-1 truncate font-mono">{p}</span>
              <button className="text-muted-foreground hover:text-foreground" title="Remove" onClick={() => update({ projects: ws.projects.filter((x) => x !== p) })}><X className="h-3.5 w-3.5" /></button>
            </div>
          ))}
          <div className="flex gap-2 pt-1">
            {projectRoot && owner?.id !== ws.id && (
              <Button variant="outline" size="sm" onClick={() => addProject(projectRoot)}><Plus /> Add current project{owner ? ` (from ${owner.name})` : ''}</Button>
            )}
            <Button variant="outline" size="sm" onClick={async () => { const p = await api.app.pickFolder(); if (p) addProject(p) }}><FolderPlus /> Add folder…</Button>
          </div>
        </div>
      </Field>
    </div>
  )
}

function Accounts({ ws, update }: Props) {
  const toast = useApp((s) => s.toast)
  const [accounts, setAccounts] = useState<ClaudeAccount[] | null>(null)
  const [login, setLogin] = useState<string | null>(null)
  const [secretState, setSecretState] = useState<Record<string, boolean>>({})
  const [newSecret, setNewSecret] = useState({ name: '', value: '' })
  const load = () => void api.workspaces.claudeAccounts().then(setAccounts, () => setAccounts([]))
  useEffect(load, [])
  useEffect(() => {
    for (const n of ws.secrets ?? []) void api.workspaces.hasSecret(ws.id, n).then((ok) => setSecretState((s) => ({ ...s, [n]: ok })))
  }, [ws.id, ws.secrets])

  // Readable name as the title, the CLI id and the canonical id as the second line.
  const codexList = useCodexModels()
  const ocModels = useOpenCodeEntries().map((m) => ({ id: m.id, label: m.name, description: [m.id, m.canonical].filter(Boolean).join(' · ') }))
  const claudeModels = useModels((s) => s.list)
  const acc = accounts?.find((a) => a.id === (ws.claudeAccount ?? ''))
  const gh = ws.github ?? {}
  const envText = Object.entries(ws.env ?? {}).map(([k, v]) => `${k}=${v}`).join('\n')

  return (
    <div className="space-y-4">
      <div className="rounded-lg border border-border p-3">
        <div className="mb-2 text-[13px] font-medium">Claude account</div>
        <div className="flex gap-2">
          <Select
            className="flex-1"
            value={ws.claudeAccount ?? ''}
            onChange={(v) => update({ claudeAccount: v || undefined })}
            options={(accounts ?? [{ id: '', label: 'Shared login', loggedIn: true, configDir: '' } as ClaudeAccount]).map((a) => ({
              value: a.id,
              label: `${a.label}${a.email ? ` · ${a.email}` : ''}${a.loggedIn ? '' : ' · not logged in'}`
            }))}
          />
          <Button variant="outline" onClick={async () => {
            const label = await askText('Claude account name (e.g. Work)')
            if (!label?.trim()) return
            try {
              const r = await api.workspaces.addClaudeAccount(label)
              setLogin(r.loginCommand)
              update({ claudeAccount: r.account.id })
              load()
            } catch (e) {
              toast(String((e as Error).message ?? e), 'error')
            }
          }}><Plus /> Add account</Button>
        </div>
        <div className="mt-1 text-[11px] text-muted-foreground">
          Shared login = the one in ~/.claude. Another account gets its own CLAUDE_CONFIG_DIR, so its settings, MCP and history are separate too.
        </div>
        {(login || (acc && !acc.loggedIn && acc.id)) && (
          <div className="mt-2 rounded bg-background p-2 text-[12px]">
            <div className="mb-1 text-muted-foreground">Log in once in any terminal, then reopen this tab:</div>
            <div className="flex items-center gap-2">
              <code className="selectable min-w-0 flex-1 truncate font-mono">{login ?? `CLAUDE_CONFIG_DIR='${acc!.configDir}' claude /login`}</code>
              <Button size="icon" variant="ghost" title="Copy" onClick={() => void navigator.clipboard.writeText(login ?? `CLAUDE_CONFIG_DIR='${acc!.configDir}' claude /login`)}><Copy /></Button>
            </div>
          </div>
        )}
      </div>

      <div className="rounded-lg border border-border p-3">
        <div className="mb-2 text-[13px] font-medium">Models of this workspace</div>
        <div className="grid grid-cols-2 gap-3">
          {(['mid', 'light'] as const).map((tier) => {
            const backend = ws.models?.[tier === 'mid' ? 'midBackend' : 'lightBackend'] ?? 'claude'
            const key = tier === 'mid' ? 'midBackend' : 'lightBackend'
            const list = backend === 'opencode' ? ocModels : backend === 'codex' ? codexList.map((m) => ({ id: m.id, label: m.name ?? m.label ?? m.id, description: undefined })) : claudeModels
            return (
              <Field key={tier} label={tier === 'mid' ? 'Mid tier' : 'Light tier'} hint={backend === 'codex' ? 'Codex models (ChatGPT subscription; sign in with `codex login`)' : backend === 'opencode' ? 'Models reported by `opencode models`; key: OPENCODE_API_KEY (env or project .env)' : 'Empty = global default'}>
                <Select value={backend} onChange={(v) => update({ models: { ...ws.models, [key]: v as 'claude' | 'opencode' | 'codex', [tier]: undefined } })} options={[{ value: 'claude', label: 'Claude' }, { value: 'opencode', label: 'OpenCode' }, { value: 'codex', label: 'Codex' }]} />
                <Select className="mt-1.5" value={ws.models?.[tier] ?? ''} onChange={(v) => update({ models: { ...ws.models, [tier]: v || undefined } })} options={[{ value: '', label: backend === 'opencode' || backend === 'codex' ? 'Not chosen' : 'Default' }, ...list.map((m) => ({ value: m.id, label: m.label, description: m.description }))]} />
              </Field>
            )
          })}
        </div>
      </div>

      <div className="rounded-lg border border-border p-3">
        <div className="mb-2 text-[13px] font-medium">GitHub and git</div>
        <div className="grid grid-cols-2 gap-3">
          <Field label="gh config dir" hint="GH_CONFIG_DIR — run `gh auth login` with it set">
            <Input value={gh.ghConfigDir ?? ''} placeholder="~/.config/gh-work" onChange={(e) => update({ github: { ...gh, ghConfigDir: e.target.value || undefined } })} />
          </Field>
          <Field label="SSH key" hint="GIT_SSH_COMMAND uses only this key">
            <Input value={gh.sshKey ?? ''} placeholder="~/.ssh/id_work" onChange={(e) => update({ github: { ...gh, sshKey: e.target.value || undefined } })} />
          </Field>
          <Field label="Git user name">
            <Input value={gh.gitName ?? ''} onChange={(e) => update({ github: { ...gh, gitName: e.target.value || undefined } })} />
          </Field>
          <Field label="Git email" hint="Via GIT_CONFIG_GLOBAL; your ~/.gitconfig is still included">
            <Input value={gh.gitEmail ?? ''} onChange={(e) => update({ github: { ...gh, gitEmail: e.target.value || undefined } })} />
          </Field>
        </div>
      </div>

      <div className="rounded-lg border border-border p-3">
        <div className="mb-2 text-[13px] font-medium">Google</div>
        <Field label="Credentials file" hint="GOOGLE_APPLICATION_CREDENTIALS">
          <Input value={ws.google?.credentialsPath ?? ''} placeholder="~/keys/work-sa.json" onChange={(e) => update({ google: { credentialsPath: e.target.value || undefined } })} />
        </Field>
      </div>

      <div className="rounded-lg border border-border p-3">
        <div className="mb-1 text-[13px] font-medium">Secrets</div>
        <div className="mb-2 text-[11px] text-muted-foreground">Stored in the macOS Keychain, passed as env variables to this workspace&apos;s agents and terminals. Never written to config files.</div>
        <div className="space-y-1">
          {(ws.secrets ?? []).map((n) => (
            <div key={n} className="flex items-center gap-2 text-[12px]">
              <span className="flex-1 font-mono">{n}</span>
              {secretState[n] === false ? <Badge variant="destructive">missing in Keychain</Badge> : <Badge variant="success">in Keychain</Badge>}
              <button className="text-muted-foreground hover:text-foreground" title="Delete" onClick={async () => {
                await api.workspaces.deleteSecret(ws.id, n).catch(() => {})
                update({ secrets: (ws.secrets ?? []).filter((x) => x !== n) })
              }}><Trash2 className="h-3.5 w-3.5" /></button>
            </div>
          ))}
        </div>
        <div className="mt-2 flex gap-2">
          <Input className="w-48 font-mono" placeholder="NAME" value={newSecret.name} onChange={(e) => setNewSecret({ ...newSecret, name: e.target.value.toUpperCase() })} />
          <Input className="flex-1" type="password" placeholder="value" value={newSecret.value} onChange={(e) => setNewSecret({ ...newSecret, value: e.target.value })} />
          <Button variant="outline" disabled={!newSecret.name || !newSecret.value} onClick={async () => {
            try {
              await api.workspaces.setSecret(ws.id, newSecret.name, newSecret.value)
              update({ secrets: [...(ws.secrets ?? []).filter((x) => x !== newSecret.name), newSecret.name] })
              setNewSecret({ name: '', value: '' })
            } catch (e) {
              toast(String((e as Error).message ?? e), 'error')
            }
          }}>Save</Button>
        </div>
      </div>

      <Field label="Environment" hint="KEY=value per line, not secret (use Secrets for tokens)">
        <Textarea className="min-h-[70px] font-mono text-[12px]" defaultValue={envText} key={ws.id} onBlur={(e) => {
          const env: Record<string, string> = {}
          for (const l of e.target.value.split('\n')) {
            const i = l.indexOf('=')
            if (i > 0) env[l.slice(0, i).trim()] = l.slice(i + 1).trim()
          }
          update({ env })
        }} />
      </Field>
    </div>
  )
}

function Integrations({ ws, update, projectRoot }: Props & { projectRoot?: string }) {
  const [sources, setSources] = useState<McpSource[]>([])
  useEffect(() => void api.workspaces.mcpSources(projectRoot ?? '').then((s) => setSources(s ?? []), () => {}), [projectRoot])
  const set = (id: string, patch: Partial<Integration>) => update({ integrations: ws.integrations.map((i) => (i.id === id ? { ...i, ...patch } : i)) })
  const add = (name: string, server: Record<string, unknown>) => {
    let id = slug(name)
    while (ws.integrations.some((i) => i.id === id)) id += '-2'
    update({ integrations: [...ws.integrations, { id, label: name, server, summary: '', policy: 'onDemand', triggers: { keywords: [name.toLowerCase()], urls: [], files: [] } }] })
  }
  const importable = sources.filter((s) => !ws.integrations.some((i) => i.id === slug(s.name)))
  return (
    <div className="space-y-3">
      <div className="text-[12px] text-muted-foreground">
        Nothing is loaded by default. <b>On demand</b> integrations connect only for a turn whose text matches their triggers (or @id), or when the agent asks for one
        from the short catalog — then the turn resumes with it. <b>Always</b> loads it on every turn.
      </div>
      <div className="flex gap-2">
        <Button variant="outline" size="sm" onClick={() => add('new', { command: '', args: [] })}><Plus /> Add MCP server</Button>
        {importable.length > 0 && (
          <Select
            className="w-72"
            value=""
            placeholder="Import from Claude Code…"
            onChange={(v) => {
              const s = importable.find((x) => `${x.source}:${x.name}` === v)
              if (s) add(s.name, s.server)
            }}
            options={importable.map((s) => ({ value: `${s.source}:${s.name}`, label: `${s.name} (${s.source})` }))}
          />
        )}
      </div>
      {(ws.integrations ?? []).map((raw) => normalizeIntegration(raw)).map((i, idx) => (
        // Keyed by position, not i.id: the Id field below edits i.id live, and keying by it would
        // remount this card (and drop focus) on every keystroke.
        <IntegrationCard key={idx} wsId={ws.id} i={i} set={(p) => set(i.id, p)} remove={() => update({ integrations: ws.integrations.filter((x) => x.id !== i.id) })} />
      ))}
    </div>
  )
}

const STATE_LABEL: Record<ConnectorStatus['state'], [string, 'default' | 'outline' | 'success' | 'warning' | 'destructive']> = {
  stopped: ['Not started', 'outline'],
  starting: ['Starting…', 'default'],
  running: ['Running · sign-in not verified', 'warning'],
  ok: ['Working', 'success'],
  'needs-auth': ['Sign-in required', 'warning'],
  error: ['Error', 'destructive']
}

/** Live status of a connector in the IDE's long-lived connector process, with Check / Sign in. */
function ConnectorStatusBar({ wsId, id }: { wsId: string; id: string }) {
  const [st, setSt] = useState<ConnectorStatus | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const toast = useApp((s) => s.toast)
  useEffect(() => {
    api.integrations.statuses(wsId).then((l) => setSt(l.find((x) => x.id === id) ?? null), () => {})
    return api.on.integrations((e) => {
      if (e.workspace === wsId && e.id === id) setSt(e)
    })
  }, [wsId, id])
  const run = async (name: 'check' | 'signIn' | 'restart') => {
    setBusy(name)
    try {
      setSt(await api.integrations[name](wsId, id))
    } catch (e) {
      toast((e as Error).message, 'error')
    } finally {
      setBusy(null)
    }
  }
  if (!st) return null
  if (!st.managed) return <div className="text-[11px] text-muted-foreground">{st.detail}</div>
  const [label, variant] = STATE_LABEL[st.state]
  return (
    <div className="space-y-1 rounded-md bg-muted/40 p-2">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant={variant}>{label}</Badge>
        {st.tools > 0 && <span className="text-[11px] text-muted-foreground">{st.tools} tools</span>}
        <div className="ml-auto flex gap-1">
          <Button size="sm" variant="ghost" disabled={!!busy} onClick={() => run('check')}>{busy === 'check' ? 'Checking…' : 'Check'}</Button>
          {st.state === 'needs-auth' && (
            <Button size="sm" disabled={!!busy} onClick={() => run('signIn')}>{busy === 'signIn' ? 'Opening…' : 'Sign in'}</Button>
          )}
          {st.state === 'needs-auth' && st.authUrl && (
            <Button size="sm" variant="ghost" onClick={() => api.app.openExternal(st.authUrl!)}>Open link again</Button>
          )}
          <Button size="sm" variant="ghost" disabled={!!busy} onClick={() => run('restart')}>{busy === 'restart' ? 'Restarting…' : 'Restart'}</Button>
        </div>
      </div>
      {st.detail && <div className="whitespace-pre-wrap break-words font-mono text-[11px] text-muted-foreground">{st.detail}</div>}
    </div>
  )
}

function IntegrationCard({ wsId, i, set, remove }: { wsId: string; i: Integration; set(p: Partial<Integration>): void; remove(): void }) {
  const [json, setJson] = useState(() => JSON.stringify(i.server, null, 2))
  const [err, setErr] = useState<string | null>(null)
  const [probeArgs, setProbeArgs] = useState(() => JSON.stringify(i.probe?.args ?? {}))
  const [probeErr, setProbeErr] = useState<string | null>(null)
  return (
    <div className="space-y-3 rounded-lg border border-border p-3">
      <ConnectorStatusBar wsId={wsId} id={i.id} />
      <div className="grid grid-cols-[180px_1fr_1.4fr_auto] items-start gap-2">
        <Field label="Id" hint="@id in a message">
          <Input className="font-mono" value={i.id} onChange={(e) => set({ id: slug(e.target.value) })} />
        </Field>
        <Field label="Label">
          <Input value={i.label} onChange={(e) => set({ label: e.target.value })} />
        </Field>
        <Field label="Policy">
          <Select value={i.policy} onChange={(v) => set({ policy: v as IntegrationPolicy })} options={POLICIES} />
        </Field>
        <Button size="icon" variant="ghost" className="mt-[22px] h-8" title="Remove" onClick={remove}><Trash2 /></Button>
      </div>
      <Field label="Summary" hint="One line the agent sees in the catalog; say when it is needed">
        <Input value={i.summary} placeholder="Figma designs: frames, components, styles" onChange={(e) => set({ summary: e.target.value })} />
      </Field>
      <div className="grid grid-cols-3 items-start gap-2">
        <Field label="Keywords" hint="Comma-separated; /regex/ allowed">
          <Input value={i.triggers.keywords.join(', ')} onChange={(e) => set({ triggers: { ...i.triggers, keywords: list(e.target.value) } })} />
        </Field>
        <Field label="URLs" hint="Substrings, e.g. figma.com">
          <Input value={i.triggers.urls.join(', ')} onChange={(e) => set({ triggers: { ...i.triggers, urls: list(e.target.value) } })} />
        </Field>
        <Field label="Files" hint="Globs, e.g. *.fig">
          <Input value={i.triggers.files.join(', ')} onChange={(e) => set({ triggers: { ...i.triggers, files: list(e.target.value) } })} />
        </Field>
      </div>
      <Field label="Allowed tools" hint="Optional: tool names of this server; empty = all">
        <Input value={(i.tools ?? []).join(', ')} onChange={(e) => set({ tools: list(e.target.value) })} />
      </Field>
      <div className="grid grid-cols-[1fr_1.6fr] items-start gap-2">
        <Field label="Probe tool" hint="Read-only tool the IDE calls to verify the connector (sign-in included)">
          <Input className="font-mono" value={i.probe?.tool ?? ''} placeholder="list_drive_items" onChange={(e) => set({ probe: e.target.value.trim() ? { tool: e.target.value.trim(), args: i.probe?.args } : undefined })} />
        </Field>
        <Field label="Probe arguments" hint="JSON object">
          <Input
            className="font-mono"
            value={probeArgs}
            onChange={(e) => {
              setProbeArgs(e.target.value)
              try {
                const v = e.target.value.trim() ? JSON.parse(e.target.value) : {}
                if (!v || typeof v !== 'object' || Array.isArray(v)) throw new Error('must be an object')
                setProbeErr(null)
                if (i.probe?.tool) set({ probe: { tool: i.probe.tool, args: v } })
              } catch (x) {
                setProbeErr((x as Error).message)
              }
            }}
          />
          {probeErr && <div className="text-[11px] text-destructive">{probeErr}</div>}
        </Field>
      </div>
      <Field label="Server" hint='As in .mcp.json: {"command": "...", "args": [...], "env": {...}} or {"type": "http", "url": "..."}'>
        <Textarea
          className="min-h-[90px] font-mono text-[12px]"
          value={json}
          onChange={(e) => {
            setJson(e.target.value)
            try {
              const v = JSON.parse(e.target.value)
              if (!v || typeof v !== 'object' || Array.isArray(v)) throw new Error('must be an object')
              setErr(null)
              set({ server: v })
            } catch (x) {
              setErr((x as Error).message)
            }
          }}
        />
        {err && <div className="text-[11px] text-destructive">{err}</div>}
      </Field>
    </div>
  )
}

function PluginsSkills({ ws, update }: Props) {
  const [installed, setInstalled] = useState<string[]>([])
  useEffect(() => void api.workspaces.installedPlugins().then(setInstalled, () => {}), [])
  return (
    <div className="space-y-4">
      <div className="rounded-lg border border-border p-3">
        <div className="mb-1 text-[13px] font-medium">Plugins</div>
        <div className="mb-2 text-[11px] text-muted-foreground">All Claude Code plugins are off for agents unless enabled here. Their hooks and agents load on every turn.</div>
        {installed.length === 0 && <div className="text-[12px] text-muted-foreground">No plugins installed.</div>}
        {installed.map((p) => (
          <div key={p} className="flex items-center justify-between py-1 text-[12px]">
            <span className="font-mono">{p}</span>
            <Switch checked={ws.plugins.includes(p)} onCheckedChange={(v) => update({ plugins: v ? [...ws.plugins, p] : ws.plugins.filter((x) => x !== p) })} />
          </div>
        ))}
      </div>
      <Field label="Skill folders" hint="One per line: a skill folder (with SKILL.md) or a folder of skills. Used only by modes with “Skills” on; such modes also see Claude Code's built-in skills, because the CLI cannot filter them one by one.">
        <Textarea className="min-h-[80px] font-mono text-[12px]" defaultValue={ws.skillDirs.join('\n')} key={ws.id} onBlur={(e) => update({ skillDirs: list(e.target.value) })} />
      </Field>
    </div>
  )
}

function WsModes({ ws, update, projectRoot }: Props & { projectRoot?: string }) {
  const scope = useMemo(() => ({ workspaceId: ws.id, modes: ws.modes, onChange: (m: AgentMode[] | undefined) => update({ modes: m }) }), [ws.id, ws.modes, update])
  if (!ws.modes)
    return (
      <div className="space-y-3 text-[13px]">
        <div className="text-muted-foreground">This workspace uses the global modes (Settings → Agent Modes).</div>
        <Button
          variant="outline"
          onClick={async () =>
            // References, not copies: every mode follows its global source live; only what is
            // changed here is stored (as overrides).
            update({ modes: (await api.settings.getModes()).map((m) => ({ id: m.id, extends: { workspaceId: 'global', modeId: m.id }, overrides: {} }) as unknown as AgentMode) })
          }
        >
          <Import /> Use own modes (inherit the global ones)
        </Button>
      </div>
    )
  return (
    <div className="space-y-3">
      <div className="flex justify-end">
        <Button variant="ghost" size="sm" onClick={async () => (await askConfirm('Global modes', 'Drop this workspace’s own modes and use the global ones?', 'Use global')) && update({ modes: undefined })}>Use global modes</Button>
      </div>
      <ModesSection projectRoot={projectRoot} scope={scope} />
    </div>
  )
}
