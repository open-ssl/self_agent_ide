import { useEffect, useMemo, useState } from 'react'
import { AlertTriangle, CheckCircle2, Loader2, Plus, RefreshCw, Store, Trash2 } from 'lucide-react'
import type { McpAddRequest, McpServer } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { bus } from '@/lib/bus'
import { useApp } from '@/store/app'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { askConfirm } from '@/components/PromptHost'

const GROUPS: { id: string; label: string }[] = [
  { id: 'user', label: 'User' },
  { id: 'project', label: 'Project' },
  { id: 'local', label: 'Local' },
  { id: 'claude.ai', label: 'claude.ai' },
  { id: 'plugin', label: 'Plugins' },
  { id: 'workspace', label: 'Workspace integrations' },
  { id: 'other', label: 'Other' }
]
const EDITABLE = new Set(['user', 'project', 'local'])

/** Ready-made connectors. Values are templates: fill the placeholders before adding. */
export interface CatalogItem {
  id: string
  name: string
  description: string
  transport: McpAddRequest['transport']
  target: string
  /** Env (stdio) or headers (http/sse) lines, one per line, with placeholders to fill. */
  extra?: string
  /** Remote servers that log in through the browser (OAuth). */
  oauth?: boolean
}

export const CATALOG: CatalogItem[] = [
  { id: 'atlassian', name: 'Jira & Confluence', description: 'Atlassian Cloud: issues, boards, pages (OAuth)', transport: 'sse', target: 'https://mcp.atlassian.com/v1/sse', oauth: true },
  { id: 'github', name: 'GitHub', description: 'Repos, issues, pull requests', transport: 'http', target: 'https://api.githubcopilot.com/mcp/', extra: 'Authorization: Bearer <GITHUB_TOKEN>' },
  { id: 'linear', name: 'Linear', description: 'Issues and projects (OAuth)', transport: 'sse', target: 'https://mcp.linear.app/sse', oauth: true },
  { id: 'notion', name: 'Notion', description: 'Pages and databases (OAuth)', transport: 'http', target: 'https://mcp.notion.com/mcp', oauth: true },
  { id: 'sentry', name: 'Sentry', description: 'Errors and performance issues (OAuth)', transport: 'http', target: 'https://mcp.sentry.dev/mcp', oauth: true },
  { id: 'context7', name: 'Context7', description: 'Up-to-date library documentation', transport: 'http', target: 'https://mcp.context7.com/mcp' },
  { id: 'playwright', name: 'Playwright', description: 'Drive a browser: open pages, click, screenshot', transport: 'stdio', target: 'npx -y @playwright/mcp@latest' },
  { id: 'postgres', name: 'PostgreSQL', description: 'Read-only SQL over a database URL', transport: 'stdio', target: 'npx -y @modelcontextprotocol/server-postgres postgresql://user:pass@localhost:5432/db' },
  { id: 'filesystem', name: 'Filesystem', description: 'Files in folders you allow', transport: 'stdio', target: 'npx -y @modelcontextprotocol/server-filesystem /path/to/folder' },
  { id: 'asana', name: 'Asana', description: 'Tasks and projects (OAuth)', transport: 'sse', target: 'https://mcp.asana.com/sse', oauth: true },
  { id: 'figma', name: 'Figma', description: 'Design files and Dev Mode context (OAuth)', transport: 'http', target: 'https://mcp.figma.com/mcp', oauth: true },
  { id: 'canva', name: 'Canva', description: 'Designs and brand assets (OAuth)', transport: 'http', target: 'https://mcp.canva.com/mcp', oauth: true },
  { id: 'stripe', name: 'Stripe', description: 'Payments, customers, invoices (OAuth)', transport: 'http', target: 'https://mcp.stripe.com', oauth: true },
  { id: 'paypal', name: 'PayPal', description: 'Payments and invoices (OAuth)', transport: 'sse', target: 'https://mcp.paypal.com/sse', oauth: true },
  { id: 'square', name: 'Square', description: 'Payments and catalog (OAuth)', transport: 'sse', target: 'https://mcp.squareup.com/sse', oauth: true },
  { id: 'vercel', name: 'Vercel', description: 'Deployments, projects, logs (OAuth)', transport: 'http', target: 'https://mcp.vercel.com', oauth: true },
  { id: 'supabase', name: 'Supabase', description: 'Databases, tables, migrations (OAuth)', transport: 'http', target: 'https://mcp.supabase.com/mcp', oauth: true },
  { id: 'cloudflare-docs', name: 'Cloudflare Docs', description: 'Cloudflare documentation search', transport: 'http', target: 'https://docs.mcp.cloudflare.com/mcp' },
  { id: 'huggingface', name: 'Hugging Face', description: 'Models, datasets, Spaces (OAuth)', transport: 'http', target: 'https://huggingface.co/mcp', oauth: true },
  { id: 'intercom', name: 'Intercom', description: 'Conversations and contacts (OAuth)', transport: 'http', target: 'https://mcp.intercom.com/mcp', oauth: true },
  { id: 'monday', name: 'monday.com', description: 'Boards and items (OAuth)', transport: 'sse', target: 'https://mcp.monday.com/sse', oauth: true },
  { id: 'webflow', name: 'Webflow', description: 'Sites, CMS collections (OAuth)', transport: 'sse', target: 'https://mcp.webflow.com/sse', oauth: true },
  { id: 'obsidian', name: 'Obsidian', description: 'Notes through the Local REST API plugin', transport: 'stdio', target: 'uvx mcp-obsidian', extra: 'OBSIDIAN_API_KEY=<key from the plugin settings>\nOBSIDIAN_HOST=127.0.0.1\nOBSIDIAN_PORT=27124' }
]

