import { useEffect, useState } from 'react'
import { RotateCcw } from 'lucide-react'
import { ACTIONS, eventToKey, prettyKey } from '@shared/keymap'
import type { KeymapOverrides } from '@shared/types'
import { api, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { SectionTitle } from './SettingsDialog'

export function KeymapSection() {
  const keymap = useApp((s) => s.keymap)
  const reloadConfig = useApp((s) => s.reloadConfig)
  const toast = useApp((s) => s.toast)
  const [over, setOver] = useState<KeymapOverrides>({})
  const [rec, setRec] = useState<string | null>(null)
  const [q, setQ] = useState('')

  useEffect(() => void api.settings.getKeymap().then(setOver), [])

  const save = async (next: KeymapOverrides) => {
    setOver(next)
    await api.settings.setKeymap(next)
    await reloadConfig()
  }

  useEffect(() => {
    if (!rec) return
    const onKey = (e: KeyboardEvent) => {
      if (['Meta', 'Control', 'Alt', 'Shift'].includes(e.key)) return
      e.preventDefault()
      e.stopPropagation()
      const id = rec
      setRec(null)
      if (e.key === 'Escape') return
      void save({ ...over, [id]: [eventToKey(e)] })
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [rec, over])

  const filtered = ACTIONS.filter((a) => !q || a.label.toLowerCase().includes(q.toLowerCase()) || (keymap[a.id] ?? []).some((k) => prettyKey(k).toLowerCase().includes(q.toLowerCase())))

  return (
    <div>
      <SectionTitle sub="Your bundled keymap is applied by default. Reassign individual actions here.">Keymap</SectionTitle>
      <div className="mb-3 flex gap-2">
        <Input className="flex-1" value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search action or shortcut" />
        <Button variant="outline" onClick={async () => {
          try {
            const r = await api.settings.importKeymap()
            if (!r) return
            setOver(r)
            await reloadConfig()
            toast(`Imported actions: ${Object.keys(r).length}`)
          } catch (e) {
            toast(errMsg(e), 'error')
          }
        }}>Import keymap (XML)</Button>
      </div>
      <div className="divide-y divide-border rounded-lg border border-border">
        {filtered.map((a) => (
          <div key={a.id} className="flex items-center gap-2 px-3 py-1.5 text-[13px]">
            <span className="flex-1 truncate">{a.label}{a.editor && <Badge variant="outline" className="ml-2">editor</Badge>}</span>
            <span className="flex gap-1">
              {(keymap[a.id] ?? []).length ? keymap[a.id].map((k) => <kbd key={k} className="rounded border border-border bg-muted px-1.5 text-[11px]">{prettyKey(k)}</kbd>) : <span className="text-[11px] text-muted-foreground">—</span>}
            </span>
            <Button size="sm" variant={rec === a.id ? 'default' : 'outline'} onClick={() => setRec(rec === a.id ? null : a.id)}>{rec === a.id ? 'Press keys…' : 'Record'}</Button>
            <Button size="icon" variant="ghost" title="Reset" disabled={!(a.id in over)} onClick={() => {
              const next = { ...over }
              delete next[a.id]
              void save(next)
            }}><RotateCcw /></Button>
          </div>
        ))}
      </div>
    </div>
  )
}
