import { describe, expect, it } from 'vitest'
import { isInside, placeTooltip } from '../src/shared/tooltipPlacement'

describe('tooltip placement', () => {
  const vp = { width: 1280, height: 800 }
  it('goes above when there is room', () => {
    const r = placeTooltip({ left: 400, top: 300, width: 40, height: 30 }, { width: 120, height: 24 }, vp)
    expect(r.side).toBe('top')
    expect(r.top + 24).toBeLessThan(300)
  })
  it('flips below near the top edge', () => {
    const r = placeTooltip({ left: 400, top: 10, width: 40, height: 30 }, { width: 120, height: 24 }, vp)
    expect(r.side).toBe('bottom')
    expect(r.top).toBeGreaterThan(40)
    expect(isInside(r, { width: 120, height: 24 }, vp, 8)).toBe(true)
  })
  it('never overflows the right edge', () => {
    const r = placeTooltip({ left: 1250, top: 300, width: 20, height: 30 }, { width: 200, height: 24 }, vp)
    expect(isInside(r, { width: 200, height: 24 }, vp, 8)).toBe(true)
    expect(r.left + 200).toBeLessThanOrEqual(1280 - 8)
  })
  it('never overflows the left or bottom edge', () => {
    const l = placeTooltip({ left: 2, top: 790, width: 20, height: 8 }, { width: 200, height: 60 }, vp)
    expect(isInside(l, { width: 200, height: 60 }, vp, 8)).toBe(true)
  })
})