/** Cached per project so reopening shows the last list at once (then refreshes). */
const cache = new Map<string, McpServer[]>()

export function StatusBadge({ status }: { status: McpServer['status'] }) {
  const map = {
    connected: ['✓ Connected', 'bg-success/20 text-success'],
    'needs-auth': ['Needs auth', 'bg-yellow-500/20 text-yellow-400'],
    failed: ['✕ Failed', 'bg-destructive/20 text-destructive'],
    unknown: ['Unknown', 'bg-muted text-muted-foreground']
  } as const
  const [text, cls] = map[status] ?? map.unknown
  return <span className={cn('w-[112px] shrink-0 rounded-md px-2 py-0.5 text-center text-[12px] font-medium', cls)}>{text}</span>
}

/** MCP servers of the current project (`/mcp`): health, add, remove — via the claude CLI. */
export function McpDialog() {
  const [root, setRoot] = useState<string | null>(null)
  useEffect(
    () =>
      bus.on('openMcp', (p) => {
        const r = (p.root as string) || useApp.getState().spaces.find((s) => s.id === useApp.getState().activeSpaceId)?.root
        if (r) setRoot(r)
      }),
    []
  )
  return (
    <Dialog open={!!root} onOpenChange={(o) => !o && setRoot(null)}>
      {root && (
        <DialogContent className="flex max-h-[85vh] w-[600px] flex-col p-0">
          <DialogTitle className="px-5 pb-1 pt-5 text-[17px] font-semibold">MCP servers</DialogTitle>
          <McpManager root={root} />
        </DialogContent>
      )}
    </Dialog>
  )
}

type Probe = { state: 'checking' } | { state: 'ok' } | { state: 'bad'; detail: string }

/**
 * Connector list with live status, a deeper "Test" (dials what the server talks to, e.g. the
 * Obsidian REST API behind mcp-obsidian), remove, add by hand or from the catalog.
 */
