// @vitest-environment jsdom
import * as React from 'react'
import { createRoot } from 'react-dom/client'
import { act } from 'react-dom/test-utils'
import { expect, it } from 'vitest'
import { EvidenceReport, TestHookBadge } from './EvidenceReport'

function render(el: React.ReactElement): HTMLElement {
  const host = document.createElement('div')
  act(() => {
    createRoot(host).render(el)
  })
  return host
}

it('shows the empty state', () => {
  expect(render(React.createElement(EvidenceReport, { items: [] })).textContent).toBe('No checks reported')
})

it('renders rows with result colors', () => {
  const host = render(
    React.createElement(EvidenceReport, {
      items: [
        { id: 'R1', requirement: 'A', check: 'c', result: 'pass', proof: 'ok' },
        { id: 'R2', requirement: 'B', check: 'c', result: 'fail', proof: 'bad' }
      ]
    })
  )
  expect(host.querySelectorAll('tbody tr')).toHaveLength(2)
  expect(host.querySelector('[data-result="pass"]')?.className).toContain('text-success')
  expect(host.querySelector('[data-result="fail"]')?.className).toContain('text-destructive')
})

it('renders the hook badge', () => {
  expect(render(React.createElement(TestHookBadge, { result: 'fail' })).textContent).toBe('TEST-HOOK: fail')
})
