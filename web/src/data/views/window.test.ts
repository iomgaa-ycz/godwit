import { expect, test } from 'vitest'
import { requestWindow, windowWord, withoutRange } from './window'

const NOW = Date.parse('2026-12-01T00:00:00Z')

test('a window is called as the request asks for it: the last day, a hand-made span, or the default week', () => {
  expect(windowWord(requestWindow({ period: '24h' }, NOW))).toBe('24h')
  expect(windowWord(requestWindow({ range: '24h' }, NOW))).toBe('24h')
  expect(windowWord(requestWindow({ range: '12h' }, NOW))).toBe('24h')
  expect(windowWord(requestWindow({ period: '7d' }, NOW))).toBe('7d')
  expect(windowWord(requestWindow({}, NOW))).toBe('7d')
  expect(windowWord(requestWindow({ from: NOW - 3_600_000, to: NOW }, NOW))).toBe('span')
})

test('a period in the address wins over the old range key, and a span that cannot be asked for falls back to the week', () => {
  expect(windowWord(requestWindow({ period: '7d', range: '24h' }, NOW))).toBe('7d')
  expect(windowWord({ ok: false })).toBe('7d')
})

test('the old range word becomes period=24h only when nothing else names the window, and goes in every case', () => {
  expect(withoutRange({ range: '24h', tab: 'calls' })).toEqual({ period: '24h', tab: 'calls' })
  expect(withoutRange({ range: '12h' })).toEqual({ period: '24h' })
  expect(withoutRange({ range: '7d' })).toEqual({})
  expect(withoutRange({ range: '24h', period: '7d' })).toEqual({ period: '7d' })
  expect(withoutRange({ range: '24h', from: 5000, to: 1000 })).toEqual({ from: 5000, to: 1000 })
  expect(withoutRange({ range: '24h', from: 5000 })).toEqual({ from: 5000, period: '24h' })
})

test('an empty or unknown period does not stop the word, a real one does, and an empty or unknown word only goes', () => {
  expect(withoutRange({ range: '24h', period: '' })).toEqual({ period: '24h' })
  expect(withoutRange({ range: '24h', period: 'abc' })).toEqual({ period: 'abc' })
  for (const word of ['', '48h', null, undefined]) expect(withoutRange({ range: word, tab: 'calls' })).toEqual({ tab: 'calls' })
})

test('an address without the word is handed back as it is, and rewriting twice changes nothing', () => {
  const plain = { period: '7d', page: 2 }
  expect(withoutRange(plain)).toBe(plain)
  const once = withoutRange({ range: '24h', name: 'a b' })
  expect(withoutRange(once)).toEqual(once)
})
