import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { copyText } from './copy-button'

const original = {
  clipboard: Object.getOwnPropertyDescriptor(navigator, 'clipboard'),
  secure: Object.getOwnPropertyDescriptor(window, 'isSecureContext'),
  exec: Object.getOwnPropertyDescriptor(document, 'execCommand'),
}
const restore = (target: object, key: string, was: PropertyDescriptor | undefined) => {
  if (was) Object.defineProperty(target, key, was)
  else Reflect.deleteProperty(target, key)
}

const writeText = vi.fn<(text: string) => Promise<void>>()
const copied: { command: string; value: string; selected: string }[] = []
let answer: () => boolean

const browser = (secure: boolean, clipboard: { writeText: typeof writeText } | undefined) => {
  Object.defineProperty(window, 'isSecureContext', { configurable: true, value: secure })
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: clipboard })
}

beforeEach(() => {
  writeText.mockReset().mockResolvedValue()
  copied.length = 0
  answer = () => true
  Object.defineProperty(document, 'execCommand', {
    configurable: true,
    value: (command: string) => {
      const areas = document.querySelectorAll('textarea')
      expect(areas).toHaveLength(1)
      const area = areas[0] as HTMLTextAreaElement
      copied.push({ command, value: area.value, selected: area.value.slice(area.selectionStart, area.selectionEnd) })
      return answer()
    },
  })
})
afterEach(() => {
  restore(navigator, 'clipboard', original.clipboard)
  restore(window, 'isSecureContext', original.secure)
  restore(document, 'execCommand', original.exec)
  document.body.replaceChildren()
})

test('a secure page with a clipboard copies through navigator.clipboard alone', async () => {
  browser(true, { writeText })
  expect(await copyText('call_1')).toBe(true)
  expect(writeText.mock.calls).toEqual([['call_1']])
  expect(copied).toEqual([])
  expect(document.querySelector('textarea')).toBeNull()
})

test.each([
  ['the page is not a secure context', false, { writeText }, 0],
  ['the browser has no clipboard', true, undefined, 0],
  ['the clipboard refuses the write', true, { writeText }, 1],
] as const)('when %s, the selected text of a temporary textarea is copied and the textarea is removed', async (_, secure, clipboard, writes) => {
  writeText.mockRejectedValue(new DOMException('denied', 'NotAllowedError'))
  browser(secure, clipboard)
  expect(await copyText('line 1\nline 2')).toBe(true)
  expect(writeText).toHaveBeenCalledTimes(writes)
  expect(copied).toEqual([{ command: 'copy', value: 'line 1\nline 2', selected: 'line 1\nline 2' }])
  expect(document.querySelector('textarea')).toBeNull()
})

const refusals: [string, () => boolean][] = [
  ['returns false', () => false],
  ['throws', () => { throw new Error('unsupported') }],
]
test.each(refusals)('when execCommand %s, the copy reports failure and the textarea is still removed', async (_, outcome) => {
  answer = outcome
  browser(false, undefined)
  expect(await copyText('call_1')).toBe(false)
  expect(copied).toHaveLength(1)
  expect(document.querySelector('textarea')).toBeNull()
})
