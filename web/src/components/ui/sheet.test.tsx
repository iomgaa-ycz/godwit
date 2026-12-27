import '../../i18n'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useState, type ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { Popover } from './popover'
import { Sheet } from './sheet'
import { TooltipProvider } from './tooltip'

beforeEach(() => vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} }))
const tick = () => act(() => new Promise<void>((done) => setTimeout(done, 0)))
afterEach(async () => {
  cleanup()
  await tick()
  vi.unstubAllGlobals()
})
const press = (key: string) => fireEvent.keyDown(document.activeElement ?? document.body, { key })
const click = (el: Element) => {
  fireEvent.pointerDown(el, { button: 0, pointerType: 'mouse' })
  fireEvent.click(el)
}

function Page({ onOpenChange, description, children }: { onOpenChange?: (open: boolean) => void; description?: ReactNode; children?: ReactNode }) {
  const [open, setOpen] = useState(true)
  return (
    <TooltipProvider>
      <main>
        <button type="button">list</button>
        <a href="/elsewhere" onClick={(e) => e.preventDefault()}>
          link
        </a>
        <button type="button" id="back">
          back
        </button>
        {open ? null : <p>closed</p>}
        <Sheet
          open={open}
          onOpenChange={(o) => {
            onOpenChange?.(o)
            setOpen(o)
          }}
          title="协议翻译"
          description={description}
          className="panel set-slot"
          keepOpenOn={(el) => el.closest('a[href]') !== null}
          returnFocus={() => document.getElementById('back')}
          footer={<span>foot</span>}
        >
          {children ?? <p>body</p>}
        </Sheet>
      </main>
    </TooltipProvider>
  )
}

test('the panel is named by its title and described by its description; it is not modal and stays where it is rendered', async () => {
  const { container } = render(<Page description={<span>translator</span>} />)
  await tick()
  const panel = screen.getByRole('dialog', { name: '协议翻译' })
  expect(panel.getAttribute('aria-modal')).toBeNull()
  expect(panel.getAttribute('aria-labelledby')).toBe(container.querySelector('h3.sheet__title')?.id)
  expect(panel.getAttribute('aria-describedby')).toBe(container.querySelector('p.sheet__sub')?.id)
  expect(panel.getAttribute('aria-labelledby')).not.toBe('')
  expect(container.querySelector('main')?.contains(panel)).toBe(true)
  expect(container.querySelector('main')?.getAttribute('aria-hidden')).toBeNull()
  expect(document.body.style.pointerEvents).not.toBe('none')
  expect(panel.className).toBe('panel set-slot')
  expect(panel.querySelector('footer.sheet__foot')?.textContent).toBe('foot')
})

test('without a description the panel has no aria-describedby and no description element', async () => {
  const { container } = render(<Page />)
  await tick()
  expect(screen.getByRole('dialog', { name: '协议翻译' }).getAttribute('aria-describedby')).toBeNull()
  expect(container.querySelector('p.sheet__sub')).toBeNull()
})

test('opening puts focus on the panel itself, not on the close button; Esc closes it and focus goes where returnFocus says', async () => {
  const changed = vi.fn()
  render(<Page onOpenChange={changed} />)
  await tick()
  const panel = screen.getByRole('dialog', { name: '协议翻译' })
  expect(document.activeElement).toBe(panel)
  press('Escape')
  await tick()
  expect(changed).toHaveBeenCalledWith(false)
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(document.activeElement).toBe(document.getElementById('back'))
})

test('the close button closes it; a press outside closes it and leaves focus alone; a press on a kept target does not close it', async () => {
  const changed = vi.fn()
  const { unmount } = render(<Page onOpenChange={changed} />)
  await tick()
  click(screen.getByRole('link', { name: 'link' }))
  await tick()
  expect(changed).not.toHaveBeenCalled()
  act(() => screen.getByRole('link', { name: 'link' }).focus())
  await tick()
  expect(changed).not.toHaveBeenCalled()
  const close = screen.getByRole('button', { name: '关闭' })
  act(() => close.focus())
  click(close)
  await tick()
  expect(changed).toHaveBeenCalledWith(false)
  expect(document.activeElement).toBe(document.getElementById('back'))
  unmount()

  const again = vi.fn()
  render(<Page onOpenChange={again} />)
  await tick()
  const list = screen.getByRole('button', { name: 'list' })
  click(list)
  await tick()
  expect(again).toHaveBeenCalledWith(false)
  expect(document.activeElement).not.toBe(document.getElementById('back'))
})

