// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { modeModelLabel, modelLabel } from './ComposerToolbar'
import type { AgentMode } from '@shared/types'

describe('labels', () => {
  it('prints', () => {
    console.log('L1', JSON.stringify(modelLabel('opencode:opencode-go/deepseek-v4.1-flash')))
    console.log('L2', JSON.stringify(modelLabel('opencode-go/deepseek-v4.1-flash')))
    console.log('L3', JSON.stringify(modelLabel('sonnet')))
    const m: AgentMode = { id: 'x', label: 'X', prefix: '', suffix: '', supervisor: false, primary: 'heavy', heavyModel: 'opencode:opencode-go/deepseek-v4.1-flash', midModel: '', lightModel: '', permissionMode: 'auto', allowedTools: [], disallowedTools: [], safeGuard: false, bashAllowlist: [] }
    console.log('L4', JSON.stringify(modeModelLabel(m)))
    expect(1).toBe(1)
  })
})
