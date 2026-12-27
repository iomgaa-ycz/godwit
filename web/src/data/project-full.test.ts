import { expect, test } from 'vitest'
import { callsQueryString, statsQueryString, type RawQuery } from './api'
import { isQueueWait } from './views/call'

test('while_full goes out on calls_stats and never on calls', () => {
  const raw: RawQuery = { period: 'last:24h', while_full: 'eval' }
  expect(statsQueryString(raw)).toBe('period=last%3A24h&while_full=eval')
  expect(callsQueryString(raw)).toBe('period=last%3A24h')
})

test('a wait for a place in the project is a place in a line', () => {
  expect(isQueueWait('project')).toBe(true)
})
