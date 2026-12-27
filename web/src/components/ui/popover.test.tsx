import '../../i18n'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { useState } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { Dialog } from './dialog'
import { Popover } from './popover'

beforeEach(() => vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} }))
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const tick = () => act(() => new Promise<void>((done) => setTimeout(done, 0)))
const press = (key: string) => fireEvent.keyDown(document.activeElement ?? document.body, { key })
const outsideClick = (el: Element) => {
  fireEvent.pointerDown(el, { button: 0, pointerType: 'mouse' })
  fireEvent.click(el)
}
const trigger = () => screen.getByRole('button', { name: '更多' })
const panel = () => screen.queryByRole('dialog', { name: '更多筛选' })

function Plain() {
  return (
    <>
      <button type="button">elsewhere</button>
      <Popover label="更多筛选" content={<select aria-label="account"><option value="">any</option><option value="a">a</option></select>}>
        更多
      </Popover>
    </>
  )
}

async function opened() {
  render(<Plain />)
  fireEvent.click(trigger())
  await tick()
  expect(panel()).not.toBeNull()
}

test('Esc closes the panel and puts focus back on the trigger', async () => {
  await opened()
  press('Escape')
  await tick()
  expect(panel()).toBeNull()
  expect(document.activeElement).toBe(trigger())
  expect(trigger().getAttribute('aria-expanded')).toBe('false')
})

test('a press outside closes it without pulling focus back, the trigger opens and closes it, a press inside keeps it open', async () => {
  await opened()
  const select = screen.getByLabelText('account') as HTMLSelectElement
  fireEvent.pointerDown(select, { button: 0, pointerType: 'mouse' })
  fireEvent.click(select)
  fireEvent.change(select, { target: { value: 'a' } })
  await tick()
  expect(panel()).not.toBeNull()
  expect(select.value).toBe('a')
  const elsewhere = screen.getByRole('button', { name: 'elsewhere' })
  outsideClick(elsewhere)
  await tick()
  expect(panel()).toBeNull()
  expect(document.activeElement).not.toBe(trigger())
  fireEvent.click(trigger())
  await tick()
  expect(panel()).not.toBeNull()
  fireEvent.click(trigger())
  await tick()
  expect(panel()).toBeNull()
})

test('focus moving out of the panel closes it, and a press that an outside element stopped from bubbling does not', async () => {
  render(
    <>
      <button type="button">elsewhere</button>
      <span onClick={(e) => e.stopPropagation()}>
        <button type="button">swallow</button>
      </span>
      <Popover label="更多筛选" content={<select aria-label="account"><option value="">any</option></select>}>
        更多
      </Popover>
    </>,
  )
  fireEvent.click(trigger())
  await tick()
  outsideClick(screen.getByRole('button', { name: 'swallow' }))
  await tick()
  expect(panel()).not.toBeNull()
  act(() => screen.getByRole('button', { name: 'elsewhere' }).focus())
  await tick()
  expect(panel()).toBeNull()
})

test('the trigger names the panel it opens and the panel has its own name', async () => {
  render(<Plain />)
  expect(trigger().getAttribute('aria-haspopup')).toBe('dialog')
  expect(trigger().getAttribute('aria-expanded')).toBe('false')
  expect(trigger().getAttribute('aria-controls')).toBeNull()
  fireEvent.click(trigger())
  await tick()
  const dialog = screen.getByRole('dialog', { name: '更多筛选' })
  expect(trigger().getAttribute('aria-expanded')).toBe('true')
  expect(dialog.id).not.toBe('')
  expect(trigger().getAttribute('aria-controls')).toBe(dialog.id)
})

test('focus moves into the panel, to its first focusable element', async () => {
  await opened()
  expect(document.activeElement).toBe(screen.getByLabelText('account'))
})

function Nested({ onOpenChange }: { onOpenChange: (open: boolean) => void }) {
  const [open, setOpen] = useState(true)
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        onOpenChange(o)
        setOpen(o)
      }}
      title="对话框"
    >
      <Popover label="更多筛选" content={<button type="button">inside</button>}>
        更多
      </Popover>
    </Dialog>
  )
}

test('in a modal dialog the first Esc closes only the popover, the second the dialog; a press inside the popover leaves the dialog open', async () => {
  const changed = vi.fn()
  render(<Nested onOpenChange={changed} />)
  fireEvent.click(trigger())
  await tick()
  const inside = screen.getByRole('button', { name: 'inside' })
  expect(panel()?.contains(document.activeElement)).toBe(true)
  fireEvent.pointerDown(inside, { button: 0, pointerType: 'mouse' })
  fireEvent.click(inside)
  await tick()
  expect(panel()).not.toBeNull()
  expect(changed).not.toHaveBeenCalled()
  press('Escape')
  await tick()
  expect(panel()).toBeNull()
  expect(screen.getByRole('dialog', { name: '对话框' })).toBeTruthy()
  expect(changed).not.toHaveBeenCalled()
  press('Escape')
  await tick()
  expect(changed).toHaveBeenCalledWith(false)
  expect(screen.queryByRole('dialog', { name: '对话框' })).toBeNull()
})

test('the popover is drawn above the dialog', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/ui/ui.css'), 'utf8')
  const z = (selector: RegExp) => Number(css.match(selector)?.[1])
  expect(z(/\n\.pop\s*\{[^}]*?z-index:\s*(\d+)/)).toBeGreaterThan(z(/\n\.dialog\s*\{[^}]*?z-index:\s*(\d+)/))
})

test('the panel is drawn in a Portal, outside the element the popover is rendered in, and it stays out of the page flow', async () => {
  const { container } = render(<Plain />)
  fireEvent.click(trigger())
  await tick()
  const dialog = panel()
  expect(dialog).not.toBeNull()
  expect(container.contains(dialog)).toBe(false)
  expect(document.body.contains(dialog)).toBe(true)
  expect(dialog?.classList.contains('pop')).toBe(true)
})

test('the trigger takes its own name and class when given them, and the panel its width, never wider than the screen less 16px', async () => {
  render(
    <Popover label="段" triggerLabel="glm-spare 过去 24 小时：冷却 1 段" triggerClassName="band-trigger" width={240} content={<p>list</p>}>
      <span>band</span>
    </Popover>,
  )
  const named = screen.getByRole('button', { name: 'glm-spare 过去 24 小时：冷却 1 段' })
  expect(named.className).toBe('pop-trigger band-trigger')
  fireEvent.click(named)
  await tick()
  const style = screen.getByRole('dialog', { name: '段' }).style
  expect([style.width, style.maxWidth]).toEqual(['240px', 'calc(100vw - 16px)'])
  cleanup()
  render(<Plain />)
  expect(trigger().getAttribute('aria-label')).toBeNull()
  expect(trigger().className).toBe('pop-trigger')
  fireEvent.click(trigger())
  await tick()
  expect([panel()?.style.width, panel()?.style.maxWidth]).toEqual(['320px', 'calc(100vw - 16px)'])
})
