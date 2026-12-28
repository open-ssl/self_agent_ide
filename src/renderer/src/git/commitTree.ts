import type { GitFileStatus } from '@shared/types'
import { toPosix } from '@/lib/paths'

export type ChangeKind = 'modified' | 'added' | 'deleted' | 'unversioned' | 'renamed'

export interface ChangeFile {
  path: string
  kind: ChangeKind
  untracked: boolean
}

export interface TreeNode {
  id: string
  name: string
  /** Set for leaves. */
  file?: ChangeFile
  children: TreeNode[]
  /** All file paths below (or the file itself). */
  paths: string[]
}

export function toChange(f: GitFileStatus): ChangeFile {
  if (f.index === '?') return { path: f.path, kind: 'unversioned', untracked: true }
  const code = f.workingDir && f.workingDir !== ' ' ? f.workingDir : f.index
  const kind: ChangeKind = code === 'D' || f.index === 'D' ? 'deleted' : f.index === 'A' ? 'added' : code === 'R' || f.index === 'R' ? 'renamed' : 'modified'
  return { path: f.path, kind, untracked: false }
}

/** Builds a folder tree; single-child folder chains are collapsed ("src/renderer/src"). */
export function buildTree(groupId: string, files: ChangeFile[]): TreeNode[] {
  const root: TreeNode = { id: groupId, name: '', children: [], paths: [] }
  for (const f of [...files].sort((a, b) => a.path.localeCompare(b.path))) {
    const parts = toPosix(f.path).split('/')
    let node = root
    node.paths.push(f.path)
    for (let i = 0; i < parts.length - 1; i++) {
      const id = `${groupId}:${parts.slice(0, i + 1).join('/')}`
      let next = node.children.find((c) => c.id === id && !c.file)
      if (!next) node.children.push((next = { id, name: parts[i], children: [], paths: [] }))
      next.paths.push(f.path)
      node = next
    }
    node.children.push({ id: `${groupId}:${f.path}`, name: parts[parts.length - 1], file: f, children: [], paths: [f.path] })
  }
  const compact = (n: TreeNode): TreeNode => {
    let cur = n
    while (!cur.file && cur.children.length === 1 && !cur.children[0].file) {
      const c = cur.children[0]
      cur = { ...c, name: `${cur.name}/${c.name}` }
    }
    const children = cur.children.map(compact)
    children.sort((a, b) => Number(!!a.file) - Number(!!b.file) || a.name.localeCompare(b.name))
    return { ...cur, children }
  }
  return root.children.map(compact).sort((a, b) => Number(!!a.file) - Number(!!b.file) || a.name.localeCompare(b.name))
}

export type CheckState = boolean | 'mixed'

export function checkState(paths: string[], checked: Set<string>): CheckState {
  const n = paths.filter((p) => checked.has(p)).length
  return n === 0 ? false : n === paths.length ? true : 'mixed'
}

export function allFolderIds(nodes: TreeNode[]): string[] {
  return nodes.flatMap((n) => (n.file ? [] : [n.id, ...allFolderIds(n.children)]))
}
