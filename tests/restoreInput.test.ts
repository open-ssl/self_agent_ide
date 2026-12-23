import { describe, expect, it } from 'vitest'
import { restoreList, restoreText } from '../src/renderer/src/agent/restoreInput'

describe('restore input after a failed send', () => {
  it('returns the sent text to an empty field', () => expect(restoreText('', 'hello')).toBe('hello'))
  it('keeps what was typed meanwhile', () => expect(restoreText('new', 'hello')).toBe('new'))
  it('restores attachments only into an empty list', () => {
    expect(restoreList([], ['a'])).toEqual(['a'])
    expect(restoreList(['b'], ['a'])).toEqual(['b'])
  })
})
