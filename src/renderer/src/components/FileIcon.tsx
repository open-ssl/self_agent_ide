import { AlignLeft, Ban, Braces, Cog, File, FileImage, FileLock2, FileTerminal, KeyRound, Package, Scale } from 'lucide-react'
import { cn } from '@/lib/utils'

/** Small text badge like a standard IDE's JS / TS / Y / M↓ file icons. */
function Tag({ text, bg, fg = '#1E1F22', className }: { text: string; bg: string; fg?: string; className?: string }) {
  return (
    <span
      className={cn('inline-flex h-[14px] min-w-[14px] shrink-0 items-center justify-center rounded-[3px] px-[1px] font-sans text-[8px] font-extrabold leading-none tracking-tighter', className)}
      style={{ background: bg, color: fg }}
    >
      {text}
    </span>
  )
}

const TAGS: Record<string, { text: string; bg: string; fg?: string }> = {
  js: { text: 'JS', bg: '#E8C547' }, mjs: { text: 'JS', bg: '#E8C547' }, cjs: { text: 'JS', bg: '#E8C547' }, jsx: { text: 'JSX', bg: '#E8C547' },
  ts: { text: 'TS', bg: '#3D8FD6', fg: '#fff' }, mts: { text: 'TS', bg: '#3D8FD6', fg: '#fff' }, cts: { text: 'TS', bg: '#3D8FD6', fg: '#fff' }, tsx: { text: 'TSX', bg: '#3D8FD6', fg: '#fff' },
  py: { text: 'PY', bg: '#3B79B5', fg: '#F7D24A' }, pyi: { text: 'PY', bg: '#3B79B5', fg: '#F7D24A' },
  go: { text: 'GO', bg: '#2EB4C9', fg: '#fff' }, rs: { text: 'RS', bg: '#D7774A', fg: '#fff' }, java: { text: 'J', bg: '#D7774A', fg: '#fff' },
  kt: { text: 'KT', bg: '#9A6CE6', fg: '#fff' }, swift: { text: 'SW', bg: '#E8633D', fg: '#fff' }, rb: { text: 'RB', bg: '#C9473E', fg: '#fff' },
  php: { text: 'PHP', bg: '#7A86B8', fg: '#fff' }, c: { text: 'C', bg: '#5C8DD6', fg: '#fff' }, h: { text: 'H', bg: '#9A6CE6', fg: '#fff' },
  cpp: { text: 'C++', bg: '#5C8DD6', fg: '#fff' }, cs: { text: 'C#', bg: '#9A6CE6', fg: '#fff' },
  md: { text: 'M↓', bg: 'transparent', fg: '#5C9CF5' }, mdx: { text: 'M↓', bg: 'transparent', fg: '#5C9CF5' },
  yaml: { text: 'Y', bg: 'transparent', fg: '#D95C5C' }, yml: { text: 'Y', bg: 'transparent', fg: '#D95C5C' },
  toml: { text: 'T', bg: 'transparent', fg: '#C9A26B' }, ini: { text: 'INI', bg: 'transparent', fg: '#A9B7C6' },
  html: { text: '<>', bg: 'transparent', fg: '#E8753D' }, htm: { text: '<>', bg: 'transparent', fg: '#E8753D' }, vue: { text: 'V', bg: 'transparent', fg: '#41B883' },
  css: { text: '#', bg: 'transparent', fg: '#4C8FE0' }, scss: { text: '#', bg: 'transparent', fg: '#CF649A' }, less: { text: '#', bg: 'transparent', fg: '#4C8FE0' },
  sql: { text: 'SQL', bg: 'transparent', fg: '#E0A84C' }, proto: { text: 'PB', bg: 'transparent', fg: '#6FB56B' }, graphql: { text: 'GQ', bg: 'transparent', fg: '#E535AB' }
}

const IMAGES = new Set(['png', 'jpg', 'jpeg', 'gif', 'svg', 'webp', 'ico', 'icns', 'bmp'])

/** Coloured file-type icon (IDE-style). Size ~16px. */
export function FileIcon({ name, className }: { name: string; className?: string }) {
  const lower = name.toLowerCase()
  const ext = lower.includes('.') ? lower.slice(lower.lastIndexOf('.') + 1) : ''
  const icon = 'h-4 w-4 shrink-0'
  if (lower === '.gitignore' || lower === '.dockerignore' || lower === '.prettierignore' || lower === '.eslintignore') return <Ban className={cn(icon, 'text-[#A9B7C6]', className)} />
  if (lower === '.editorconfig' || lower.endsWith('rc') && lower.startsWith('.')) return <Cog className={cn(icon, 'text-[#A9B7C6]', className)} />
  if (lower === '.env' || lower.startsWith('.env')) return <KeyRound className={cn(icon, 'text-[#C9A26B]', className)} />
  if (lower === 'license' || lower === 'license.md' || lower === 'licence') return <Scale className={cn(icon, 'text-[#A9B7C6]', className)} />
  if (lower === 'makefile' || lower === 'dockerfile' || ext === 'sh' || ext === 'bash' || ext === 'zsh' || ext === 'fish') return <FileTerminal className={cn(icon, 'text-[#6FB56B]', className)} />
  if (lower === 'package.json') return <Package className={cn(icon, 'text-[#C9504A]', className)} />
  if (ext === 'lock' || lower.endsWith('-lock.json') || lower.endsWith('.lock.yaml') || lower === 'pnpm-lock.yaml') return <FileLock2 className={cn(icon, 'text-[#A9B7C6]', className)} />
  if (ext === 'json' || ext === 'jsonc' || ext === 'json5') return <Braces className={cn(icon, 'text-[#B07FE0]', className)} />
  if (IMAGES.has(ext)) return <FileImage className={cn(icon, 'text-[#6FB56B]', className)} />
  const tag = TAGS[ext]
  if (tag) return <Tag {...tag} className={cn('w-4', tag.bg === 'transparent' && 'text-[10px]', className)} />
  if (ext === 'txt' || ext === 'log' || ext === 'csv' || lower.startsWith('.git') || lower.startsWith('.npm')) return <AlignLeft className={cn(icon, 'text-[#A9B7C6]', className)} />
  return <File className={cn(icon, 'text-muted-foreground', className)} />
}

/**
 * Colour of a file name (tabs, Project tree): green = new (not in git or just added),
 * blue = changed (in git or unsaved edits), olive = ignored, default = unchanged.
 */
export function fileNameClass(gitStatus: string, dirty?: boolean, vsHead?: boolean): string {
  if (gitStatus === '?' || gitStatus === 'A') return 'text-[#629755]'
  if (gitStatus === 'D') return 'text-muted-foreground line-through'
  if (gitStatus === '!') return 'text-[#A0A033]'
  // Open file: what the editor holds now vs the last commit decides (edits undone = plain again).
  if (vsHead !== undefined) return vsHead ? 'text-[#6897BB]' : ''
  if (dirty || gitStatus === 'M' || gitStatus === 'R' || gitStatus === 'U') return 'text-[#6897BB]'
  return ''
}
