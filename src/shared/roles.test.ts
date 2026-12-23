import { describe, expect, it } from 'vitest'
import { DEFAULT_MODES, DEFAULT_SETTINGS, resolveModeModels, resolveModeRoles } from './defaults'
import { AGENT_ROLES, type AgentMode, type RoleBinding } from './types'

const mode = (patch: Partial<AgentMode> = {}): AgentMode => ({
  id: 'm',
  label: 'M',
  heavyModel: 'heavy-x',
  midModel: 'mid-x',
  lightModel: 'light-x',
  supervisor: false,
  primary: 'heavy',
  prefix: '',
  suffix: '',
  permissionMode: 'default',
  allowedTools: [],
  disallowedTools: [],
  safeGuard: false,
  bashAllowlist: [],
  ...patch
})

describe('AGENT_ROLES', () => {
  it('has exactly five roles', () => {
    expect(AGENT_ROLES).toEqual(['supervisor', 'scout', 'executor', 'reviewer', 'utility'])
  })
})

describe('resolveModeRoles', () => {
  it('keeps a legacy mode on tiers: no roles, globals not applied', () => {
    expect(resolveModeRoles(mode(), DEFAULT_SETTINGS.roles)).toEqual({})
  })

  it('maps legacy tiers when the mode has roles', () => {
    const out = resolveModeRoles(mode({ roles: {} }), undefined)
    expect(out.supervisor?.model).toBe('heavy-x')
    expect(out.scout?.model).toBe('mid-x')
    expect(out.executor?.model).toBe('mid-x')
    expect(out.reviewer?.model).toBe('mid-x')
    expect(out.utility?.model).toBe('light-x')
  })

  it('applies global bindings over legacy tiers', () => {
    const globals: Partial<Record<(typeof AGENT_ROLES)[number], RoleBinding>> = {
      supervisor: { model: 'global-sup', effort: 'high' },
      utility: { model: 'global-util', effort: 'low', thinking: false }
    }
    const out = resolveModeRoles(mode({ roles: {} }), globals)
    expect(out.supervisor).toEqual({ model: 'global-sup', effort: 'high' })
    expect(out.utility).toEqual({ model: 'global-util', effort: 'low', thinking: false })
    // Roles without a global binding fall back to legacy tiers.
    expect(out.executor?.model).toBe('mid-x')
  })

  it('mode overrides win, empty values inherit global', () => {
    const globals: Partial<Record<(typeof AGENT_ROLES)[number], RoleBinding>> = {
      executor: { model: 'global-exec', effort: 'high', thinking: true }
    }
    const out = resolveModeRoles(
      mode({ roles: { executor: { model: 'mode-exec', effort: '', thinking: false } } }),
      globals
    )
    expect(out.executor).toEqual({ model: 'mode-exec', effort: 'high', thinking: false })

    const inherited = resolveModeRoles(mode({ roles: { executor: { model: '' } } }), globals)
    expect(inherited.executor).toEqual({ model: 'global-exec', effort: 'high', thinking: true })
  })

  it('null disables a role', () => {
    const out = resolveModeRoles(mode({ roles: { reviewer: null } }), DEFAULT_SETTINGS.roles)
    expect(out.reviewer).toBeNull()
    expect(out.executor).not.toBeNull()
  })

  it('honours false thinking from globals and defaults', () => {
    const out = resolveModeRoles(mode({ roles: {} }), DEFAULT_SETTINGS.roles)
    expect(out.utility).toEqual({ model: 'light-x', effort: 'low', thinking: false })
    expect(out.scout).toEqual({ model: 'mid-x', effort: 'high' })
    expect('thinking' in (out.scout ?? {})).toBe(false)
  })

  it('does not mutate the mode or the globals', () => {
    const m = mode({ roles: { executor: { model: 'mode-exec' } } })
    const globals: Partial<Record<(typeof AGENT_ROLES)[number], RoleBinding>> = {
      executor: { model: 'global-exec', effort: 'high' }
    }
    const snapshotMode = JSON.stringify(m)
    const snapshotGlobals = JSON.stringify(globals)
    const out = resolveModeRoles(m, globals)
    expect(JSON.stringify(m)).toBe(snapshotMode)
    expect(JSON.stringify(globals)).toBe(snapshotGlobals)
    expect(out.executor).not.toBe(globals.executor)
    expect(out).not.toBe(m.roles)
  })
})

describe('built-in modes', () => {
  it('keep role bindings and legacy tier fields', () => {
    for (const m of DEFAULT_MODES) {
      expect(m.roles).toBeDefined()
      expect(typeof m.heavyModel).toBe('string')
      expect(typeof m.lightModel).toBe('string')
    }
  })

  it('ships the compact mode set run by lead agents', () => {
    // TEST-CHANGE: logic changed on purpose: the built-in Factory mode was added after Code.
    expect(DEFAULT_MODES.map((m) => m.id)).toEqual(['fast', 'code', 'factory', 'deep', 'bug', 'plan', 'gui', 'safe'])
    for (const m of DEFAULT_MODES) expect(m.routing).toBe('off')
    expect(DEFAULT_MODES.find((m) => m.id === 'safe')).toMatchObject({ pinned: false, safeGuard: true })
    expect(DEFAULT_MODES.find((m) => m.id === 'fast')?.supervisor).toBe(false)
    expect(DEFAULT_MODES.find((m) => m.id === 'deep')?.disallowedTools).toContain('Edit')
  })

  it('have five global role defaults', () => {
    const roles = DEFAULT_SETTINGS.roles
    expect(Object.keys(roles ?? {}).sort()).toEqual([...AGENT_ROLES].sort())
    for (const role of AGENT_ROLES) expect(roles?.[role]?.model).toBe('')
  })
})

describe('resolveModeModels', () => {
  it('still fills empty tier models from providers', () => {
    const out = resolveModeModels(mode({ heavyModel: '', midModel: '', lightModel: '' }), {
      heavyModel: 'opus',
      midModel: 'sonnet',
      smallModel: 'haiku'
    })
    expect(out).toMatchObject({ heavyModel: 'opus', midModel: 'sonnet', lightModel: 'haiku' })
  })
})
