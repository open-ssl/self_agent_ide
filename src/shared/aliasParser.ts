import type { ShellAlias } from './types'

const VALID_NAME = /^[A-Za-z0-9_.:@+-]+$/

/** Strip one level of matching outer quotes and unescape. */
function unquote(v: string): string {
  if (v.length >= 2 && v[0] === "'" && v.endsWith("'")) return v.slice(1, -1).replace(/'\\''/g, "'")
  if (v.length >= 2 && v[0] === '"' && v.endsWith('"')) return v.slice(1, -1).replace(/\\(["\\$`])/g, '$1')
  return v.replace(/\\(.)/g, '$1')
}

/** Split `a='x y' b=z` into tokens, respecting quotes. Stops at an unquoted '#'. */
function tokenize(s: string): string[] {
  const out: string[] = []
  let cur = ''
  let q: string | null = null
  for (let i = 0; i < s.length; i++) {
    const c = s[i]
    if (q) {
      cur += c
      if (c === q && (q === "'" || s[i - 1] !== '\\')) q = null
    } else if (c === "'" || c === '"') {
      q = c
      cur += c
    } else if (c === '\\' && i + 1 < s.length) {
      cur += c + s[++i]
    } else if (/\s/.test(c)) {
      if (cur) out.push(cur), (cur = '')
    } else if (c === '#' && !cur) {
      break
    } else cur += c
  }
  if (cur) out.push(cur)
  return out
}

/** Index of the `=` that ends the alias name (the name itself may be quoted). */
function nameEnd(t: string): number {
  if (t[0] === '"' || t[0] === "'") {
    const close = t.indexOf(t[0], 1)
    return close > 0 && t[close + 1] === '=' ? close + 1 : -1
  }
  return t.indexOf('=')
}

function alias(name: string, value: string, line: number): ShellAlias {
  return VALID_NAME.test(name) ? { name, value, line } : { name, value, line, readonly: true }
}

/** Parse `alias name=value` lines from bash/zsh/sh rc files and `alias name value` from fish. */
export function parseAliases(content: string): ShellAlias[] {
  const res: ShellAlias[] = []
  content.split('\n').forEach((raw, idx) => {
    const line = raw.trim()
    const m = /^alias\s+(?:-g\s+|--\s+)?(.*)$/.exec(line)
    if (!m) return
    const tokens = tokenize(m[1])
    // fish: alias name 'value'
    if (tokens.length === 2 && !tokens[0].includes('=')) {
      res.push(alias(unquote(tokens[0]), unquote(tokens[1]), idx + 1))
      return
    }
    for (const t of tokens) {
      const eq = nameEnd(t)
      if (eq <= 0) continue
      res.push(alias(unquote(t.slice(0, eq)), unquote(t.slice(eq + 1)), idx + 1))
    }
  })
  return res
}

export function quoteValue(v: string): string {
  return `'${v.replace(/'/g, `'\\''`)}'`
}


/**
 * Rewrite only alias lines. Existing alias lines are replaced in place (first occurrence),
 * removed aliases are deleted, new ones are appended under a marker. Everything else is untouched.
 */
export function applyAliases(content: string, aliases: { name: string; value: string }[], fish = false): string {
  for (const a of aliases) if (!VALID_NAME.test(a.name)) throw new Error(`Invalid alias name: ${a.name}`)
  const wanted = new Map(aliases.map((a) => [a.name, a.value]))
  const written = new Set<string>()
  const fmt = (n: string, v: string) => (fish ? `alias ${n} ${quoteValue(v)}` : `alias ${n}=${quoteValue(v)}`)
  const lines = content.split('\n')
  const out: string[] = []
  for (let i = 0; i < lines.length; i++) {
    const parsed = parseAliases(lines[i])
    // Lines we cannot represent (no aliases, or names like "docker compose") stay as they are.
    if (!parsed.length || parsed.some((p) => p.readonly)) {
      out.push(lines[i])
      continue
    }
    // Unchanged single-alias line: keep it byte for byte (quotes, comments, spacing).
    if (parsed.length === 1 && wanted.get(parsed[0].name) === parsed[0].value && !written.has(parsed[0].name)) {
      out.push(lines[i])
      written.add(parsed[0].name)
      continue
    }
    const indent = /^\s*/.exec(lines[i])![0]
    for (const p of parsed) {
      if (!wanted.has(p.name) || written.has(p.name)) continue
      out.push(indent + fmt(p.name, wanted.get(p.name)!))
      written.add(p.name)
    }
  }
  const added = aliases.filter((a) => !written.has(a.name))
  if (added.length) {
    if (out.length && out[out.length - 1] !== '') out.push('')
    out.push('# aliases added by self_ide')
    for (const a of added) out.push(fmt(a.name, a.value))
    out.push('')
  }
  return out.join('\n')
}
