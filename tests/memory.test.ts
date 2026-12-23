import { describe, expect, it } from 'vitest'
import { memoryText, projectMemoryFolder } from '../src/shared/defaults'

describe('memory is per project', () => {
  const vault = { kind: 'vault', path: '/Users/a/Vault', server: '', folder: 'MCP Memory', instructions: '' }
  it('vault instructions point at the project folder', () => {
    const a = memoryText(vault, 'my-project')
    const b = memoryText(vault, 'self_agent_ide')
    expect(a).toContain('/Users/a/Vault/MCP Memory/my-project/')
    expect(a).not.toContain('self_agent_ide')
    expect(b).toContain('/Users/a/Vault/MCP Memory/self_agent_ide/')
  })
  it('MCP instructions use the project folder too', () => {
    expect(memoryText({ server: 'obsidian', folder: 'MCP Memory', instructions: '' }, 'my-project')).toContain('"MCP Memory/my-project"')
  })
  it('custom instructions without {project} still get a per-project folder', () => {
    expect(memoryText({ ...vault, instructions: 'write to {vault}/{folder}' }, 'p')).toBe('write to /Users/a/Vault/MCP Memory/p')
  })
  it('folder names are safe', () => {
    expect(projectMemoryFolder('M', 'a/b:c')).toBe('M/a_b_c')
  })
})

describe('memory scopes', () => {
  const vault = { kind: 'vault', path: '/V', server: '', folder: 'MCP Memory', instructions: '' }
  it('reads the whole scope, writes its own project folder', () => {
    const t = memoryText(vault, 'my-project', 'trading')
    expect(t).toContain('search "/V/MCP Memory/trading/"')
    expect(t).toContain('note in "/V/MCP Memory/trading/my-project/"')
  })
  it('scopeOf finds the project group', async () => {
    const { scopeOf } = await import('../src/shared/defaults')
    expect(scopeOf([{ name: 'trading', projects: ['/a', '/b'] }], '/b')).toBe('trading')
    expect(scopeOf([{ name: 'trading', projects: ['/a'] }], '/c')).toBeUndefined()
  })
})
