import { useEffect, useState } from 'react'
import { Trash2 } from 'lucide-react'
import type { GlobalAllow } from '@shared/types'
import { api, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { SectionTitle, useAutoSave } from './SettingsDialog'

type Kind = 'bashAllowlist' | 'allowedTools'

/** Rules allowed in every mode ("Yes, in all modes" on a permission card) and the allow-all switch. */
export function PermissionsSection() {
  const toast = useApp((s) => s.toast)
  const [g, setG] = useState<GlobalAllow | null>(null)
  useEffect(() => {
    void api.agent.globalAllow().then(setG, (e) => toast(errMsg(e), 'error'))
  }, [toast])
  useAutoSave(g, (v) => api.agent.setGlobalAllow(v))
  if (!g) return null

  const rows: { kind: Kind; rule: string }[] = [
    ...g.bashAllowlist.map((rule) => ({ kind: 'bashAllowlist' as const, rule })),
    ...g.allowedTools.map((rule) => ({ kind: 'allowedTools' as const, rule }))
  ]
  const remove = (kind: Kind, rule: string) => setG({ ...g, [kind]: g[kind].filter((r) => r !== rule) })

  return (
    <div>
      <SectionTitle sub="Applied to every mode of every workspace. Checklist steps keep their own tool grants.">Permissions</SectionTitle>
      <div className="mb-5 flex items-start justify-between gap-4 rounded-lg border border-border p-3">
        <div>
          <div className="text-[13px] font-medium">Allow all shell commands</div>
          <div className="text-[11px] text-muted-foreground">
            Agents run any command without asking, in any mode. The Safe mode still blocks deleting files, system changes and writes to files.
          </div>
        </div>
        <Switch checked={g.allowAll} onCheckedChange={(v) => setG({ ...g, allowAll: v })} />
      </div>
      <div className="mb-2 text-xs font-medium text-muted-foreground">Allowed in all modes</div>
      {rows.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border p-4 text-[13px] text-muted-foreground">
          Nothing yet. Choose “Yes, in all modes” on a permission card to add a rule here.
        </div>
      ) : (
        <div className="space-y-1.5">
          {rows.map((r) => (
            <div key={r.kind + r.rule} className="flex items-center gap-2 rounded border border-border px-2 py-1">
              <span className="w-24 shrink-0 text-[11px] text-muted-foreground">{r.kind === 'bashAllowlist' ? 'Safe allowlist' : 'Allowed tools'}</span>
              <span className="selectable min-w-0 flex-1 truncate font-mono text-[12px]">{r.rule}</span>
              <Button size="sm" variant="ghost" aria-label={`Remove ${r.rule}`} onClick={() => remove(r.kind, r.rule)}>
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
