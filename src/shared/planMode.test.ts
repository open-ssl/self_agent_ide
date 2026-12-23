import { describe, expect, it } from 'vitest'
import { modeAfterPlanAccept } from './planMode'

describe('modeAfterPlanAccept', () => {
  it('keeps factory', () => {
    expect(modeAfterPlanAccept('factory', 'code')).toBe('factory')
    expect(modeAfterPlanAccept('factory', undefined)).toBe('factory')
  })
  it('moves plan to code', () => {
    expect(modeAfterPlanAccept('plan', 'code')).toBe('code')
  })
  it('returns undefined when code is missing', () => {
    expect(modeAfterPlanAccept('plan', undefined)).toBeUndefined()
  })
})
