import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import { Tabs } from './tabs'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function Two() {
  const [value, setValue] = useState('a')
  return <Tabs value={value} onChange={setValue} label="tabs" items={[{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }]} />
}

test('a press on a tab opens it and asks for no keyboard ring, and the other buttons of a mouse leave it alone', () => {
  const focus = vi.spyOn(HTMLElement.prototype, 'focus')
  render(<Two />)
  const b = screen.getByRole('tab', { name: 'B' })
  fireEvent.mouseDown(b, { button: 2 })
  fireEvent.mouseDown(b, { button: 0, ctrlKey: true })
  expect([focus.mock.calls.length, b.getAttribute('aria-selected')]).toEqual([0, 'false'])
  fireEvent.mouseDown(b, { button: 0 })
  expect(focus.mock.calls[0]).toEqual([expect.objectContaining({ focusVisible: false })])
  expect([document.activeElement, b.getAttribute('aria-selected')]).toEqual([b, 'true'])
})
