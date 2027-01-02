import '../../i18n'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { Dialog } from './dialog'
import { Peek, PeekClose } from './peek'
import { rowPress } from './row-press'
import { Term } from './term'

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const wait = (ms = 0) => act(() => vi.advanceTimersByTimeAsync(ms))
const button = (name: string) => screen.getByRole('button', { name })
const shown = () => screen.queryByRole('tooltip')?.textContent ?? null
const held = () => screen.queryByRole('dialog')?.textContent ?? null
const over = (el: Element, pointerType = 'mouse') => fireEvent.pointerMove(el, { pointerType })
const out = (el: Element) => fireEvent.pointerLeave(el, { pointerType: 'mouse' })
const press = (el: HTMLElement, pointerType = 'mouse') => {
  fireEvent.pointerDown(el, { button: 0, pointerType })
  act(() => (el.closest('button') ?? document.body).focus())
  fireEvent.click(el)
}

function Two() {
  return (
    <>
      <Peek content="card a">
        <button type="button">a</button>
      </Peek>
      <Peek content={(open) => (open ? 'card b, held' : 'card b')}>
        <button type="button">b</button>
      </Peek>
      <p>beside</p>
    </>
  )
}

test('pointing at it shows the card after a moment and takes it away again; the pointer may cross to the card', async () => {
  render(<Two />)
  over(button('a'))
  await wait(299)
  expect(shown()).toBeNull()
  await wait(1)
  expect(shown()).toBe('card a')
  expect(button('a').getAttribute('aria-describedby')).toBe(screen.getByRole('tooltip').id)
  out(button('a'))
  await wait(100)
  fireEvent.pointerEnter(screen.getByRole('tooltip'))
  await wait(1000)
  expect(shown()).toBe('card a')
  out(screen.getByRole('tooltip'))
  await wait(120)
  expect(shown()).toBeNull()
  over(button('b'))
  await wait()
  expect(shown()).toBe('card b')
})

test('a pointer that only passes by opens nothing, and a second card takes the place of the first', async () => {
  render(<Two />)
  over(button('a'))
  await wait(200)
  out(button('a'))
  await wait(1000)
  expect(shown()).toBeNull()
  over(button('a'))
  await wait(300)
  act(() => button('b').focus())
  await wait()
  expect(screen.getAllByRole('tooltip').map((e) => e.textContent)).toEqual(['card b'])
})

test('a press keeps the card open when the pointer leaves, and while it is held pointing at another shows nothing', async () => {
  render(<Two />)
  over(button('b'))
  await wait(300)
  press(button('b'))
  await wait()
  out(button('b'))
  over(button('a'))
  await wait(1000)
  expect([shown(), held()]).toEqual([null, 'card b, held'])
  expect(screen.getByRole('dialog', { name: 'b' })).not.toBeNull()
  press(button('b'))
  await wait()
  expect(held()).toBeNull()
})

test('a tap opens it with no hover before, and a tap elsewhere closes it', async () => {
  render(<Two />)
  over(button('a'), 'touch')
  await wait(1000)
  expect(shown()).toBeNull()
  press(button('a'), 'touch')
  await wait()
  expect([shown(), held()]).toEqual([null, 'card a'])
  press(button('b'), 'touch')
  await wait()
  expect(screen.getAllByRole('dialog').map((e) => e.textContent)).toEqual(['card b, held'])
  press(screen.getByText('beside'), 'touch')
  await wait()
  expect(held()).toBeNull()
})

test('by keyboard: focus shows it, Enter holds it and moves focus inside so links are reachable, Esc returns focus without reopening', async () => {
  render(
    <>
      <Peek content={<a href="https://example.com">source</a>}>
        <button type="button">a</button>
      </Peek>
      <Peek content="card b">
        <button type="button">b</button>
      </Peek>
    </>,
  )
  act(() => button('a').focus())
  fireEvent.focusIn(button('a'))
  await wait()
  expect(shown()).toBe('source')
  fireEvent.click(button('a'))
  await wait()
  const dialog = screen.getByRole('dialog')
  expect(dialog.contains(document.activeElement)).toBe(true)
  act(() => screen.getByRole('link', { name: 'source' }).focus())
  expect([dialog.contains(document.activeElement), held()]).toEqual([true, 'source'])
  fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
  await wait(1000)
  expect([shown(), held(), document.activeElement === button('a')]).toEqual([null, null, true])
  act(() => button('b').focus())
  fireEvent.focusIn(button('b'))
  await wait()
  expect(shown()).toBe('card b')
  fireEvent.click(button('b'))
  await wait()
  expect([held(), document.activeElement === button('b')]).toEqual(['card b', true])
  fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
  await wait(1000)
  expect([shown(), held(), document.activeElement === button('b')]).toEqual([null, null, true])
})

