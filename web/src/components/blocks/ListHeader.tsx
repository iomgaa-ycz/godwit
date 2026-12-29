import { ChevronDown } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { fmtInt } from '../../lib/format'
import type { AppLink } from '../../lib/links'
import { AppLinkTo } from '../ui/app-link'
import { Menu, MenuContent, MenuLabel, MenuRadioGroup, MenuRadioItem, MenuTrigger } from '../ui/menu'
import { PageHeader } from '../ui/page'

export interface StatusCount<V extends string> {
  value: V
  label: ReactNode
  count: number | null
  tone?: 'bad' | 'warn'
  hint?: string
  divided?: boolean
}

export interface StatusRest<O extends string> {
  label: ReactNode
  count: number | null
  value: O | null
  title: string
  items: { value: O; label: string; count: number | null }[]
  onSelect: (value: O) => void
}

function useCount() {
  const { i18n } = useTranslation()
  return (n: number | null): string => (n === null ? '—' : fmtInt(n, i18n.language))
}

function CountBody({ label, count }: { label: ReactNode; count: number | null }) {
  const say = useCount()
  return (
    <>
      <span className="scount__label">{label}</span>
      <span className="scount__n">{say(count)}</span>
    </>
  )
}

function RestMenu<O extends string>({ label, count, value, title, items, onSelect }: StatusRest<O>) {
  const say = useCount()
  return (
    <Menu>
      <MenuTrigger asChild>
        <button type="button" className={value === null ? 'scount scount--rest' : 'scount scount--rest is-on'} aria-current={value === null ? undefined : 'true'}>
          <CountBody label={label} count={count} />
          <ChevronDown size={14} strokeWidth={2} className="scount__chev" aria-hidden="true" />
        </button>
      </MenuTrigger>
      <MenuContent align="start">
        <MenuLabel>{title}</MenuLabel>
        <MenuRadioGroup value={value} onChange={onSelect}>
          {items.map((it) => (
            <MenuRadioItem key={it.value} value={it.value}>
              {it.label}
              <span className="menu__n">{say(it.count)}</span>
            </MenuRadioItem>
          ))}
        </MenuRadioGroup>
      </MenuContent>
    </Menu>
  )
}

export function StatusCounts<V extends string, O extends string = never>({
  items,
  value,
  onChange,
  linkOf,
  label,
  busy = false,
  rest,
}: {
  items: StatusCount<V>[]
  value: V | null
  onChange?: (v: V) => void
  linkOf?: (v: V) => AppLink
  label: string
  busy?: boolean
  rest?: StatusRest<O>
}) {
  const one = (it: StatusCount<V>) => {
    const on = it.value === value
    const cls = ['scount', on ? 'is-on' : '', it.count === 0 ? 'is-zero' : '', it.tone && it.count !== null && it.count > 0 ? `scount--${it.tone}` : ''].filter(Boolean).join(' ')
    return linkOf ? (
      <AppLinkTo key={it.value} link={linkOf(it.value)} className={cls} aria-current={on ? 'true' : undefined} title={it.hint}>
        <CountBody label={it.label} count={it.count} />
      </AppLinkTo>
    ) : (
      <button key={it.value} type="button" className={cls} aria-pressed={on} title={it.hint} onClick={() => onChange?.(it.value)}>
        <CountBody label={it.label} count={it.count} />
      </button>
    )
  }
  const at = items.findIndex((it) => it.divided)
  const left = rest ? <RestMenu {...rest} /> : null
  return (
    <div className="scounts" role="group" aria-label={label} aria-busy={busy || undefined}>
      {(at < 0 ? items : items.slice(0, at)).map(one)}
      {at < 0 ? (
        left
      ) : (
        <span className="scounts__tail">
          {left}
          <span className="scounts__line" aria-hidden="true" />
          {items.slice(at).map(one)}
        </span>
      )}
    </div>
  )
}

export function ListHeader({ title, counts, actions }: { title: ReactNode; counts?: ReactNode; actions?: ReactNode }) {
  return <PageHeader title={title} actions={actions} meta={counts} />
}
