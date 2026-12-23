import { describe, expect, it } from 'vitest'
import { hunkAtLine, hunkKind, hunksInRange, lineDiff, rollbackHunk } from '../src/shared/changeMarkers'

describe('changeMarkers', () => {
  const base = ['a', 'b', 'c', 'd', 'e']
  it('finds added, modified and deleted blocks', () => {
    const cur = ['a', 'NEW', 'b', 'C2', 'd']
    const h = lineDiff(base, cur)
    expect(h.map(hunkKind)).toEqual(['added', 'modified', 'deleted'])
    expect(h[0]).toEqual({ oStart: 1, oEnd: 1, mStart: 1, mEnd: 2 })
    expect(h[1]).toEqual({ oStart: 2, oEnd: 3, mStart: 3, mEnd: 4 })
    expect(h[2]).toEqual({ oStart: 4, oEnd: 5, mStart: 5, mEnd: 5 })
  })
  it('rolls back one block at a time', () => {
    const cur = ['a', 'NEW', 'b', 'C2', 'd']
    const h = lineDiff(base, cur)
    let next = rollbackHunk(base, cur, h[1])
    expect(next).toEqual(['a', 'NEW', 'b', 'c', 'd'])
    next = rollbackHunk(base, next, lineDiff(base, next)[0])
    expect(next).toEqual(['a', 'b', 'c', 'd'])
    next = rollbackHunk(base, next, lineDiff(base, next)[0])
    expect(next).toEqual(base)
  })
  it('maps editor lines to blocks', () => {
    const h = lineDiff(base, ['a', 'NEW', 'b', 'C2', 'd'])
    expect(hunkKind(hunkAtLine(h, 2)!)).toBe('added')
    expect(hunkKind(hunkAtLine(h, 4)!)).toBe('modified')
    expect(hunkAtLine(h, 1)).toBeUndefined()
    expect(hunksInRange(h, 2, 4).length).toBe(2)
  })
  it('no changes → no blocks', () => {
    expect(lineDiff(base, [...base])).toEqual([])
  })
})

describe('blocks across blank lines', () => {
  it('typed lines with empty lines between them are one added block', () => {
    const base = ['a', 'b', '']
    const cur = ['a', 'b', 'x1', '', '', 'x2', '']
    const h = lineDiff(base, cur)
    expect(h.length).toBe(1)
    expect(hunkKind(h[0])).toBe('added')
    expect(rollbackHunk(base, cur, h[0])).toEqual(base)
  })
  it('real unchanged text between edits keeps blocks apart', () => {
    const h = lineDiff(['a', 'keep', 'b'], ['A', 'keep', 'B'])
    expect(h.length).toBe(2)
  })
})
