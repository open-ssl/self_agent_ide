import { describe, expect, it } from 'vitest'
import { latestPlanItem, planVersions } from './planItems'
import type { ChatItem } from './types'

const user: ChatItem = { kind: 'user', id: 'u1', text: 'make a plan', modeId: 'plan', sentPrompt: 'make a plan', ts: 1 }
const longText = Array.from({ length: 40 }, (_, i) => `${i + 1}. Step number ${i + 1} of a very detailed plan`).join('\n')
const assistantText: ChatItem = { kind: 'assistant', id: 'a1', text: `# Plan\n\n${longText}`, ts: 2 }

describe('plan text only', () => {
  it('a long assistant text without ExitPlanMode or a plan Write gives no plan version', () => {
    const items: ChatItem[] = [user, assistantText]
    expect(planVersions(items)).toHaveLength(0)
    expect(latestPlanItem(items)).toBeNull()
  })

  it('ExitPlanMode gives one plan version', () => {
    const items: ChatItem[] = [user, assistantText, { kind: 'tool', id: 't1', name: 'ExitPlanMode', input: { plan: '# Plan\n1. Do it' }, ts: 3 }]
    const v = planVersions(items)
    expect(v).toHaveLength(1)
    expect(v[0].text).toBe('# Plan\n1. Do it')
  })

  it('Write of /.claude/plans/x.md gives one plan version', () => {
    const path = '/Users/me/.claude/plans/x.md'
    const items: ChatItem[] = [user, assistantText, { kind: 'tool', id: 't2', name: 'Write', input: { file_path: path, content: '# Plan\n1. Do it' }, ts: 3 }]
    const v = planVersions(items)
    expect(v).toHaveLength(1)
    expect(v[0].path).toBe(path)
    expect(v[0].text).toBe('# Plan\n1. Do it')
  })
})
