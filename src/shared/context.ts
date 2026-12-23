import type { AppSettings } from './types'

/** Claude Code auto-compacts near the window; assume ~87% of it. */
export const COMPACT_RATIO = 0.87
/** Default cap of the auto-compaction point (1M windows would otherwise compact very late). */
export const DEFAULT_MAX_COMPACT_TOKENS = 220_000
export const DEFAULT_SOFT_WARN_TOKENS = 160_000
export const SOFT_WARN_RATIO = 0.75
/** Session cache reads above this get a warning in the context inspector. */
export const SESSION_CACHE_READ_WARN = 10_000_000
/** Offer a briefing on a research → coding switch only above this context size. */
export const BRIEF_MIN_TOKENS = 60_000

export const RESEARCH_MODES = ['safe', 'plan', 'deep']
export const CODING_MODES = ['code', 'bug']

export const DEFAULT_NEW_CHAT_AT_K = 150
/** A chat working through a plan keeps going in one thread (its cache stays warm) until this size;
 *  tool-call counts do not count against it. Go: agent.planChatAtK. */
export const PLAN_CHAT_AT_K = 800
export const DEFAULT_HANDOVER_TOOL_CALLS = 120
/** Share of a limit at which the budget turns to "near". */
export const BUDGET_NEAR_RATIO = 0.8

export interface SessionBudget {
  toolCalls: number
  toolLimit: number
  usedK: number
  ctxLimitK: number
  /** ok · near (≥ 80% of a limit) · over (a limit reached) */
  level: 'ok' | 'near' | 'over'
  /** Why the thread is near/over budget ('' when ok). */
  reason: string
}

/** Thread budget: tool calls and context size against settings (0 = that limit is off). */
export function sessionBudget(
  chat: { sessionToolCalls?: number; context?: { usedTokens: number } | null; plan?: unknown } | null | undefined,
  s?: Pick<AppSettings, 'newChatAtK' | 'handoverAtToolCalls'> | null
): SessionBudget {
  const toolCalls = chat?.sessionToolCalls ?? 0
  const usedK = Math.round((chat?.context?.usedTokens ?? 0) / 1000)
  const planned = !!chat?.plan
  const toolLimit = planned ? 0 : s?.handoverAtToolCalls ?? DEFAULT_HANDOVER_TOOL_CALLS
  const ctxLimitK = planned ? Math.max(PLAN_CHAT_AT_K, s?.newChatAtK ?? 0) : s?.newChatAtK ?? DEFAULT_NEW_CHAT_AT_K
  const parts: [number, number, string][] = [
    [toolCalls, toolLimit, `${toolCalls} tool calls (limit ${toolLimit})`],
    [usedK, ctxLimitK, `~${usedK}k tokens (limit ${ctxLimitK}k)`]
  ]
  const over = parts.filter(([v, l]) => l > 0 && v >= l)
  const near = parts.filter(([v, l]) => l > 0 && v >= l * BUDGET_NEAR_RATIO)
  const level = over.length ? 'over' : near.length ? 'near' : 'ok'
  const reason = (over.length ? over : near).map((p) => p[2]).join(', ')
  return { toolCalls, toolLimit, usedK, ctxLimitK, level, reason }
}

type Ctx = Pick<AppSettings, 'maxCompactTokens' | 'softWarnTokens'> | null | undefined

/** min(window × ratio, maxCompactTokens); maxCompactTokens 0 = no cap. */
export function effectiveCompactLimit(contextWindow: number, s?: Ctx): number {
  const byWindow = Math.round(contextWindow * COMPACT_RATIO)
  const cap = s?.maxCompactTokens ?? DEFAULT_MAX_COMPACT_TOKENS
  return cap > 0 ? Math.min(byWindow, cap) : byWindow
}

/** Soft warning: the configured value, else min(160k, 75% of the compaction limit). Never above the limit. */
export function softWarnTokens(limit: number, s?: Ctx): number {
  const v = s?.softWarnTokens
  if (v && v > 0) return Math.min(v, limit)
  return Math.round(Math.min(DEFAULT_SOFT_WARN_TOKENS, limit * SOFT_WARN_RATIO))
}

const norm = (id: string | undefined) => (id ?? '').toLowerCase()
const isResearch = (id: string | undefined) => RESEARCH_MODES.includes(norm(id))
const isCoding = (id: string | undefined) => CODING_MODES.includes(norm(id))

/** Switching from an exploration mode (Safe, Plan, Deep) to a coding one (Code, Bug). */
export function isPhaseSwitch(from: string | undefined, to: string | undefined): boolean {
  return isResearch(from) && isCoding(to)
}

/** A briefing is worth offering: a phase switch with enough accumulated context. */
export function shouldOfferBrief(from: string | undefined, to: string | undefined, usedTokens: number): boolean {
  return isPhaseSwitch(from, to) && usedTokens > BRIEF_MIN_TOKENS
}

/** Rough size of a briefing that replaces the history: tokens it frees. */
export function briefSavings(usedTokens: number, systemTokens = 0): number {
  const brief = 3_000
  return Math.max(0, Math.round(usedTokens - systemTokens - brief))
}

export const BRIEF_PROMPT = `Write a technical briefing of this exploration so a fresh session can start coding from it without the raw history. Use these sections, be concise and specific (paths, symbols, commands):
## Goal
## Files and findings verified
## Constraints and decisions
## Plan of changes
Do not change any files. Reply with the briefing only.`
