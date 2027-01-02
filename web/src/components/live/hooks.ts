import { useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { fmtInt } from '../../lib/format'
import { look, NOTHING_SEEN, type Seen, type Size, type Stages, type Stream } from './graph'
import { NS_LIVE } from './i18n'

const list = (query: string) => (typeof window.matchMedia === 'function' ? window.matchMedia(query) : null)

export function useMedia(query: string): boolean {
  const watch = useCallback(
    (told: () => void) => {
      const media = list(query)
      media?.addEventListener('change', told)
      return () => media?.removeEventListener('change', told)
    },
    [query],
  )
  return useSyncExternalStore(watch, () => list(query)?.matches ?? false)
}

export const useStill = (): boolean => useMedia('(prefers-reduced-motion: reduce)')

export interface Stage {
  box: RefObject<HTMLDivElement | null>
  size: Size
  drawn: boolean
}

export function useStage(initial: Size): Stage {
  const box = useRef<HTMLDivElement>(null)
  const [stage, setStage] = useState({ size: initial, drawn: false })
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    const read = () => {
      const size = { width: el.clientWidth, height: el.clientHeight }
      if (size.width > 0 && size.height > 0) setStage((was) => (was.drawn && was.size.width === size.width && was.size.height === size.height ? was : { size, drawn: true }))
    }
    read()
    if (typeof ResizeObserver === 'undefined') return
    const seen = new ResizeObserver(read)
    seen.observe(el)
    return () => seen.disconnect()
  }, [])
  return { box, ...stage }
}

export function useSeen(frame: { snapshot_at: string } | null, streams: readonly Stream[]): Seen {
  const [told, tell] = useState<{ frame: object | null; seen: Seen }>({ frame: null, seen: NOTHING_SEEN })
  if (frame === null || frame === told.frame) return told.seen
  const seen = look(told.seen, streams, Date.parse(frame.snapshot_at))
  tell({ frame, seen })
  return seen
}

export function useRetryNote(): (s: Pick<Stages, 'queued' | 'retrying'>) => string | null {
  const { t, i18n } = useTranslation(NS_LIVE)
  return (s) => (s.retrying > 0 ? t(s.queued > 0 ? 'ofThemQueued' : 'ofThem', { n: fmtInt(s.retrying, i18n.language) }) : null)
}

const INKS = { chord: '--color-mark', hot: '--color-warn', out: '--color-chart-ok', back: '--color-ok', switch: '--color-warn' } as const
export type Inks = Record<keyof typeof INKS, string>

function watchTheme(told: () => void): () => void {
  const root = new MutationObserver(told)
  root.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
  const system = list('(prefers-color-scheme: dark)')
  system?.addEventListener('change', told)
  return () => {
    root.disconnect()
    system?.removeEventListener('change', told)
  }
}

function readInks(): string {
  const css = getComputedStyle(document.documentElement)
  return JSON.stringify(Object.fromEntries(Object.entries(INKS).map(([use, name]) => [use, css.getPropertyValue(name).trim()])))
}

export const useInks = (): string => useSyncExternalStore(watchTheme, readInks)
