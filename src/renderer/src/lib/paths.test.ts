import { describe, expect, it } from 'vitest'
import { basename, dirname, toPosix } from './paths'

describe('paths', () => {
  it('toPosix', () => expect(toPosix('C:\\a\\b/c')).toBe('C:/a/b/c'))
  it('basename', () => {
    expect(basename('C:\\a\\b.txt')).toBe('b.txt')
    expect(basename('/a/b/')).toBe('b')
    expect(basename(undefined)).toBe('')
  })
  it('dirname', () => {
    expect(dirname('C:\\a\\b.txt')).toBe('C:/a')
    expect(dirname('/a')).toBe('/')
    expect(dirname('x')).toBe('')
  })
})
