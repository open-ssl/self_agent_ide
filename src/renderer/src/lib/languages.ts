import { monaco } from './monaco'

/**
 * Language detection for every file: by exact file name first (Dockerfile, Makefile, …), then by
 * extension, then Monaco's own registry. Adds small Monarch grammars for formats Monaco lacks.
 */

const BY_NAME: [RegExp, string][] = [
  [/^(Dockerfile|Containerfile)(\..*)?$/i, 'dockerfile'],
  [/^(GNUmakefile|Makefile|makefile)$|\.mk$/, 'makefile'],
  [/^Caddyfile(\..*)?$/, 'caddyfile'],
  [/^\.env(\..*)?$|\.env$/, 'dotenv'],
  [/^\.(git|docker|npm|prettier|eslint|hg)ignore$|^\.gitattributes$|^\.editorconfig$|^CODEOWNERS$/, 'ignore'],
  [/^(\.bashrc|\.bash_profile|\.zshrc|\.zprofile|\.profile|\.zshenv)$/, 'shell'],
  [/^(Gemfile|Rakefile|Podfile|Vagrantfile)$/, 'ruby'],
  [/^(Jenkinsfile)$/, 'groovy'],
  [/^(pnpm-lock|yarn)\.ya?ml$|^\.?.*\.ya?ml$/, 'yaml'],
  [/^\.?(babelrc|eslintrc|prettierrc|swcrc)$/, 'json'],
  [/^(tsconfig|jsconfig)(\..+)?\.json$/, 'json']
]

const BY_EXT: Record<string, string> = {
  toml: 'toml', lock: 'toml', ini: 'ini', cfg: 'ini', conf: 'ini', properties: 'ini',
  mdx: 'markdown', markdown: 'markdown', vue: 'html', svelte: 'html', astro: 'html',
  jsonc: 'json', json5: 'json', ndjson: 'json', webmanifest: 'json', har: 'json',
  mjs: 'javascript', cjs: 'javascript', mts: 'typescript', cts: 'typescript',
  zsh: 'shell', bash: 'shell', fish: 'shell', command: 'shell',
  tf: 'hcl', tfvars: 'hcl', hcl: 'hcl', proto: 'protobuf', gql: 'graphql', graphql: 'graphql',
  txt: 'plaintext', log: 'log', csv: 'plaintext', tsv: 'plaintext'
}

