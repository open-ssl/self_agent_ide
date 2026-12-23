import type { Workspace } from './types'

/**
 * The workspace a project belongs to: the one listing the project's folder or a parent of it
 * (longest match wins), as in internal/workspaces ForProject. Default is "no workspace": such
 * projects are shown ungrouped. A folder of many repositories added to a workspace therefore
 * groups every repository opened inside it.
 */
export function workspaceOf(list: Workspace[], root: string): Workspace | null {
  let best: Workspace | null = null
  let bestLen = -1
  for (const w of list) {
    if (w.id === 'default') continue
    for (const p of w.projects) {
      const base = p.replace(/\/+$/, '')
      if ((root === base || root.startsWith(base + '/')) && base.length > bestLen) {
        best = w
        bestLen = base.length
      }
    }
  }
  return best
}

export interface WorkspaceGroup<T> {
  /** null = projects outside any workspace (shown without a header). */
  workspace: Workspace | null
  items: T[]
}

/** Groups items by their project's workspace: workspaces in settings order, then the rest. */
export function groupByWorkspace<T>(list: Workspace[], items: T[], rootOf: (t: T) => string): WorkspaceGroup<T>[] {
  const by = new Map<string, T[]>()
  const rest: T[] = []
  for (const it of items) {
    const w = workspaceOf(list, rootOf(it))
    if (!w) rest.push(it)
    else by.set(w.id, [...(by.get(w.id) ?? []), it])
  }
  const out: WorkspaceGroup<T>[] = list.filter((w) => by.has(w.id)).map((w) => ({ workspace: w, items: by.get(w.id)! }))
  if (rest.length) out.push({ workspace: null, items: rest })
  return out
}
