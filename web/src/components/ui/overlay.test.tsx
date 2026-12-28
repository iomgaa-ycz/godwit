import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import {
  captureOverlayOpener,
  isCommandOverlayActive,
  isFocusableTarget,
  prepareCommandOverlayOpen,
  resolveTransientTrigger,
  setCommandOverlayActive,
  useReturnFocus,
} from './overlay'

afterEach(() => {
  setCommandOverlayActive(false)
  cleanup()
  vi.restoreAllMocks()
})

test('isFocusableTarget accepts HTML and SVG elements while rejecting document body and root', () => {
  const btn = document.createElement('button')
  const rect = document.createElementNS('http://www.w3.org/2000/svg', 'rect')
  expect(isFocusableTarget(btn)).toBe(true)
  expect(isFocusableTarget(rect)).toBe(true)
  expect(isFocusableTarget(document.body)).toBe(false)
  expect(isFocusableTarget(document.documentElement)).toBe(false)
  expect(isFocusableTarget(null)).toBe(false)
})

test('resolveTransientTrigger and captureOverlayOpener resolve elements inside .pop/.tip/.menu back to their aria-controls trigger', () => {
  render(
    <div>
      <button type="button" aria-controls="pop-1">
        Trigger
      </button>
      <div id="pop-1" className="pop">
        <button type="button">Inside Popover</button>
      </div>
    </div>,
  )
  const trigger = screen.getByRole('button', { name: 'Trigger' })
  const inside = screen.getByRole('button', { name: 'Inside Popover' })
  expect(resolveTransientTrigger(inside)).toBe(trigger)
  expect(captureOverlayOpener(inside)).toEqual({ opener: inside, fallbackOpener: trigger })
  expect(resolveTransientTrigger(trigger)).toBeNull()
})

test('useReturnFocus resolves transient menu/popover triggers and restores SVG focus with preventScroll', () => {
  const holder: { close: ((e: Event) => void) | null } = { close: null }
  function Harness() {
    const [open, setOpen] = useState(false)
    holder.close = useReturnFocus(open, undefined, '.cmd')
    return (
      <div>
        <button type="button" aria-controls="menu-1">
          Menu Trigger
        </button>
        <div id="menu-1" className="menu">
          <button type="button">Menu Action</button>
        </div>
        <svg width="20" height="20">
          <rect data-testid="point" tabIndex={0} width="10" height="10" />
        </svg>
        <button type="button" onClick={() => setOpen((o) => !o)}>
          Toggle
        </button>
      </div>
    )
  }

  render(<Harness />)
  const menuTrigger = screen.getByRole('button', { name: 'Menu Trigger' })
  const menuAction = screen.getByRole('button', { name: 'Menu Action' })
  const point = screen.getByTestId('point') as unknown as SVGElement

  // Focus inside .menu resolves to Menu Trigger
  fireEvent.focusIn(menuAction)
  const triggerSpy = vi.spyOn(menuTrigger, 'focus')
  const ev1 = new Event('close', { cancelable: true })
  holder.close?.(ev1)
  expect(ev1.defaultPrevented).toBe(true)
  expect(triggerSpy).toHaveBeenCalledWith({ preventScroll: true })

  // Focus on SVG data point returns directly to the SVG element
  fireEvent.focusIn(point)
  const svgSpy = vi.spyOn(point, 'focus')
  const ev2 = new Event('close', { cancelable: true })
  holder.close?.(ev2)
  expect(ev2.defaultPrevented).toBe(true)
  expect(svgSpy).toHaveBeenCalledWith({ preventScroll: true })
})

test('prepareCommandOverlayOpen marks command overlay active before dispatching Escape for open menus', () => {
  const seenStates: boolean[] = []
  const onEscape = (e: KeyboardEvent) => {
    if (e.key === 'Escape') seenStates.push(isCommandOverlayActive())
  }
  document.addEventListener('keydown', onEscape)
  render(<div className="menu" />)
  try {
    expect(isCommandOverlayActive()).toBe(false)
    prepareCommandOverlayOpen()
    expect(isCommandOverlayActive()).toBe(true)
    expect(seenStates).toEqual([true])
  } finally {
    document.removeEventListener('keydown', onEscape)
  }
})
