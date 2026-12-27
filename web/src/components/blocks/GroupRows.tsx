import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { StatsGroup } from '../../data'
import { fmtInt, fmtShare } from '../../lib/format'
import type { AppLink } from '../../lib/links'
import { When } from '../data/names'
import { AppLinkTo } from '../ui/app-link'
import { Disclosure } from '../ui/disclosure'
import { Na } from '../ui/page'

/** Calls that have one thing in common: a reason, a key, a project. */
export interface GroupRow {
  key: string
  text: string
  /** The text is an identifier. */
  mono?: boolean
  calls: number
  /** When the latest of them ended, in epoch milliseconds. */
  last: number | null
  /** The calls behind the row; without one the row is plain text. */
  link: AppLink | null
}

/** When the latest call of a group ended, in epoch milliseconds. */
export const lastOf = (g: Pick<StatsGroup, 'last_call_at'>): number | null => (g.last_call_at === null ? null : Date.parse(g.last_call_at))

/**
 * Groups of calls as the rows of a flush panel: the name, its share of all of
 * them as a bar, the count, when it last happened. The bar takes the room
 * between the name and the figures, so the eye has a line to follow. `more`
 * folds under "另外 N 组". `lost` paints the figures red: these calls were not
 * recovered.
 */
export function GroupRows({ label, rows, more = [], lost = false }: { label: string; rows: readonly GroupRow[]; more?: readonly GroupRow[]; lost?: boolean }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const count = (list: readonly GroupRow[]): number => list.reduce((n, r) => n + r.calls, 0)
  const all = count(rows) + count(more) || 1
  const item = (r: GroupRow) => {
    const body = (
      <>
        <span className={r.mono ? 'lgroup__text mono' : 'lgroup__text'}>{r.text}</span>
        <span className="lgroup__share">
          <span className="lgroup__bar" aria-hidden="true">
            <span className="lgroup__fill" style={{ width: `${(r.calls / all) * 100}%` }} />
          </span>
          <span className="lgroup__pct">{fmtShare(r.calls / all)}</span>
        </span>
        <span className="lgroup__n tnum">{fmtInt(r.calls, lang)}</span>
        <span className="lgroup__last">{r.last === null ? <Na /> : <When t={r.last} />}</span>
        {r.link ? <ChevronRight size={14} strokeWidth={2} className="lgroup__chev" aria-hidden="true" /> : <span aria-hidden="true" />}
      </>
    )
    return (
      <li key={r.key}>
        {r.link ? (
          <AppLinkTo link={r.link} className="lgroup">
            {body}
          </AppLinkTo>
        ) : (
          <span className="lgroup">{body}</span>
        )}
      </li>
    )
  }
  return (
    <div className={lost ? 'lgroups lgroups--lost' : 'lgroups'}>
      <div className="lgroups__head" aria-hidden="true">
        <span>{label}</span>
        <span className="lgroup__share">{t('col.share')}</span>
        <span className="lgroup__n">{t('col.count')}</span>
        <span className="lgroup__last">{t('col.last')}</span>
        <span />
      </div>
      <ul className="lgroups__list">{rows.map(item)}</ul>
      {more.length ? (
        <Disclosure summary={t('common.andMore', { n: more.length, count: more.length })} count={fmtInt(count(more), lang)}>
          <ul className="lgroups__list">{more.map(item)}</ul>
        </Disclosure>
      ) : null}
    </div>
  )
}