export function McpManager({ root, showCatalog = true }: { root: string; showCatalog?: boolean }) {
  const toast = useApp((s) => s.toast)
  const [list, setList] = useState<McpServer[] | null>(cache.get(root) ?? null)
  const [loading, setLoading] = useState(false)
  const [q, setQ] = useState('')
  const [adding, setAdding] = useState<CatalogItem | 'blank' | null>(null)
  const [probes, setProbes] = useState<Record<string, Probe>>({})
  const [busy, setBusy] = useState<string | null>(null)
  const [catQ, setCatQ] = useState('')

  const probe = (name: string) => {
    setProbes((p) => ({ ...p, [name]: { state: 'checking' } }))
    void api.mcp.probe(root, name).then(
      (r) => setProbes((p) => ({ ...p, [name]: r.ok ? { state: 'ok' } : { state: 'bad', detail: r.detail || 'not reachable' } })),
      (e) => setProbes((p) => ({ ...p, [name]: { state: 'bad', detail: errMsg(e) } }))
    )
  }

  const load = async () => {
    setLoading(true)
    try {
      const l = await api.mcp.list(root)
      cache.set(root, l)
      setList(l)
      // "Connected" only means the process started; check what configurable servers talk to.
      l.filter((s) => EDITABLE.has(s.group) && s.status === 'connected').forEach((s) => probe(s.name))
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => void load(), [root]) // eslint-disable-line react-hooks/exhaustive-deps

  const groups = useMemo(() => {
    const n = q.toLowerCase()
    const shown = (list ?? []).filter((s) => !n || s.name.toLowerCase().includes(n) || s.target.toLowerCase().includes(n))
    return GROUPS.map((g) => ({ ...g, items: shown.filter((s) => (GROUPS.some((x) => x.id === s.group) ? s.group : 'other') === g.id) })).filter((g) => g.items.length)
  }, [list, q])

  const remove = async (s: McpServer) => {
    if (!(await askConfirm('Remove connector', `Remove "${s.name}" from the ${s.group} configuration?`, 'Remove'))) return
    try {
      await api.mcp.remove(root, s.name, s.group)
      toast(`Removed ${s.name}`)
      await load()
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  const installed = new Set((list ?? []).map((s) => s.name))

  /** Runs one GUI action (sign-in, plugin toggle, one-click connect) with a spinner on its button. */
  const act = async (key: string, fn: () => Promise<void>, done?: string) => {
    setBusy(key)
    try {
      await fn()
      if (done) toast(done)
      await load()
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      setBusy(null)
    }
  }
  const signIn = (name: string) => act(`login:${name}`, () => api.mcp.login(root, name), `Signed in to ${name}`)
  // OAuth catalog entries need no form: add for the user, then open the browser sign-in.
  const connect = (c: CatalogItem) =>
    act(`add:${c.id}`, async () => {
      await api.mcp.add(root, { name: c.id, transport: c.transport, target: c.target, args: [], env: [], headers: [], scope: 'user' })
      await api.mcp.login(root, c.id)
    }, `Connected ${c.name}`)
  const catalog = CATALOG.filter((c) => !catQ || `${c.name} ${c.description}`.toLowerCase().includes(catQ.toLowerCase()))

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-2 px-5 pt-2">
        <Input autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder="Filter connectors…" />
        <Button variant="outline" size="icon" title="Check again" onClick={() => void load()} disabled={loading}>
          {loading ? <Loader2 className="animate-spin" /> : <RefreshCw />}
        </Button>
      </div>
      <div className="min-h-0 flex-1 space-y-4 overflow-auto px-5 py-4">
        {!list && (
          <div className="flex items-center gap-2 text-[13px] text-muted-foreground">
            <Loader2 className="h-4 w-4 animate-spin" /> Checking connectors…
          </div>
        )}
        {list && !groups.length && <div className="text-[13px] text-muted-foreground">No connectors{q ? ` match “${q}”` : ''}</div>}
        {groups.map((g) => (
          <div key={g.id}>
            <div className="mb-2 text-[13px] font-semibold text-muted-foreground">
              {g.label} ({g.items.length})
            </div>
            <div className="space-y-2">
              {g.items.map((s) => {
                const pr = probes[s.name]
                return (
                  <div key={s.name} className="group rounded-lg border border-border px-3.5 py-2.5">
                    <div className="flex items-center gap-3">
                      <div className="min-w-0 flex-1">
                        <div className="truncate font-mono text-[13px]">{s.name}</div>
                        <div className="truncate text-[11px] text-muted-foreground" title={s.target}>
                          {s.type ? `${s.type} · ` : ''}
                          {s.target}
                        </div>
                      </div>
                      {pr?.state === 'bad' && s.status === 'connected' ? (
                        <span className="w-[112px] shrink-0 rounded-md bg-yellow-500/20 px-2 py-0.5 text-center text-[12px] font-medium text-yellow-400" title={pr.detail}>
                          ⚠ Backend down
                        </span>
                      ) : (
                        <StatusBadge status={s.status} />
                      )}
                      {/* Fixed-width action slot keeps every badge aligned. */}
                      <div className="flex w-[140px] shrink-0 items-center justify-end gap-0.5">
                        <button title="Test connection" className="rounded px-1.5 py-1 text-[12px] text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => probe(s.name)}>
                          {pr?.state === 'checking' ? <Loader2 className="h-4 w-4 animate-spin" /> : 'Test'}
                        </button>
                        {s.group === 'plugin' && (
                          <button title="Disable the plugin that provides this server" className="rounded px-1.5 py-1 text-[12px] text-muted-foreground hover:bg-accent hover:text-foreground" disabled={!!busy} onClick={() => void act(`plugin:${s.name}`, () => api.mcp.setPlugin(s.name, false), `Disabled plugin of ${s.name}`)}>
                            {busy === `plugin:${s.name}` ? <Loader2 className="h-4 w-4 animate-spin" /> : 'Disable'}
                          </button>
                        )}
                        {EDITABLE.has(s.group) && (
                          <button title="Remove connector" className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => void remove(s)}>
                            <Trash2 className="h-4 w-4" />
                          </button>
                        )}
                      </div>
                    </div>
                    {pr && pr.state !== 'checking' && (
                      <div className={cn('mt-1.5 flex items-start gap-1.5 text-[12px]', pr.state === 'ok' ? 'text-success' : 'text-yellow-400')}>
                        {pr.state === 'ok' ? <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0" /> : <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />}
                        {pr.state === 'ok' ? 'Test passed: the server and what it talks to answer' : pr.detail}
                      </div>
                    )}
                    {s.status === 'needs-auth' && (
                      <div className="mt-1.5 flex items-center gap-2 text-[12px] text-yellow-400">
                        <span className="flex-1">Sign in once in the browser to use this connector.</span>
                        <Button size="sm" disabled={!!busy} onClick={() => void signIn(s.name)}>
                          {busy === `login:${s.name}` ? <><Loader2 className="animate-spin" /> Waiting for the browser…</> : 'Sign in'}
                        </Button>
                      </div>
                    )}
                  </div>
                )
              })}
            </div>
          </div>
        ))}

        {adding ? (
          <AddServer key={adding === 'blank' ? 'blank' : adding.id} root={root} preset={adding === 'blank' ? undefined : adding} onDone={() => (setAdding(null), void load())} onCancel={() => setAdding(null)} />
        ) : (
          <Button variant="outline" className="w-full" onClick={() => setAdding('blank')}>
            <Plus /> Add connector manually
          </Button>
        )}

        {showCatalog && (
          <div>
            <div className="mb-2 flex items-center gap-1.5 text-[13px] font-semibold text-muted-foreground">
              <Store className="h-4 w-4" /> Catalog
            </div>
            <Input className="mb-2" value={catQ} onChange={(e) => setCatQ(e.target.value)} placeholder="Search the catalog (Jira, Figma, Stripe…)" />
            <div className="grid grid-cols-[repeat(auto-fill,minmax(220px,1fr))] gap-2">
              {catalog.map((c) => {
                const has = installed.has(c.id)
                return (
                  <div key={c.id} className="flex flex-col rounded-lg border border-border p-3">
                    <div className="flex items-center gap-2">
                      <span className="flex-1 text-[13px] font-medium">{c.name}</span>
                      <span className="rounded bg-muted px-1.5 text-[10px] uppercase text-muted-foreground">{c.transport}</span>
                    </div>
                    <div className="mt-1 flex-1 text-[12px] text-muted-foreground">{c.description}</div>
                    {c.oauth && !has ? (
                      <Button size="sm" variant="outline" className="mt-2 self-start" disabled={!!busy} onClick={() => void connect(c)}>
                        {busy === `add:${c.id}` ? <><Loader2 className="animate-spin" /> Waiting for the browser…</> : 'Connect'}
                      </Button>
                    ) : (
                      <Button size="sm" variant={has ? 'ghost' : 'outline'} className="mt-2 self-start" disabled={has} onClick={() => setAdding(c)}>
                        {has ? 'Installed' : 'Add…'}
                      </Button>
                    )}
                  </div>
                )
              })}
            </div>
            <div className="mt-2 text-[11px] text-muted-foreground">“Connect” adds an OAuth connector and opens the browser to sign in; “Add…” entries need keys. claude.ai connectors (Claude Docs, Google Drive) are managed in your claude.ai account.</div>
          </div>
        )}
      </div>
      <div className="border-t border-border px-5 py-2.5 text-[11px] text-muted-foreground">
        Status comes from the agent CLI; “Test” also checks the service behind the server. Changes apply to the next agent message.
      </div>
    </div>
  )
}

const lines = (s: string) => s.split('\n').map((x) => x.trim()).filter(Boolean)

function AddServer({ root, preset, onDone, onCancel }: { root: string; preset?: CatalogItem; onDone(): void; onCancel(): void }) {
  const toast = useApp((s) => s.toast)
  const [r, setR] = useState<McpAddRequest>({ name: preset?.id ?? '', transport: preset?.transport ?? 'stdio', target: preset?.target ?? '', args: [], env: [], headers: [], scope: 'user' })
  const [extra, setExtra] = useState(preset?.extra ?? '')
  const [busy, setBusy] = useState(false)
  const remote = r.transport !== 'stdio'
  const placeholders = /<[^>]+>/.test(r.target + extra)
  const submit = async () => {
    setBusy(true)
    try {
      // Command line: first word is the command, the rest are arguments.
      const [cmd, ...rest] = remote ? [r.target] : r.target.trim().split(/\s+/)
      await api.mcp.add(root, { ...r, target: cmd, args: rest, env: remote ? [] : lines(extra), headers: remote ? lines(extra) : [] })
      toast(`Added ${r.name}${preset?.oauth ? ' — log in once through `claude` → /mcp' : ''}`)
      onDone()
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="space-y-2.5 rounded-lg border border-primary/40 p-3">
      <div className="text-[13px] font-medium">{preset ? `Add ${preset.name}` : 'Add connector'}</div>
      <div className="grid grid-cols-2 gap-2">
        <Input autoFocus placeholder="Name (e.g. jira)" value={r.name} onChange={(e) => setR({ ...r, name: e.target.value.trim() })} />
        <Select
          value={r.scope}
          onChange={(v) => setR({ ...r, scope: v as McpAddRequest['scope'] })}
          options={[
            { value: 'user', label: 'User — all your projects' },
            { value: 'project', label: 'Project — shared via .mcp.json' },
            { value: 'local', label: 'Local — this project, only you' }
          ]}
        />
      </div>
      <Select
        value={r.transport}
        onChange={(v) => setR({ ...r, transport: v as McpAddRequest['transport'] })}
        options={[
          { value: 'stdio', label: 'stdio — runs a local command' },
          { value: 'http', label: 'http — remote server URL' },
          { value: 'sse', label: 'sse — remote server URL (legacy)' }
        ]}
      />
      <Input placeholder={remote ? 'https://example.com/mcp' : 'Command with arguments, e.g. uvx mcp-obsidian'} value={r.target} onChange={(e) => setR({ ...r, target: e.target.value })} className="font-mono" />
      <textarea
        className="h-20 w-full resize-none rounded-md border border-input bg-background px-2.5 py-1.5 font-mono text-[12px] outline-none"
        placeholder={remote ? 'Headers, one per line: Authorization: Bearer …' : 'Environment, one per line: API_KEY=…'}
        value={extra}
        onChange={(e) => setExtra(e.target.value)}
      />
      {placeholders && <div className="text-[12px] text-yellow-400">Replace the &lt;placeholders&gt; with your values.</div>}
      {preset?.oauth && <div className="text-[12px] text-muted-foreground">This service logs in through the browser: after adding, run `claude` in a terminal and use /mcp once.</div>}
      <div className="flex justify-end gap-2">
        <Button variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button disabled={busy || !r.name || !r.target.trim() || placeholders} onClick={() => void submit()}>
          {busy && <Loader2 className="animate-spin" />} Add
        </Button>
      </div>
    </div>
  )
}
