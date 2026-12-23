import { useEffect, useState } from 'react'
import type { Workspace } from '@shared/types'
import { api } from '@/lib/utils'
import { useApp } from '@/store/app'

export { groupByWorkspace, workspaceOf, type WorkspaceGroup } from '@shared/workspaceGroups'

/** Workspaces, refreshed when settings close or a config file changes. */
export function useWorkspaces(): Workspace[] {
  const [list, setList] = useState<Workspace[]>([])
  const settingsOpen = useApp((s) => s.overlay?.kind === 'settings')
  const configVersion = useApp((s) => s.configVersion)
  useEffect(() => {
    if (settingsOpen) return
    void api.workspaces.list().then(setList, () => setList([]))
  }, [settingsOpen, configVersion])
  return list
}

/**
 * Repositories inside the workspaces' folders that are not open yet (for "add project" pickers):
 * a workspace folder that is not itself a repository lists its sub-folders with .git.
 */
export function useWorkspaceRepos(open: string[]): { workspace: Workspace; root: string; name: string }[] {
  const list = useWorkspaces()
  const [repos, setRepos] = useState<{ workspace: Workspace; root: string; name: string }[]>([])
  const openKey = open.join('\n')
  useEffect(() => {
    let cancelled = false
    void (async () => {
      const out: { workspace: Workspace; root: string; name: string }[] = []
      for (const w of list) {
        if (w.id === 'default') continue
        for (const p of w.projects) {
          if (await api.fs.exists(`${p}/.git`).catch(() => false)) continue
          const entries = await api.fs.list(p).catch(() => [])
          for (const e of entries.filter((x) => x.isDir && !x.name.startsWith('.')).slice(0, 80)) {
            if (open.includes(e.path)) continue
            if (await api.fs.exists(`${e.path}/.git`).catch(() => false)) out.push({ workspace: w, root: e.path, name: e.name })
          }
        }
      }
      if (!cancelled) setRepos(out)
    })()
    return () => {
      cancelled = true
    }
  }, [list, openKey]) // eslint-disable-line react-hooks/exhaustive-deps
  return repos
}
