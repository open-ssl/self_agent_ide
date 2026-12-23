// Exports src/shared/defaults.ts as JSON for the Go backend (single source of truth).
import { writeFileSync } from 'node:fs'
const d = await import('../src/shared/defaults.ts')
const out = {
  settings: d.DEFAULT_SETTINGS,
  modes: d.DEFAULT_MODES,
  commands: d.DEFAULT_COMMANDS,
  bashAllowlist: d.DEFAULT_BASH_ALLOWLIST,
  fallbackContextWindow: d.FALLBACK_CONTEXT_WINDOW
}
writeFileSync(new URL('../internal/defaults/defaults.json', import.meta.url), JSON.stringify(out, null, 2) + '\n')
