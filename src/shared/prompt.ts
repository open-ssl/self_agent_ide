import type { AgentMode, CustomCommand, PromptVars } from './types'

/** Replace {{selection}}, {{file}}, {{branch}} placeholders. Unknown vars become empty. */
export function fillVars(template: string, vars: PromptVars): string {
  return template.replace(/\{\{\s*(selection|file|branch)\s*\}\}/g, (_, key: keyof PromptVars) => vars[key] ?? '')
}

function join(parts: string[]): string {
  return parts.map((p) => p.trim()).filter(Boolean).join('\n\n')
}

/**
 * Final prompt = mode.prefix + command.prefix + user text + command.suffix + mode.suffix.
 * Any part may be empty. This same function powers the settings preview and the real send,
 * so the preview always matches what the agent receives.
 */
export function buildPrompt(
  text: string,
  mode: Pick<AgentMode, 'prefix' | 'suffix'>,
  command: Pick<CustomCommand, 'prefix' | 'suffix'> | undefined,
  vars: PromptVars
): string {
  return join([
    fillVars(mode.prefix, vars),
    command ? fillVars(command.prefix, vars) : '',
    text,
    command ? fillVars(command.suffix, vars) : '',
    fillVars(mode.suffix, vars)
  ])
}

/** Parse "/name rest of text" from the composer. */
export function parseSlash(text: string): { name: string; rest: string } | null {
  const m = /^\/([\w-]+)(?:\s+([\s\S]*))?$/.exec(text.trim())
  return m ? { name: m[1], rest: m[2] ?? '' } : null
}
