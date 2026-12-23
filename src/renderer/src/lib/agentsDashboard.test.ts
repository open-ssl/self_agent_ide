// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import { runAction } from './actions'
import { useApp } from '../store/app'

describe('agentsDashboard action', () => {
  beforeEach(() => {
    useApp.getState().setHubDashboard(false)
    useApp.getState().setView('ide')
  })

  it('opens the dashboard from the IDE view', async () => {
    await runAction('agentsDashboard')
    const st = useApp.getState()
    expect(st.view).toBe('agents')
    expect(st.hubDashboard).toBe(true)
  })

  it('returns to the IDE when the dashboard is already open', async () => {
    await runAction('agentsDashboard')
    await runAction('agentsDashboard')
    expect(useApp.getState().view).toBe('ide')
  })

  it('turns the dashboard on when the agents view shows a chat', async () => {
    useApp.getState().setView('agents')
    await runAction('agentsDashboard')
    expect(useApp.getState().hubDashboard).toBe(true)
    expect(useApp.getState().view).toBe('agents')
  })
})
