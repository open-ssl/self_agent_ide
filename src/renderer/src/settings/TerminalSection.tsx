import { NumberInput } from '@/components/ui/number-input'
import { useEffect, useMemo, useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import type { AppSettings, TerminalSettings } from '@shared/types'
import { api, cn, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Select } from '@/components/ui/select'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

const NAME_RE = /^[A-Za-z0-9_.:@+-]+$/
const RC_FILES = ['~/.zshrc', '~/.bashrc', '~/.bash_profile', '~/.config/fish/config.fish']

export function TerminalSection() {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const toast = useApp((s) => s.toast)
  const [s, setS] = useState<AppSettings | null>(null)
  const [shells, setShells] = useState<string[]>([])
  const [envText, setEnvText] = useState('')

  useEffect(() => {
    void api.settings.get().then((v) => {
      setS(v)
      setEnvText(Object.entries(v.terminal.env).map(([k, x]) => `${k}=${x}`).join('\n'))
    })
    void api.shell.list().then(setShells, () => setShells([]))
  }, [])

  useAutoSave(s, async (v) => {
    await api.settings.set(v)
    await reloadConfig()
  })

  // Aliases
  const [aliasPath, setAliasPath] = useState<string | null>(null)
  const [aliases, setAliases] = useState<{ name: string; value: string; readonly?: boolean }[] | null>(null)
  const [filter, setFilter] = useState('')

  if (!s) return null
  const t = s.terminal
  const update = (patch: Partial<TerminalSettings>) => setS({ ...s, terminal: { ...t, ...patch } })

  const loadAliases = async () => {
    try {
      const r = await api.shell.aliases(t.aliasFile)
      setAliasPath(r.path)
      setAliases(r.aliases.map(({ name, value, readonly }) => ({ name, value, readonly })))
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }
  const bad = aliases?.filter((a) => !a.readonly && !NAME_RE.test(a.name)) ?? []
  const saveAliases = async () => {
    if (!aliases || bad.length) return
    try {
      // Read-only lines (unusable names) are left in the file untouched.
      await api.shell.saveAliases(t.aliasFile, aliases.filter((a) => !a.readonly).map(({ name, value }) => ({ name, value })))
      toast(`Aliases saved to ${aliasPath ?? t.aliasFile}. Backup: .bak`)
    } catch (e) {
      toast(errMsg(e), 'error')
    }
  }

  const shellOptions = [{ value: '', label: 'Auto-detect (user shell)' }, ...shells.map((x) => ({ value: x, label: x }))]
  if (t.shell && !shells.includes(t.shell)) shellOptions.push({ value: t.shell, label: `${t.shell} (custom)` })

  return (
    <div className="space-y-4">
      <SectionTitle sub="Applies to new terminal tabs. Changes are saved automatically.">Terminal</SectionTitle>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Shell">
          <Select value={t.shell} onChange={(v) => update({ shell: v })} options={shellOptions} />
        </Field>
        <Field label="Custom shell path" hint="Empty = auto-detect">
          <Input value={t.shell} onChange={(e) => update({ shell: e.target.value.trim() })} placeholder="/opt/homebrew/bin/fish" />
        </Field>
        <Field label="Arguments" hint="Space-separated, e.g. -l">
          <Input value={t.args.join(' ')} onChange={(e) => update({ args: e.target.value.split(/\s+/).filter(Boolean) })} />
        </Field>
        <Field label="Font size">
          <NumberInput min={8} max={32} value={t.fontSize} onChange={(v) => update({ fontSize: v })} />
        </Field>
      </div>
      <Field label="Environment variables" hint="One per line: KEY=value">
        <Textarea className="min-h-[80px] font-mono text-[12px]" value={envText} onChange={(e) => {
          setEnvText(e.target.value)
          const env: Record<string, string> = {}
          for (const line of e.target.value.split('\n')) {
            const i = line.indexOf('=')
            if (i > 0) env[line.slice(0, i).trim()] = line.slice(i + 1)
          }
          update({ env })
        }} />
      </Field>

      <div className="rounded-lg border border-border p-3">
        <div className="mb-2 text-[13px] font-medium">Aliases</div>
        <Field label="File" hint="Empty = rc file of the detected shell">
          <div className="flex gap-2">
            <Input value={t.aliasFile} onChange={(e) => update({ aliasFile: e.target.value })} placeholder="~/.zshrc" />
            <Button variant="outline" onClick={loadAliases}>Load</Button>
          </div>
        </Field>
        <div className="mt-2 flex flex-wrap gap-1">
          {RC_FILES.map((f) => <Button key={f} size="sm" variant="ghost" onClick={() => update({ aliasFile: f })}>{f}</Button>)}
        </div>
        {aliases && (
          <div className="mt-3 space-y-2">
            <div className="flex items-center gap-2">
              <span className="truncate text-[11px] text-muted-foreground">{aliasPath}</span>
              <Input className="ml-auto h-7 w-48" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Search" />
            </div>
            <AliasTable aliases={aliases} setAliases={setAliases} filter={filter} />
            {bad.length > 0 && <div className="text-[11px] text-destructive">Invalid names: {bad.map((a) => a.name || '(empty)').join(', ')}</div>}
            <div className="flex items-center gap-2">
              <Button size="sm" variant="outline" onClick={() => setAliases([...aliases, { name: '', value: '' }])}><Plus /> Add</Button>
              <Button size="sm" disabled={bad.length > 0} onClick={saveAliases}>Save Aliases</Button>
              <span className="text-[11px] text-muted-foreground">New terminals pick up changes; a .bak is created before writing</span>
            </div>
          </div>
        )}
      </div>
    </div>
  )
}

type AliasRow = { name: string; value: string; readonly?: boolean }

function AliasTable({ aliases, setAliases, filter }: { aliases: AliasRow[]; setAliases: (a: AliasRow[]) => void; filter: string }) {
  const rows = useMemo(() => {
    const q = filter.toLowerCase()
    return aliases.map((a, i) => ({ ...a, i })).filter((a) => !q || a.name.toLowerCase().includes(q) || a.value.toLowerCase().includes(q))
  }, [aliases, filter])
  const set = (i: number, patch: Partial<{ name: string; value: string }>) => setAliases(aliases.map((a, j) => (j === i ? { ...a, ...patch } : a)))
  return (
    <div className="max-h-72 space-y-1 overflow-auto">
      {rows.map((a) => (
        a.readonly ? (
          <div key={a.i} className="flex items-center gap-1 opacity-60" title="This name cannot be used as a shell alias (aliases are single words). The line stays in the file unchanged.">
            <Input readOnly className="h-7 w-40 font-mono text-[12px]" value={a.name} />
            <span className="text-muted-foreground">→</span>
            <Input readOnly className="h-7 flex-1 font-mono text-[12px]" value={a.value} />
            <span className="w-9 shrink-0 text-center text-[10px] text-muted-foreground">kept</span>
          </div>
        ) : (
          <div key={a.i} className="flex items-center gap-1">
            <Input className={cn('h-7 w-40 font-mono text-[12px]', !NAME_RE.test(a.name) && 'border-destructive')} value={a.name} onChange={(e) => set(a.i, { name: e.target.value })} />
            <span className="text-muted-foreground">→</span>
            <Input className="h-7 flex-1 font-mono text-[12px]" value={a.value} onChange={(e) => set(a.i, { value: e.target.value })} />
            <Button size="icon" variant="ghost" title="Delete" onClick={() => setAliases(aliases.filter((_, j) => j !== a.i))}><Trash2 /></Button>
          </div>
        )
      ))}
    </div>
  )
}
