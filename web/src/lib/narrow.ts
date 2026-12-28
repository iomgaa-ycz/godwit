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

/** True on a narrow screen, where a table row says in two lines what a wide one says in columns. */
export const useNarrow = (): boolean => useUpTo(767)

/** True when the shell collapses the left rail into a sticky top bar (`<= 860px`, matching `shell.css`). */
export const useCompactShell = (): boolean => useUpTo(860)

/** True up to a tablet or a small laptop, where a wide table folds columns under their neighbours. Of a narrow screen it is true too. */
export const useMedium = (): boolean => useUpTo(1199)
