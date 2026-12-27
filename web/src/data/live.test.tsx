import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { setClock } from './clock'
import { useLiveNow } from './hooks'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

test('the live clock runs on under prefers-reduced-motion: only the movement stops, a countdown still counts down', () => {
  vi.useFakeTimers()
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query.includes('reduce'), media: query, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  let at = 1_000
  setClock({ now: () => at, live: () => at })
  const { result } = renderHook(() => useLiveNow(1000))
  expect(result.current).toBe(1_000)
  at = 6_000
  act(() => void vi.advanceTimersByTime(1000))
  expect(result.current).toBe(6_000)
})