test('a popover in the panel: Esc closes only the popover, a press inside it leaves the panel open', async () => {
  const changed = vi.fn()
  render(
    <Page onOpenChange={changed}>
      <Popover label="更多筛选" content={<button type="button">inside</button>}>
        更多
      </Popover>
    </Page>,
  )
  await tick()
  fireEvent.click(screen.getByRole('button', { name: '更多' }))
  await tick()
  const inside = screen.getByRole('button', { name: 'inside' })
  click(inside)
  await tick()
  expect(changed).not.toHaveBeenCalled()
  expect(screen.getByRole('dialog', { name: '更多筛选' })).toBeTruthy()
  press('Escape')
  await tick()
  expect(screen.queryByRole('dialog', { name: '更多筛选' })).toBeNull()
  expect(screen.getByRole('dialog', { name: '协议翻译' })).toBeTruthy()
  expect(changed).not.toHaveBeenCalled()
})

test('when a press on a kept target leaves focus in the panel, Esc and the close button still send focus to returnFocus', async () => {
  const closed = vi.fn()
  const first = render(<Page onOpenChange={closed} />)
  await tick()
  click(screen.getByRole('link', { name: 'link' }))
  await tick()
  press('Escape')
  await tick()
  expect(closed).toHaveBeenCalledWith(false)
  expect(document.activeElement).toBe(document.getElementById('back'))
  first.unmount()
  await tick()

  render(<Page />)
  await tick()
  click(screen.getByRole('link', { name: 'link' }))
  await tick()
  click(screen.getByRole('button', { name: '关闭' }))
  await tick()
  expect(document.activeElement).toBe(document.getElementById('back'))
})

test('focus that sits on another element when the panel closes stays there', async () => {
  const changed = vi.fn()
  render(<Page onOpenChange={changed} />)
  await tick()
  const list = screen.getByRole('button', { name: 'list' })
  act(() => list.focus())
  press('Escape')
  await tick()
  expect(changed).toHaveBeenCalledWith(false)
  expect(document.activeElement).toBe(list)
})

test('a panel kept mounted and reopened after a press outside still sends focus to returnFocus on Esc', async () => {
  function Toggle() {
    const [open, setOpen] = useState(true)
    return (
      <TooltipProvider>
        <main>
          <button type="button" id="reopen" onClick={() => setOpen(true)}>
            reopen
          </button>
          <button type="button" id="back">
            back
          </button>
          <Sheet open={open} onOpenChange={setOpen} title="协议翻译" returnFocus={() => document.getElementById('back')}>
            <p>body</p>
          </Sheet>
        </main>
      </TooltipProvider>
    )
  }
  render(<Toggle />)
  await tick()
  click(screen.getByRole('button', { name: 'reopen' }))
  await tick()
  expect(screen.queryByRole('dialog')).toBeNull()
  click(screen.getByRole('button', { name: 'reopen' }))
  await tick()
  expect(screen.getByRole('dialog')).toBeTruthy()
  press('Escape')
  await tick()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(document.activeElement).toBe(document.getElementById('back'))
})

test('a caller that ignores the close request of a press outside does not leave a mark behind: the next Esc still returns focus', async () => {
  let ignore = true
  function Stubborn() {
    const [open, setOpen] = useState(true)
    return (
      <TooltipProvider>
        <main>
          <button type="button" id="outside">
            outside
          </button>
          <button type="button" id="back">
            back
          </button>
          <Sheet
            open={open}
            onOpenChange={(o) => {
              if (!o && ignore) return
              setOpen(o)
            }}
            title="协议翻译"
            returnFocus={() => document.getElementById('back')}
          >
            <p>body</p>
          </Sheet>
        </main>
      </TooltipProvider>
    )
  }
  render(<Stubborn />)
  await tick()
  click(document.getElementById('outside') as Element)
  await tick()
  expect(screen.getByRole('dialog', { name: '协议翻译' })).toBeTruthy()
  ignore = false
  act(() => (screen.getByRole('dialog') as HTMLElement).focus())
  press('Escape')
  await tick()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(document.activeElement).toBe(document.getElementById('back'))
})

test('after a press outside the caller refused, focus back in the panel counts: the caller closing it then sends focus to returnFocus', async () => {
  const Refuses = ({ open }: { open: boolean }) => (
    <TooltipProvider>
      <main>
        <button type="button" id="outside">
          outside
        </button>
        <button type="button" id="back">
          back
        </button>
        <Sheet open={open} onOpenChange={() => undefined} title="协议翻译" returnFocus={() => document.getElementById('back')}>
          <p>body</p>
        </Sheet>
      </main>
    </TooltipProvider>
  )
  const { rerender } = render(<Refuses open />)
  await tick()
  const outside = document.getElementById('outside') as HTMLElement
  act(() => outside.focus())
  click(outside)
  await tick()
  expect(screen.getByRole('dialog', { name: '协议翻译' })).toBeTruthy()
  act(() => (screen.getByRole('dialog') as HTMLElement).focus())
  rerender(<Refuses open={false} />)
  await tick()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(document.activeElement).toBe(document.getElementById('back'))
})
