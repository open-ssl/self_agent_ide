import { describe, expect, it } from 'vitest'
import { BRIEF_MIN_TOKENS, effectiveCompactLimit, isPhaseSwitch, sessionBudget, shouldOfferBrief, softWarnTokens } from '@shared/context'

describe('effectiveCompactLimit', () => {
  it('uses the window ratio below the cap', () => {
    expect(effectiveCompactLimit(200_000)).toBe(174_000)
  })
  it('caps large windows at 220k by default', () => {
    expect(effectiveCompactLimit(1_000_000)).toBe(220_000)
  })
  it('honours a custom cap and 0 = no cap', () => {
    expect(effectiveCompactLimit(1_000_000, { maxCompactTokens: 300_000 })).toBe(300_000)
    expect(effectiveCompactLimit(1_000_000, { maxCompactTokens: 0 })).toBe(870_000)
  })
})

describe('softWarnTokens', () => {
  it('defaults to min(160k, 75% of the limit)', () => {
    expect(softWarnTokens(220_000)).toBe(160_000)
    expect(softWarnTokens(174_000)).toBe(130_500)
  })
  it('uses the configured value, never above the limit', () => {
    expect(softWarnTokens(220_000, { softWarnTokens: 100_000 })).toBe(100_000)
    expect(softWarnTokens(150_000, { softWarnTokens: 500_000 })).toBe(150_000)
  })
})

describe('phase switch', () => {
  it('detects exploration → coding only', () => {
    expect(isPhaseSwitch('safe', 'code')).toBe(true)
    expect(isPhaseSwitch('deep', 'bug')).toBe(true)
    expect(isPhaseSwitch('plan', 'code')).toBe(true)
    expect(isPhaseSwitch('code', 'plan')).toBe(false)
    expect(isPhaseSwitch('code', 'bug')).toBe(false)
    expect(isPhaseSwitch(undefined, 'code')).toBe(false)
  })
  it('offers a briefing only above the context threshold', () => {
    expect(shouldOfferBrief('plan', 'code', BRIEF_MIN_TOKENS + 1)).toBe(true)
    expect(shouldOfferBrief('plan', 'code', BRIEF_MIN_TOKENS)).toBe(false)
    expect(shouldOfferBrief('code', 'plan', 200_000)).toBe(false)
  })
})

describe('sessionBudget', () => {
  const chat = (calls: number, tokens: number) => ({ sessionToolCalls: calls, context: { usedTokens: tokens } })
  it('is ok below 80% of both limits', () => {
    expect(sessionBudget(chat(10, 20_000), { handoverAtToolCalls: 100, newChatAtK: 150 }).level).toBe('ok')
  })
  it('is near at 80% of a limit and over at the limit', () => {
    expect(sessionBudget(chat(85, 0), { handoverAtToolCalls: 100 }).level).toBe('near')
    const b = sessionBudget(chat(100, 0), { handoverAtToolCalls: 100 })
    expect(b.level).toBe('over')
    expect(b.reason).toContain('100 tool calls')
  })
  it('uses context size and defaults', () => {
    const b = sessionBudget(chat(0, 151_000), null)
    expect(b.level).toBe('over')
    expect(b.toolLimit).toBe(120)
    expect(b.reason).toContain('151k')
  })
  it('ignores a limit set to 0', () => {
    expect(sessionBudget(chat(5000, 0), { handoverAtToolCalls: 0, newChatAtK: 0 }).level).toBe('ok')
  })
})
