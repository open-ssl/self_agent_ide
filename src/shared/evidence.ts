import type { EvidenceItem } from './types'

const HEADING = /^#{1,6}\s*evidence report\s*$/i
const ROW = /^\s*[-*]\s*\[(R\d+)\]\s*(.*)$/i

/** Splits on " | " and reads the `check:`, `result:` and `proof:` fields. */
function parseRow(line: string): EvidenceItem | null {
  const m = ROW.exec(line)
  if (!m) return null
  const parts = m[2].split('|').map((p) => p.trim())
  const requirement = parts[0] ?? ''
  let check = ''
  let result: EvidenceItem['result'] = 'not_run'
  const proof: string[] = []
  let inProof = false
  for (const part of parts.slice(1)) {
    const f = /^(check|result|proof)\s*:\s*(.*)$/i.exec(part)
    if (f && !inProof) {
      const key = f[1].toLowerCase()
      if (key === 'check') check = f[2]
      else if (key === 'result') {
        const v = f[2].trim().toLowerCase()
        result = v === 'pass' || v === 'fail' ? v : 'not_run'
      } else {
        inProof = true
        proof.push(f[2])
      }
    } else if (inProof) {
      // A "|" inside the proof text belongs to the proof.
      proof.push(part)
    }
  }
  return { id: m[1].toUpperCase(), requirement, check, result, proof: proof.join(' | ') }
}

/** Parses the `## Evidence report` block from an agent message. Returns [] when absent or empty. */
export function parseEvidence(text: string): EvidenceItem[] {
  const lines = text.split('\n')
  const start = lines.findIndex((l) => HEADING.test(l.trim()))
  if (start < 0) return []
  const items: EvidenceItem[] = []
  for (const line of lines.slice(start + 1)) {
    if (/^#{1,6}\s/.test(line.trim())) break
    const item = parseRow(line)
    if (item) items.push(item)
  }
  return items
}

/** Reads a hook message ("TEST-HOOK: pass|fail ..."); null when it is not one. */
export function parseTestHook(text: string): 'pass' | 'fail' | null {
  const m = /^\s*TEST-HOOK:\s*(pass|fail)\b/i.exec(text)
  return m ? (m[1].toLowerCase() as 'pass' | 'fail') : null
}
