import { useEffect, useState } from 'react'
import { RefreshCw } from 'lucide-react'
import type { AppSettings, ProviderInfo, ProviderUsage, UsagePeriod } from '@shared/types'
import { api, errMsg, fmtTokens } from '@/lib/utils'
import { reloadCatalog, useCodexModels } from '@/lib/models'

const spendLine = (p: UsagePeriod) => `${p.prompts} prompts · ${fmtTokens(p.tokensIn + p.tokensOut)} tokens · $${p.costUSD.toFixed(2)}`
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Select } from '@/components/ui/select'
import { Badge } from '@/components/ui/badge'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

export function ProvidersSection() {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const toast = useApp((s) => s.toast)
  const [list, setList] = useState<ProviderInfo[]>([])
  const [s, setS] = useState<AppSettings | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [ocKey, setOcKey] = useState('')
  const [usage, setUsage] = useState<ProviderUsage[]>([])
  const spend = (id: string) => usage.find((u) => u.id === id)?.usage
  const root = useApp((st) => st.spaces.find((x) => x.id === st.activeSpaceId)?.root)

  const codexList = useCodexModels()
  const [cxModel, setCxModel] = useState('')

  useEffect(() => {
    void api.providers.list(root).then(setList)
    void api.providers.usage(root).then((l) => setUsage(l ?? []), () => setUsage([]))
    void api.settings.get().then(setS)
  }, [root])
  useAutoSave(s, async (v) => {
    await api.settings.set(v)
    await reloadConfig()
  })

  const run = async (key: string, fn: () => Promise<void>) => {
    setBusy(key)
    try {
      await fn()
    } catch (e) {
      toast(errMsg(e), 'error')
    } finally {
      setBusy(null)
    }
  }
  const put = (p: ProviderInfo) => setList((l) => l.map((x) => (x.id === p.id ? p : x)))
  const claude = s?.providers.claude
  const setClaude = (patch: Partial<AppSettings['providers']['claude']>) => s && setS({ ...s, providers: { ...s.providers, claude: { ...s.providers.claude, ...patch } } })

  return (
    <div className="space-y-4">
      <SectionTitle sub="Agents the IDE runs on.">Providers</SectionTitle>
      {list.map((p) => {
        const hasUpdate = p.latestVersion && p.version && p.latestVersion !== p.version
        return (
          <div key={p.id} className="space-y-3 rounded-lg border border-border p-4">
            <div className="flex items-start justify-between">
              <div>
                <div className="text-[14px] font-medium">{p.name} <span className="ml-2 text-muted-foreground">Version {p.version ?? '—'}</span></div>
                <div className="text-[12px] text-muted-foreground">{p.installed ? [p.account, p.plan].filter(Boolean).join(' · ') || (p.id === 'opencode' ? 'No API key' : 'Account unknown') : p.id === 'opencode' ? 'Not installed (brew install opencode)' : 'Not installed'}</div>
                <div className="text-[11px] text-muted-foreground">Checked {new Date(p.checkedAt).toLocaleString('en-US')}{p.path ? ` · ${p.path}` : ''}</div>
              </div>
              {p.installed && p.loggedIn ? <Badge variant="success">Connected</Badge> : <Badge variant="warning">Not connected</Badge>}
            </div>
            {p.error && <div className="text-[12px] text-destructive">{p.error}</div>}
            {p.id === 'claude' && p.installed && !p.loggedIn && <div className="text-[12px] text-muted-foreground">Run <code className="rounded bg-muted px-1">claude auth login</code> in the terminal.</div>}
            {p.latestVersion !== undefined && (
              <div className="text-[12px]">{hasUpdate ? `Version ${p.latestVersion} available` : `Latest version${p.latestVersion ? ` (${p.latestVersion})` : ''} installed`}</div>
            )}
            <label className="flex items-center gap-2 text-[13px]">
              Show limits in the status bar
              <Switch
                checked={s?.providers.showLimits?.[p.id as 'claude' | 'opencode' | 'codex'] ?? p.id !== 'opencode'}
                onCheckedChange={(v) => s && setS({ ...s, providers: { ...s.providers, showLimits: { ...s.providers.showLimits, [p.id]: v } } })}
              />
            </label>
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="outline" disabled={!!busy} onClick={() => run('refresh', async () => { put(await api.providers.refresh(p.id, root)); reloadCatalog() })}><RefreshCw /> Check Again</Button>
              {p.id === 'claude' && <>
              <Button size="sm" variant="outline" disabled={!!busy} onClick={() => run('check', async () => put(await api.providers.checkUpdate(p.id)))}>Check for Updates</Button>
              <Button size="sm" disabled={!!busy} onClick={() => run('update', async () => {
                toast((await api.providers.update(p.id)) || 'Updated')
                put(await api.providers.refresh(p.id, root))
              })}>{busy === 'update' ? 'Updating…' : 'Update'}</Button>
              </>}
            </div>
            {p.id === 'opencode' && spend('opencode') && (
              <div className="text-[12px] text-muted-foreground">
                No quota; spend from opencode stats. Today: {spendLine(spend('opencode')!.today)} · 30 days: {spendLine(spend('opencode')!.month)}
              </div>
            )}
            {p.id === 'opencode' && (
              <div className="grid grid-cols-[1fr_auto_auto] items-end gap-2 border-t border-border pt-3">
                <Field label="API key" hint="Saved in the macOS Keychain. Order: OPENCODE_API_KEY in the environment, then this key, then the project .env. Remove clears the saved key. OpenCode models then appear as mid/light models in Agent Modes.">
                  <Input type="password" value={ocKey} onChange={(e) => setOcKey(e.target.value)} placeholder={p.loggedIn ? '•••••• (set)' : 'OPENCODE_API_KEY'} />
                </Field>
                <Button size="sm" disabled={!!busy || !ocKey.trim()} onClick={() => run('key', async () => {
                  put(await api.providers.setKey('opencode', ocKey.trim(), root))
                  setOcKey('')
                  toast('OpenCode key saved')
                })}>Save</Button>
                <Button size="sm" variant="outline" disabled={!!busy || p.account !== 'API key from Keychain'} onClick={() => run('key', async () => {
                  put(await api.providers.setKey('opencode', '', root))
                  toast('OpenCode key removed from the Keychain')
                })}>Remove</Button>
              </div>
            )}
            {p.id === 'opencode' && p.loggedIn && (
              <Field label="Models to show" hint="Both catalogs are read with the same key. Hide the one you do not use: model pickers then list only the chosen catalog.">
                <Select
                  value={s?.providers.openCodeModels ?? 'both'}
                  onChange={(v) => s && setS({ ...s, providers: { ...s.providers, openCodeModels: v as 'both' | 'go' | 'zen' } })}
                  options={[
                    { value: 'both', label: 'Go and Zen (default)' },
                    { value: 'go', label: 'Go subscription only' },
                    { value: 'zen', label: 'Zen (API key) only' }
                  ]}
                />
              </Field>
            )}
            {p.id === 'claude' && claude && (
              <div className="grid grid-cols-[1fr_auto] items-end gap-3 border-t border-border pt-3">
                <Field label="Binary path" hint="Empty = auto-detect">
                  <Input value={claude.binaryPath} onChange={(e) => setClaude({ binaryPath: e.target.value.trim() })} placeholder="claude" />
                </Field>
                <label className="flex items-center gap-2 pb-2 text-[13px]">Auto-update <Switch checked={claude.autoUpdate} onCheckedChange={(v) => setClaude({ autoUpdate: v })} /></label>
              </div>
            )}
          </div>
        )
      })}
      {(() => {
        const cx = list.find((p) => p.id === 'codex')
        const state = !cx?.installed ? 'Not installed' : !cx.loggedIn ? 'Not signed in' : 'Ready'
        return (
          <div className="space-y-3 rounded-lg border border-border p-4">
            <div className="flex items-start justify-between">
              <div>
                <div className="text-[14px] font-medium">Codex {cx?.version && <span className="ml-2 text-muted-foreground">Version {cx.version}</span>}</div>
                {cx?.binary && <div className="text-[11px] text-muted-foreground">{cx.binary}</div>}
              </div>
              <Badge variant={state === 'Ready' ? 'success' : 'warning'}>{state}</Badge>
            </div>
            {cx?.error && <div className="text-[12px] text-destructive">{cx.error}</div>}
            {!cx?.installed && <div className="text-[12px] text-muted-foreground">Install: <code className="rounded bg-muted px-1">npm i -g @openai/codex</code></div>}
            {!cx?.loggedIn && <div className="text-[12px] text-muted-foreground">Sign in: run <code className="rounded bg-muted px-1">codex login</code> and choose Sign in with ChatGPT (uses your ChatGPT subscription, no API key)</div>}
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="outline" disabled={!!busy} onClick={() => run('codex', async () => { setList(await api.providers.list(root)); reloadCatalog() })}><RefreshCw /> Refresh</Button>
            </div>
            {codexList.length > 0 && (
              <Field label="Models" hint="Pick Codex models per chat in the model picker.">
                <Select value={cxModel || codexList[0].id} onChange={setCxModel} options={codexList.map((m) => ({ value: m.id, label: m.name ?? m.label }))} />
              </Field>
            )}
          </div>
        )
      })()}
    </div>
  )
}
