import { describe, expect, it } from 'vitest'
import type { ChatItem, ChatPlan } from '@shared/types'
import { latestPlanItem, nextPlanItem, parsePlan, planProgress, planVersions } from '@shared/planItems'

const tool = (id: string, name: string, input: unknown): ChatItem => ({ kind: 'tool', id, name, input, ts: 0 })
const user = (id: string): ChatItem => ({ kind: 'user', id, text: 'x', modeId: 'plan', sentPrompt: 'x', ts: 0 })
const P = '/Users/x/.claude/plans/p.md'

describe('plan versions', () => {
  it('ExitPlanMode and plan files are plans; other writes are not', () => {
    expect(planVersions([tool('a', 'ExitPlanMode', { plan: 'P' })])).toEqual([{ id: 'a', text: 'P' }])
    expect(planVersions([tool('c', 'Write', { file_path: '/repo/README.md', content: 'x' })])).toEqual([])
  })
  it('Write → Edit → MultiEdit across turns gives a version per turn with the full text', () => {
    const items = [
      user('u1'),
      tool('w', 'Write', { file_path: P, content: '# Plan\n1. a\n2. b' }),
      user('u2'),
      tool('e', 'Edit', { file_path: P, old_string: '2. b', new_string: '2. B' }),
      user('u3'),
      tool('m', 'MultiEdit', { file_path: P, edits: [{ old_string: '1. a', new_string: '1. A' }, { old_string: '# Plan', new_string: '# Plan v3' }] })
    ]
    expect(planVersions(items)).toEqual([
      { id: 'w', text: '# Plan\n1. a\n2. b', path: P },
      { id: 'e', text: '# Plan\n1. a\n2. B', stale: false, path: P },
      { id: 'm', text: '# Plan v3\n1. A\n2. B', stale: false, path: P }
    ])
  })
  it('several changes in one turn give one version; a question turn gives none', () => {
    const items = [user('u1'), tool('w', 'Write', { file_path: P, content: 'a' }), tool('e', 'Edit', { file_path: P, old_string: 'a', new_string: 'b' }), user('u2'), tool('r', 'Read', {})]
    expect(planVersions(items).map((v) => v.id)).toEqual(['e'])
    expect(latestPlanItem(items)?.text).toBe('b')
  })
  it('an edit that does not apply is marked stale', () => {
    const items = [tool('w', 'Write', { file_path: P, content: 'a' }), user('u'), tool('e', 'Edit', { file_path: P, old_string: 'zzz', new_string: 'q' })]
    expect(planVersions(items)[1]).toEqual({ id: 'e', text: 'a', stale: true, path: P })
  })
})

describe('plan progress', () => {
  const pi = (num: string, depth: number, state: 'todo' | 'done' | 'skipped') => ({ num, text: num, depth, state })
  it('planProgress ignores skipped items', () => {
    const items = [pi('1', 0, 'done'), pi('2', 0, 'skipped'), pi('3', 0, 'todo')]
    expect(planProgress({ items } as ChatPlan)).toEqual({ done: 1, total: 2 })
  })
  it('nextPlanItem takes the first todo leaf', () => {
    const items = [pi('1', 0, 'todo'), pi('1.1', 1, 'done'), pi('1.2', 1, 'todo'), pi('2', 0, 'todo')]
    expect(nextPlanItem(items)?.num).toBe('1.2')
    expect(nextPlanItem([pi('1', 0, 'done')])).toBeUndefined()
  })
  it('parsePlan finds no steps in free text (the warning case)', () => {
    expect(parsePlan('Just some thoughts about the task.').steps).toHaveLength(0)
    expect(parsePlan('# Plan\n1. First\n2. Second').steps).toEqual(['First', 'Second'])
  })
})
