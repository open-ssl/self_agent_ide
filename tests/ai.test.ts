import { describe, expect, it } from 'vitest'
import { CompletionCache, buildPrompt, cleanCompletion, trimOverlap, truncateContext } from '../src/shared/completionPrompt'

describe('completion prompt', () => {
  it('truncates context', () => {
    const r = truncateContext('a'.repeat(2000), 'b'.repeat(500))
    expect(r.before.length).toBe(1500)
    expect(r.after.length).toBe(300)
  })
  it('marks the cursor and includes file info for code', () => {
    const p = buildPrompt({ kind: 'code', before: 'const x = ', after: '\n', path: '/a.ts', language: 'typescript' })
    expect(p).toContain('const x = <CURSOR>')
    expect(p).toContain('/a.ts (typescript)')
    expect(buildPrompt({ kind: 'prose', before: 'я пишу', after: '' })).not.toContain('File:')
    expect(cleanCompletion('текст на русском языке.', 'я пишу текст', 'prose')).toBe(' на русском языке.')
    expect(cleanCompletion('пишу письмо', 'я пи', 'prose')).toBe('шу письмо')
    expect(cleanCompletion('Хлеб и молоко.', 'чтобы купить', 'prose')).toBe(' Хлеб и молоко.')
  })
})

describe('cleanCompletion', () => {
  it('adds a space between words and keeps one line for prose', () => {
    expect(cleanCompletion('  на русском языке.\nещё', 'я пишу текст', 'prose')).toBe(' на русском языке.')
  })
  it('drops leading space when text already ends with one', () => {
    expect(cleanCompletion('  на русском', 'я пишу текст ', 'prose')).toBe('на русском')
  })
  it('strips quotes, fences and echoed text', () => {
    expect(cleanCompletion('"hello world"', 'say ', 'prose')).toBe('hello world')
    expect(cleanCompletion('```ts\nreturn 1\n```', 'function f() {\n  ', 'code')).toBe('return 1')
    expect(cleanCompletion('я пишу текст на русском', 'я пишу текст', 'prose')).toBe(' на русском')
  })
  it('drops whitespace-only suggestions', () => {
    expect(cleanCompletion('   \n ', 'hello', 'prose')).toBe('')
  })
})

describe('trimOverlap', () => {
  it('completes a partial word', () => {
    expect(trimOverlap('я пи', 'пишу текст')).toBe('шу текст')
  })
  it('leaves unrelated text', () => {
    expect(trimOverlap('foo', ' bar')).toBe(' bar')
  })
})

describe('CompletionCache', () => {
  it('evicts least recently used', () => {
    const c = new CompletionCache(2)
    c.set('a', '1')
    c.set('b', '2')
    c.get('a')
    c.set('c', '3')
    expect(c.get('b')).toBeUndefined()
    expect(c.get('a')).toBe('1')
    expect(CompletionCache.key('prose', 'x'.repeat(500))).toBe(CompletionCache.key('prose', 'y' + 'x'.repeat(499)))
  })
})
