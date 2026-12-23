import { expect, it } from 'vitest'
import { parseEvidence, parseTestHook } from './evidence'

it('parses a full report', () => {
  const text = [
    'Done.',
    '## Evidence report',
    '- [R1] Login works | check: vitest login | result: pass | proof: 3 passed',
    '- [R2] Logout works | check: manual | result: fail | proof: a | b',
    '- [R3] Docs | check: read | result: not_run | proof: -',
    '## Next',
    '- [R9] ignored | check: x | result: pass | proof: y'
  ].join('\n')
  const items = parseEvidence(text)
  expect(items.map((i) => i.id)).toEqual(['R1', 'R2', 'R3'])
  expect(items[0]).toEqual({ id: 'R1', requirement: 'Login works', check: 'vitest login', result: 'pass', proof: '3 passed' })
  expect(items[1].result).toBe('fail')
  expect(items[1].proof).toBe('a | b')
  expect(items[2].result).toBe('not_run')
})

it('handles incomplete rows', () => {
  const items = parseEvidence('## Evidence report\n- [R1] Only requirement\n- [R2] X | result: maybe')
  expect(items).toHaveLength(2)
  expect(items[0]).toEqual({ id: 'R1', requirement: 'Only requirement', check: '', result: 'not_run', proof: '' })
  expect(items[1].result).toBe('not_run')
})

it('returns empty without a report', () => {
  expect(parseEvidence('')).toEqual([])
  expect(parseEvidence('no report here')).toEqual([])
  expect(parseEvidence('## Evidence report\n')).toEqual([])
})

it('parses the test hook prefix', () => {
  expect(parseTestHook('TEST-HOOK: pass')).toBe('pass')
  expect(parseTestHook('TEST-HOOK: fail 2 tests')).toBe('fail')
  expect(parseTestHook('hello')).toBeNull()
})
