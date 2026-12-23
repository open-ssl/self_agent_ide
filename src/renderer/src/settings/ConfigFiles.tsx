import { useEffect, useState } from 'react'
import { FileJson } from 'lucide-react'
import { api } from '@/lib/utils'
import { useApp } from '@/store/app'
import { Button } from '@/components/ui/button'

const FILES: { name: string; what: string; template?: string }[] = [
  { name: 'settings.json', what: 'General settings' },
  { name: 'modes.json', what: 'Agent modes' },
  { name: 'commands.json', what: 'Commands and checklists' },
  { name: 'workspaces.json', what: 'Workspaces, integrations, accounts' },
  { name: 'keymap.json', what: 'Key overrides' },
  { name: 'defaults.json', what: 'Overrides of the built-in defaults', template: '{\n  "settings": {},\n  "modes": [],\n  "commands": []\n}\n' }
]

/** The config files behind these settings; edits in any editor apply live (no restart). */
export function ConfigFiles() {
  const [dir, setDir] = useState('')
  const toast = useApp((s) => s.toast)
  useEffect(() => void api.app.homeDir().then((h) => setDir(`${h}/.self_ide`)), [])
  const open = async (f: (typeof FILES)[number]) => {
    const st = useApp.getState()
    const path = `${dir}/${f.name}`
    try {
      if (!(await api.fs.exists(path))) await api.fs.write(path, f.template ?? (f.name === 'settings.json' || f.name === 'keymap.json' ? '{}\n' : f.name === 'workspaces.json' ? '{ "workspaces": [] }\n' : '[]\n'))
      if (!st.activeSpaceId) return toast('Open a project to edit config files in the editor', 'error')
      st.setOverlay(null)
      st.openFile(st.activeSpaceId, path)
    } catch (e) {
      toast(String((e as Error).message ?? e), 'error')
    }
  }
  return (
    <div className="rounded-lg border border-border p-3">
      <div className="text-[13px] font-medium">Config files</div>
      <div className="mb-2 text-[11px] text-muted-foreground">
        In {dir || '~/.self_ide'} (and a project&apos;s .self_ide). Saved edits apply right away; a broken file is reported and the last valid version stays in use.
      </div>
      <div className="grid grid-cols-2 gap-1.5">
        {FILES.map((f) => (
          <Button key={f.name} variant="outline" size="sm" className="justify-start" disabled={!dir} onClick={() => void open(f)} title={f.what}>
            <FileJson /> {f.name}
            <span className="ml-auto truncate pl-2 text-[11px] font-normal text-muted-foreground">{f.what}</span>
          </Button>
        ))}
      </div>
    </div>
  )
}
