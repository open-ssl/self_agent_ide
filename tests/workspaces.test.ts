import { describe, expect, it } from 'vitest'
import type { Workspace } from '../src/shared/types'
import { groupByWorkspace, workspaceOf } from '../src/shared/workspaceGroups'

const ws = (id: string, projects: string[]): Workspace => ({ id, name: id.toUpperCase(), projects, integrations: [], plugins: [], skillDirs: [] })
const list = [ws('default', ['/x/anything']), ws('work', ['/code/work']), ws('client', ['/code/work/client-repos'])]

describe('workspaceOf', () => {
  it('a folder of repositories groups every repository opened inside it', () => {
    expect(workspaceOf(list, '/code/work')?.id).toBe('work')
    expect(workspaceOf(list, '/code/work/api')?.id).toBe('work')
    expect(workspaceOf(list, '/code/work/client-repos/app')?.id).toBe('client') // longest match wins
  })
  it('Default and unrelated folders mean no workspace', () => {
    expect(workspaceOf(list, '/x/anything')).toBeNull()
    expect(workspaceOf(list, '/code/workshop')).toBeNull() // a prefix of the name is not a parent
  })
})

describe('groupByWorkspace', () => {
  it('keeps settings order and puts ungrouped projects last', () => {
    const g = groupByWorkspace(list, ['/tmp/solo', '/code/work/client-repos/b', '/code/work/a'], (r) => r)
    expect(g.map((x) => [x.workspace?.id ?? null, x.items])).toEqual([
      ['work', ['/code/work/a']],
      ['client', ['/code/work/client-repos/b']],
      [null, ['/tmp/solo']]
    ])
  })
})
