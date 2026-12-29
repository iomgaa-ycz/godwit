import { useNavigate, useRouterState } from '@tanstack/react-router'
import { useCallback, type ReactNode } from 'react'
import { Tabs } from '../ui/tabs'

export function useTabParam<V extends string>(values: readonly V[]): [V, (v: V) => void] {
  const raw: string = useRouterState({ select: (s) => String((s.location.search as Record<string, unknown>).tab ?? '') })
  const rewrite = useRewriteSearch()
  const value = (values as readonly unknown[]).includes(raw) ? (raw as V) : values[0]
  const set = (v: V) => rewrite((prev) => ({ ...prev, tab: v === values[0] ? undefined : v }))
  return [value, set]
}

export function useRewriteSearch(): (search: (prev: Record<string, unknown>) => Record<string, unknown>, options?: { hash?: boolean }) => void {
  const navigate = useNavigate()
  return useCallback((search, options = {}) => void navigate({ to: '.', search, replace: true, resetScroll: false, ...options } as unknown as Parameters<typeof navigate>[0]), [navigate])
}

export function PageTabs<V extends string>({ value, onChange, items, label }: { value: V; onChange: (v: V) => void; items: { value: V; label: ReactNode; count?: number }[]; label: string }) {
  return (
    <div className="ptabs">
      <Tabs
        value={value}
        onChange={onChange}
        label={label}
        items={items.map((it) => ({
          value: it.value,
          label: (
            <>
              {it.label}
              {it.count != null ? <span className="ptabs__n">{it.count}</span> : null}
            </>
          ),
        }))}
      />
    </div>
  )
}
