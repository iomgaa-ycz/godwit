import { useCallback, useSyncExternalStore } from 'react'

const query = (most: number) => (typeof window.matchMedia === 'function' ? window.matchMedia(`(max-width: ${most}px)`) : null)

function useUpTo(most: number): boolean {
  const watch = useCallback(
    (told: () => void) => {
      const list = query(most)
      list?.addEventListener('change', told)
      return () => list?.removeEventListener('change', told)
    },
    [most],
  )
  return useSyncExternalStore(watch, () => query(most)?.matches ?? false)
}

export const useNarrow = (): boolean => useUpTo(767)

export const useCompactShell = (): boolean => useUpTo(860)

export const useMedium = (): boolean => useUpTo(1199)
