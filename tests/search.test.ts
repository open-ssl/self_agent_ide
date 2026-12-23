import { describe, expect, it } from 'vitest'
import { buildGitGrepArgs, buildGrepArgs, compileMatcher, findMatch, normalizeSearchOptions, parseFileMask, parseGrepOutput } from '../src/shared/search'

const opts = (o = {}) => normalizeSearchOptions(o)

describe('search helpers', () => {
  it('parses file masks', () => {
    expect(parseFileMask(' *.ts, *.py ;!*.d.ts')).toEqual(['*.ts', '*.py', '!*.d.ts'])
    expect(parseFileMask('')).toEqual([])
  })

  it('finds plain, case-insensitive, word and regex matches', () => {
    expect(findMatch('const Foo = foo', compileMatcher('foo', opts()))).toEqual([6, 3])
    expect(findMatch('const Foo = foo', compileMatcher('foo', opts({ matchCase: true })))).toEqual([12, 3])
    expect(findMatch('foobar foo', compileMatcher('foo', opts({ wholeWords: true })))).toEqual([7, 3])
    expect(findMatch('a.b axb', compileMatcher('a.b', opts()))).toEqual([0, 3])
    expect(findMatch('x = 42;', compileMatcher('\\d+', opts({ regex: true })))).toEqual([4, 2])
    expect(compileMatcher('(', opts({ regex: true }))).toBeNull()
  })

  it('builds git grep args with flags and pathspecs', () => {
    const a = buildGitGrepArgs('x', opts({ wholeWords: true }), ['*.ts', '!*.d.ts'], 'src')
    expect(a).toContain('-F')
    expect(a).toContain('-i')
    expect(a).toContain('-w')
    expect(a).toContain(':(glob)src/**/*.ts')
    expect(a).toContain(':(exclude,glob)src/**/*.d.ts')
    expect(buildGitGrepArgs('x', opts({ regex: true, matchCase: true }), [], '')).not.toContain('-i')
  })

  it('builds grep fallback args', () => {
    const a = buildGrepArgs('x', opts({ regex: true }), ['*.py'])
    expect(a).toContain('-E')
    expect(a).toContain('--include=*.py')
    expect(a.slice(-3)).toEqual(['-e', 'x', '.'])
  })

  it('parses git grep --column output into 0-based hits', () => {
    const out = 'src/a.ts:3:7:const foo = 1\nb.py:10:1:Foo()\n'
    const hits = parseGrepOutput(out, '/root', 'foo', opts(), true)
    expect(hits).toEqual([
      { path: '/root/src/a.ts', line: 3, column: 6, length: 3, text: 'const foo = 1' },
      { path: '/root/b.py', line: 10, column: 0, length: 3, text: 'Foo()' }
    ])
  })

  it('parses grep output without column and caps results', () => {
    const out = './a.txt:1:12:00 foo\n'.repeat(5)
    const hits = parseGrepOutput(out, '/r', 'foo', opts(), false, 2)
    expect(hits).toHaveLength(2)
    expect(hits[0]).toMatchObject({ path: '/r/a.txt', line: 1, column: 6, text: '12:00 foo' })
  })
})