test('a card the focus shows stays while the focus does, whatever the pointer leaves', async () => {
  render(<Two />)
  act(() => button('a').focus())
  over(button('a'))
  out(button('a'))
  await wait(1000)
  expect(shown()).toBe('card a')
  out(screen.getByRole('tooltip'))
  await wait(1000)
  expect(shown()).toBe('card a')
  over(button('b'))
  await wait(300)
  expect(screen.getAllByRole('tooltip').map((e) => e.textContent)).toEqual(['card b'])
  out(button('b'))
  await wait(120)
  expect(shown()).toBeNull()
  over(button('a'))
  await wait(300)
  out(button('a'))
  await wait(120)
  expect([shown(), document.activeElement]).toEqual([null, button('a')])
})

test('a card already pointed at stays when the focus comes to it, and goes when the focus does', async () => {
  render(<Two />)
  over(button('a'))
  await wait(300)
  act(() => button('a').focus())
  out(button('a'))
  await wait(1000)
  expect(shown()).toBe('card a')
  act(() => button('a').blur())
  await wait()
  expect(shown()).toBeNull()
})

test('Esc from inside a held card gives the focus back to its word, which does not show it again', async () => {
  const done = vi.fn()
  render(
    <Peek content={<PeekClose asChild><button type="button" onClick={done}>do it</button></PeekClose>}>
      <button type="button">a</button>
    </Peek>,
  )
  press(button('a'), 'touch')
  await wait()
  expect(document.activeElement).toBe(button('do it'))
  fireEvent.keyDown(button('do it'), { key: 'Escape' })
  await wait(1000)
  expect([screen.queryByRole('dialog'), screen.queryByRole('tooltip'), document.activeElement]).toEqual([null, null, button('a')])
  press(button('a'), 'touch')
  await wait()
  fireEvent.click(button('do it'))
  await wait(1000)
  expect([done.mock.calls.length, screen.queryByRole('dialog'), screen.queryByRole('tooltip')]).toEqual([1, null, null])
})

test('a press that means something else closes the card and is told what pressed', async () => {
  const kinds: string[] = []
  const opened: boolean[] = []
  render(
    <Peek content="card" delay={0} onOpen={(open) => opened.push(open)} press={(pointer) => kinds.push(pointer) > 0}>
      <button type="button">a</button>
    </Peek>,
  )
  over(button('a'))
  await wait()
  press(button('a'))
  press(button('a'), 'touch')
  fireEvent.click(button('a'))
  await wait(1000)
  expect([kinds, held(), shown(), opened]).toEqual([['mouse', 'touch', ''], null, null, [true, false]])
})

test.each(['mouse', 'touch'])('in a row that opens on a press (%s) the word acts for itself, and a press beside its open card only closes the card', async (kind) => {
  const open = vi.fn()
  render(
    <ul>
      <li {...rowPress(open)}>
        <span>row</span>
        <Peek content="card">
          <button type="button">a</button>
        </Peek>
      </li>
    </ul>,
  )
  press(button('a'), kind)
  await wait()
  expect([held(), open.mock.calls.length]).toEqual(['card', 0])
  press(screen.getByRole('dialog'), kind)
  await wait()
  expect([held(), open.mock.calls.length]).toEqual(['card', 0])
  press(screen.getByText('row'), kind)
  await wait()
  expect([held(), open.mock.calls.length]).toEqual([null, 0])
  press(screen.getByText('row'), kind)
  expect(open).toHaveBeenCalledTimes(1)
})

test('in a dialog Esc closes the card first, and the card stands over the dialog', async () => {
  const onClose = vi.fn()
  render(
    <Dialog open onOpenChange={onClose} title="t">
      <Term k="saved" />
    </Dialog>,
  )
  await wait()
  press(button('救回'))
  await wait()
  expect(screen.getByRole('dialog', { name: '救回' }).textContent).toContain('最终得到了回答')
  fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
  await wait()
  expect([screen.queryByRole('dialog', { name: '救回' }), onClose.mock.calls.length]).toEqual([null, 0])
  const css = readFileSync(join(process.cwd(), 'src/components/ui/ui.css'), 'utf8')
  const layer = (rule: string) => Number(new RegExp(`\\n\\.${rule} \\{[^}]*z-index: (\\d+);`).exec(css)?.[1])
  expect(layer('tip')).toBeGreaterThan(Math.max(layer('dialog'), layer('pop')))
})