let registered = false
function registerExtraLanguages() {
  if (registered) return
  registered = true
  const add = (id: string, tokens: monaco.languages.IMonarchLanguage, comment?: string) => {
    if (!monaco.languages.getLanguages().some((l) => l.id === id)) monaco.languages.register({ id })
    monaco.languages.setMonarchTokensProvider(id, tokens)
    if (comment) monaco.languages.setLanguageConfiguration(id, { comments: { lineComment: comment }, brackets: [['{', '}'], ['[', ']'], ['(', ')']], autoClosingPairs: [{ open: '{', close: '}' }, { open: '[', close: ']' }, { open: '(', close: ')' }, { open: '"', close: '"' }] })
  }
  add('toml', {
    tokenizer: {
      root: [
        [/#.*$/, 'comment'],
        [/^\s*\[\[?[^\]]+\]\]?/, 'type'],
        [/[A-Za-z0-9_.\-"]+(?=\s*=)/, 'variable'],
        [/"""/, 'string', '@mlstring'],
        [/"([^"\\]|\\.)*"/, 'string'],
        [/'[^']*'/, 'string'],
        [/\b(true|false)\b/, 'keyword'],
        [/\d{4}-\d{2}-\d{2}[T\d:.Z+-]*/, 'number'],
        [/[+-]?\d[\d_]*(\.\d+)?([eE][+-]?\d+)?/, 'number']
      ],
      mlstring: [[/"""/, 'string', '@pop'], [/./, 'string']]
    }
  }, '#')
  add('dotenv', {
    tokenizer: {
      root: [
        [/#.*$/, 'comment'],
        [/^\s*(export\s+)?[A-Za-z_][A-Za-z0-9_.]*(?==)/, 'variable'],
        [/=/, 'delimiter'],
        [/"([^"\\]|\\.)*"|'[^']*'/, 'string'],
        [/\$\{?[A-Za-z_][A-Za-z0-9_]*\}?/, 'constant'],
        [/[^#\s]+/, 'string']
      ]
    }
  }, '#')
  add('ignore', { tokenizer: { root: [[/#.*$/, 'comment'], [/^!.*$/, 'keyword'], [/[*?[\]]/, 'constant'], [/[^*?[\]#]+/, '']] } }, '#')
  add('makefile', {
    tokenizer: {
      root: [
        [/#.*$/, 'comment'],
        [/^[A-Za-z0-9_.%\/ -]+(?=:(?!=))/, 'function'],
        [/^\.(PHONY|DEFAULT|SUFFIXES|SILENT|ONESHELL)\b/, 'keyword'],
        [/^\s*(ifeq|ifneq|ifdef|ifndef|else|endif|include|define|endef|export)\b/, 'keyword'],
        [/\$[({][^)}]+[)}]|\$[@<^*?%]/, 'constant'],
        [/^[A-Za-z_][A-Za-z0-9_]*\s*(?=[:?+!]?=)/, 'variable'],
        [/"([^"\\]|\\.)*"|'[^']*'/, 'string']
      ]
    }
  }, '#')
  add('caddyfile', {
    tokenizer: {
      root: [
        [/#.*$/, 'comment'],
        [/^\S+(?=\s*\{)/, 'type'],
        [/\{[$]?[A-Za-z_.]+\}/, 'constant'],
        [/@[A-Za-z_][\w-]*/, 'tag'],
        [/^\s*[a-z_]+/, 'keyword'],
        [/"([^"\\]|\\.)*"/, 'string'],
        [/\b\d+\b/, 'number']
      ]
    }
  }, '#')
  add('log', {
    tokenizer: {
      root: [
        [/\b(ERROR|FATAL|CRITICAL|Exception|Traceback)\b.*$/, 'invalid'],
        [/\b(WARN|WARNING)\b/, 'constant'],
        [/\b(INFO|DEBUG|TRACE)\b/, 'comment'],
        [/\d{4}-\d{2}-\d{2}[T ][\d:.,]+Z?/, 'number'],
        [/"([^"\\]|\\.)*"/, 'string']
      ]
    }
  })
}

/** Monaco language id for a path. */
export function languageFor(path: string): string {
  registerExtraLanguages()
  if (typeof path !== 'string') return 'plaintext'
  const name = path.split('/').pop() ?? path
  for (const [re, id] of BY_NAME) if (re.test(name)) return id
  const ext = name.includes('.') ? name.split('.').pop()!.toLowerCase() : ''
  if (BY_EXT[ext]) return BY_EXT[ext]
  const known = monaco.languages.getLanguages().find((l) => l.extensions?.includes('.' + ext) || l.filenames?.includes(name))
  return known?.id ?? 'plaintext'
}

const colorCache = new Map<string, string>()

/** Syntax-coloured HTML for one line (used in search results). Cached; safe for plain text. */
export async function colorizeLine(text: string, path: string): Promise<string> {
  const lang = languageFor(path)
  const key = lang + '\0' + text
  const hit = colorCache.get(key)
  if (hit !== undefined) return hit
  let html: string
  try {
    html = await monaco.editor.colorize(text, lang, { tabSize: 4 })
    html = html.replace(/<br\/?>$/, '')
  } catch {
    html = text.replace(/[&<>]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' })[c]!)
  }
  if (colorCache.size > 5000) colorCache.clear()
  colorCache.set(key, html)
  return html
}

/** Wrap the [start, start+len) character range of an element's text in <mark> nodes (across spans). */
export function markRange(root: HTMLElement, start: number, len: number, className: string) {
  if (len <= 0) return
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  const parts: { node: Text; from: number; to: number }[] = []
  let pos = 0
  for (let n = walker.nextNode() as Text | null; n; n = walker.nextNode() as Text | null) {
    const t = n.data.replace(/ /g, ' ')
    const a = Math.max(start, pos)
    const b = Math.min(start + len, pos + t.length)
    if (a < b) parts.push({ node: n, from: a - pos, to: b - pos })
    pos += t.length
    if (pos >= start + len) break
  }
  for (const { node, from, to } of parts) {
    const mid = node.splitText(from)
    mid.splitText(to - from)
    const mark = document.createElement('mark')
    mark.className = className
    mid.parentNode!.replaceChild(mark, mid)
    mark.appendChild(mid)
  }
}
