import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { save } from './Export'

const revoke = vi.fn()
const original = { create: URL.createObjectURL, revoke: URL.revokeObjectURL, click: HTMLAnchorElement.prototype.click }
let clicked: { name: string; href: string; inPage: boolean }[] = []

beforeEach(() => {
  vi.useFakeTimers()
  revoke.mockClear()
  clicked = []
  URL.createObjectURL = () => 'blob:fake'
  URL.revokeObjectURL = revoke
  HTMLAnchorElement.prototype.click = function click(this: HTMLAnchorElement) {
    clicked.push({ name: this.download, href: this.href, inPage: this.isConnected })
  }
})

afterEach(() => {
  vi.useRealTimers()
  URL.createObjectURL = original.create
  URL.revokeObjectURL = original.revoke
  HTMLAnchorElement.prototype.click = original.click
})

test('the file link is in the page when it is clicked and gone after', () => {
  save('ledger.json', '{}')
  expect(clicked).toEqual([{ name: 'ledger.json', href: 'blob:fake', inPage: true }])
  expect(document.querySelector('a[download]')).toBeNull()
})

test('the address of the file is released only after the download had time to start', () => {
  save('ledger.json', '{}')
  expect(revoke).not.toHaveBeenCalled()
  vi.advanceTimersByTime(9_000)
  expect(revoke).not.toHaveBeenCalled()
  vi.advanceTimersByTime(1_500)
  expect(revoke).toHaveBeenCalledTimes(1)
  expect(revoke).toHaveBeenCalledWith('blob:fake')
})

test('a click that throws still leaves no link in the page and still releases the address later', () => {
  HTMLAnchorElement.prototype.click = () => {
    throw new Error('blocked')
  }
  expect(() => save('ledger.json', '{}')).toThrow('blocked')
  expect(document.querySelector('a[download]')).toBeNull()
  vi.advanceTimersByTime(10_500)
  expect(revoke).toHaveBeenCalledTimes(1)
})
