import { useCallback, useEffect, useRef, useState } from 'react'
import { FileText, RotateCcw } from 'lucide-react'
import type { PromptRule, PromptRules } from '@shared/types'
import { api, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

/**
 * General prompt rules every agent turn gets. They live in ~/.self_ide/rules.json, not in code:
 * edit them here or in the file (the screen follows the file); a change applies from the next message.
 * Each agent's own prompt is in Settings → Agents.
 */
export function RulesSection() {
  const toast = useApp((s) => s.toast)
  const [data, setData] = useState<PromptRules | null>(null)
  const [list, setList] = useState<PromptRule[] | null>(null)
  const fromFile = useRef(false)

  const load = useCallback(() => {
    api.settings.getRules().then((r) => {
      fromFile.current = true // do not write back what was just read
      setData(r)
      setList(r.rules)
    }, (e) => toast(errMsg(e), 'error'))
  }, [toast])
  useEffect(load, [load])
  // The file was edited by hand (or by an agent): show the new text.
  useEffect(() => api.on.config((e) => { if (e.file === 'rules.json') load() }), [load])

  useAutoSave(list, async (v) => {
    if (fromFile.current) {
      fromFile.current = false
      return
    }
    await api.settings.setRules(v)
  })
  if (!data || !list) return null

  const update = (id: string, p: Partial<PromptRule>) => setList(list.map((r) => (r.id === id ? { ...r, ...p } : r)))
  return (
    <div className="space-y-5">
      <SectionTitle sub="Sent with every turn of every agent. Stored in ~/.self_ide/rules.json: edit here or in the file; applies from the next message.">
        Prompt Rules
      </SectionTitle>
      {data.error && <div className="text-[12px] text-destructive">The file is invalid, the last valid version is used: {data.error}</div>}
      {list.map((r) => {
        const def = data.defaults.find((d) => d.id === r.id)
        return (
          <div key={r.id} className="space-y-2 rounded-lg border border-border p-3">
            <div className="flex items-start justify-between gap-4">
              <div>
                <div className="text-[13px] font-medium">{r.label}</div>
                <div className="text-[11px] text-muted-foreground">{r.description}</div>
              </div>
              <Switch checked={r.enabled} onCheckedChange={(v) => update(r.id, { enabled: v })} />
            </div>
            <Field label="Text">
              <Textarea rows={6} value={r.text} onChange={(e) => update(r.id, { text: e.target.value })} className="font-mono text-[12px]" />
            </Field>
            {def && (
              <Button size="sm" variant="ghost" disabled={r.text === def.text} onClick={() => update(r.id, { text: def.text })}>
                <RotateCcw /> Default text
              </Button>
            )}
          </div>
        )
      })}
      <Button size="sm" variant="outline" onClick={() => void api.app.openPath(data.file)}>
        <FileText /> Open file
      </Button>
    </div>
  )
}
