import { useEffect, useState } from 'react'
import type { ProjectSettings } from '@shared/types'
import { api, errMsg } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Field, SectionTitle, useAutoSave } from './SettingsDialog'

const list = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean)

export function ProjectSection({ root }: { root: string }) {
  const reloadConfig = useApp((s) => s.reloadConfig)
  const toast = useApp((s) => s.toast)
  const [p, setP] = useState<ProjectSettings | null>(null)
  const [tools, setTools] = useState('')
  const [md, setMd] = useState<string | null>(null)
  const [saved, setSaved] = useState('')
  const mdPath = `${root}/CLAUDE.md`

  useEffect(() => {
    void api.settings.getProject(root).then((v) => {
      setP(v)
      setTools(v.additionalAllowedTools.join(', '))
    })
    void (async () => {
      const text = (await api.fs.exists(mdPath)) ? await api.fs.read(mdPath) : ''
      setMd(text)
      setSaved(text)
    })()
  }, [root])

  useAutoSave(p, async (v) => {
    await api.settings.setProject(root, v)
    await reloadConfig()
  })

  if (!p) return null

  return (
    <div className="space-y-4">
      <SectionTitle sub={root}>Project</SectionTitle>
      <Field label="Additional allowed tools" hint="Comma-separated; added to the mode's tools">
        <Input value={tools} onChange={(e) => {
          setTools(e.target.value)
          setP({ ...p, additionalAllowedTools: list(e.target.value) })
        }} />
      </Field>
      <Field label="MCP config" hint="Path to .mcp.json; empty = default">
        <Input value={p.mcpConfigPath ?? ''} onChange={(e) => setP({ ...p, mcpConfigPath: e.target.value.trim() || undefined })} />
      </Field>
      {md !== null && (
        <Field label="Project instructions (CLAUDE.md)" hint={mdPath}>
          <Textarea className="min-h-[320px] font-mono text-[12px]" value={md} onChange={(e) => setMd(e.target.value)} />
        </Field>
      )}
      <Button disabled={md === null || md === saved} onClick={async () => {
        try {
          await api.fs.write(mdPath, md!)
          setSaved(md!)
          toast('CLAUDE.md saved')
        } catch (e) {
          toast(errMsg(e), 'error')
        }
      }}>Save</Button>
    </div>
  )
}
