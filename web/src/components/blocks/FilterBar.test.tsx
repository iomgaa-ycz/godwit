import '../../i18n'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { FilterBar, type FilterDef } from './FilterBar'

beforeEach(() => vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} }))
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const tick = () => act(() => new Promise<void>((done) => setTimeout(done, 0)))
const filter = (key: string, value?: string): FilterDef => ({ key, label: `label-${key}`, value, options: [{ value: 'x', label: 'x' }, { value: 'y', label: 'y' }] })

test('the fifth filter and the ones after it sit in the "more filters" panel, the first of them has focus, changing one reports it and keeps the panel open, and the count of the active ones shows on the trigger', async () => {
  const changed = vi.fn()
  render(<FilterBar filters={[filter('a'), filter('b'), filter('c'), filter('d'), filter('e'), filter('f', 'y')]} onChange={changed} />)
  const trigger = screen.getByRole('button', { name: /更多筛选/ })
  expect(within(trigger).getByText('1')).toBeTruthy()
  expect(screen.queryByRole('dialog')).toBeNull()
  fireEvent.click(trigger)
  await tick()
  const panel = screen.getByRole('dialog', { name: '更多筛选' })
  const first = within(panel).getByRole('combobox', { name: 'label-e' })
  expect(within(panel).getByRole('combobox', { name: 'label-f' })).toBeTruthy()
  expect(document.activeElement).toBe(first)
  fireEvent.change(first, { target: { value: 'x' } })
  expect(changed).toHaveBeenCalledWith('e', 'x')
  await tick()
  expect(screen.getByRole('dialog', { name: '更多筛选' })).toBeTruthy()
})
