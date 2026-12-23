import { describe, expect, it } from 'vitest'
import { sentPromptOf } from './sentPrompt'

describe('sentPromptOf', () => {
  it('falls back to text when sentPrompt is missing', () => {
    expect(sentPromptOf({ text: 'hi' })).toBe('hi')
  })
  it('never throws on an empty item', () => {
    expect(sentPromptOf({}).trim()).toBe('')
  })
  it('prefers sentPrompt', () => {
    expect(sentPromptOf({ text: 'a', sentPrompt: 'wrapped a' })).toBe('wrapped a')
  })
})
