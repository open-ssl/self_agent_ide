import { memo, useEffect, useState, type ReactNode } from 'react'
import ReactMarkdown, { type Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { monaco } from '@/lib/monaco'
import { api } from '@/lib/utils'
import { bus } from '@/lib/bus'

const ALIASES: Record<string, string> = {
  ts: 'typescript', tsx: 'typescript', typescript: 'typescript', js: 'javascript', jsx: 'javascript', mjs: 'javascript', cjs: 'javascript', javascript: 'javascript',
  py: 'python', python: 'python', sh: 'shell', bash: 'shell', zsh: 'shell', shell: 'shell', console: 'shell',
  yml: 'yaml', yaml: 'yaml', json: 'json', jsonc: 'json', go: 'go', rs: 'rust', rust: 'rust', sql: 'sql', md: 'markdown', markdown: 'markdown',
  html: 'html', xml: 'xml', css: 'css', scss: 'scss', less: 'less', java: 'java', kt: 'kotlin', kotlin: 'kotlin', swift: 'swift', c: 'c', h: 'c', cpp: 'cpp', 'c++': 'cpp', cs: 'csharp', csharp: 'csharp',
  rb: 'ruby', ruby: 'ruby', php: 'php', dockerfile: 'dockerfile', toml: 'ini', ini: 'ini', lua: 'lua', diff: 'plaintext'
}

const colorCache = new Map<string, string>()

function CodeBlock({ code, lang }: { code: string; lang: string }) {
  const language = ALIASES[lang.toLowerCase()] ?? (lang ? lang.toLowerCase() : 'plaintext')
  const key = `${language}\u0000${code}`
  const [html, setHtml] = useState<string | null>(() => colorCache.get(key) ?? null)
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    const hit = colorCache.get(key)
    if (hit) return setHtml(hit)
    let alive = true
    const known = monaco.languages.getLanguages().some((l) => l.id === language)
    if (!known || language === 'plaintext') return setHtml(null)
    monaco.editor.setTheme('darcula')
    monaco.editor
      .colorize(code, language, { tabSize: 2 })
      .then((h) => {
        if (colorCache.size > 500) colorCache.clear()
        colorCache.set(key, h)
        if (alive) setHtml(h)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [key])
  return (
    <div className="my-2 overflow-hidden rounded-md border border-border bg-background">
      <div className="flex items-center justify-between border-b border-border px-2.5 py-1 text-[11px] text-muted-foreground">
        <span>{lang || 'text'}</span>
        <button
          className="hover:text-foreground"
          onClick={() => {
            void navigator.clipboard.writeText(code)
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
          }}
        >
          {copied ? 'Copied' : 'Copy'}
        </button>
      </div>
      {html ? (
        <pre className="overflow-x-auto p-2.5 font-mono text-[12px] leading-[1.5]" dangerouslySetInnerHTML={{ __html: html }} />
      ) : (
        <pre className="overflow-x-auto p-2.5 font-mono text-[12px] leading-[1.5]">{code}</pre>
      )}
    </div>
  )
}

const safeImg = (src?: string) => !!src && (/^https:\/\//i.test(src) || /^data:image\//i.test(src))

const components: Components = {
  h1: ({ children }) => <h1 className="mb-1 mt-3 text-[1.35em] font-semibold">{children}</h1>,
  h2: ({ children }) => <h2 className="mb-1 mt-3 text-[1.2em] font-semibold">{children}</h2>,
  h3: ({ children }) => <h3 className="mb-1 mt-2 text-[1.08em] font-semibold">{children}</h3>,
  h4: ({ children }) => <h4 className="mb-1 mt-2 font-semibold">{children}</h4>,
  h5: ({ children }) => <h5 className="mt-2 font-semibold">{children}</h5>,
  h6: ({ children }) => <h6 className="mt-2 font-semibold">{children}</h6>,
  p: ({ children }) => <p className="my-1.5 whitespace-pre-wrap">{children}</p>,
  ul: ({ children, className }) => <ul className={className?.includes('contains-task-list') ? 'my-1.5 ml-1 space-y-0.5' : 'my-1.5 ml-5 list-disc space-y-0.5'}>{children}</ul>,
  ol: ({ children, start }) => <ol start={start} className="my-1.5 ml-5 list-decimal space-y-0.5">{children}</ol>,
  li: ({ children, className }) => <li className={className?.includes('task-list-item') ? 'list-none [&>input]:mr-1.5 [&>input]:align-middle' : ''}>{children}</li>,
  input: ({ type, checked }) => (type === 'checkbox' ? <input type="checkbox" checked={!!checked} readOnly disabled /> : null),
  blockquote: ({ children }) => <blockquote className="my-2 border-l-2 border-primary/50 pl-3 text-muted-foreground">{children}</blockquote>,
  hr: () => <hr className="my-3 border-border" />,
  a: ({ href, children }) => (
    <a
      href={href}
      title={href}
      className="cursor-pointer text-primary hover:underline"
      onClick={(e) => {
        e.preventDefault()
        if (href && /^(https?:|mailto:)/i.test(href)) void api.app.openExternal(href)
        // Relative links (README → AGENTS.md) open in the editor of the Markdown preview.
        else if (href && !href.startsWith('#')) bus.emit('markdownLink', { spaceId: '', href })
      }}
    >
      {children}
    </a>
  ),
  img: ({ src, alt }) => (safeImg(src) ? <img src={src} alt={alt ?? ''} className="my-1 max-w-full rounded" /> : <span className="italic text-muted-foreground">{alt || '[image]'}</span>),
  table: ({ children }) => (
    <div className="my-2 max-w-full overflow-x-auto">
      <table className="border-collapse text-[0.95em]">{children}</table>
    </div>
  ),
  th: ({ children, style }) => <th style={style} className="border border-border bg-accent/50 px-2 py-1 text-left font-semibold">{children}</th>,
  td: ({ children, style }) => <td style={style} className="border border-border px-2 py-1 align-top">{children}</td>,
  pre: ({ children }) => <>{children}</>,
  code: ({ className, children }) => {
    const text = String(children ?? '')
    const m = /language-(\S+)/.exec(className ?? '')
    // Fenced blocks either carry a language or end with a newline; everything else is inline.
    if (m || text.endsWith('\n')) return <CodeBlock code={text.replace(/\n$/, '')} lang={m?.[1] ?? ''} />
    return <InlineCode text={text}>{children as ReactNode}</InlineCode>
  }
}

/**
 * Inline code (commands, paths, names): a click copies it. Selecting text with the mouse still
 * selects normally — only a plain click (no selection) copies.
 */
function InlineCode({ text, children }: { text: string; children: ReactNode }) {
  const [copied, setCopied] = useState(false)
  return (
    <code
      title={copied ? 'Copied' : 'Click to copy'}
      onClick={() => {
        if (window.getSelection()?.toString()) return
        void navigator.clipboard.writeText(text).then(() => {
          setCopied(true)
          setTimeout(() => setCopied(false), 1000)
        })
      }}
      className={
        'cursor-pointer rounded px-1 py-0.5 font-mono text-[0.88em] transition-colors ' +
        (copied ? 'bg-success/25 text-success' : 'bg-background text-[#CF8E6D] hover:bg-accent')
      }
    >
      {children}
    </code>
  )
}

import { planToMarkdown } from './planText'

const plugins = [remarkGfm]

/** GFM markdown for agent messages. Raw HTML is ignored (react-markdown default). */
export const Markdown = memo(function Markdown({ text }: { text: string }) {
  return (
    <div className="selectable min-w-0 break-words leading-relaxed">
      <ReactMarkdown remarkPlugins={plugins} components={components}>
        {planToMarkdown(text)}
      </ReactMarkdown>
    </div>
  )
})
