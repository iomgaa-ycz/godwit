import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { AppLink } from '../../lib/links'
import { topGroups } from '../../data/views/calls'
import type { StatsGroup } from '../../data'
import { GroupRows, lastOf, type GroupRow } from './GroupRows'

const wordsKey = (code: string): string => `reasonShort.${code}`

export function useReasonWords(): (code: string | null) => { text: string; known: boolean } {
  const { t, i18n } = useTranslation()
  return (code) => {
    if (code === null) return { text: t('group.none'), known: true }
    return i18n.exists(wordsKey(code)) ? { text: t(wordsKey(code)), known: true } : { text: t('group.other'), known: false }
  }
}

export function LossGroupList({ groups, linkOf, empty }: { groups: readonly StatsGroup[]; linkOf: (g: StatsGroup) => AppLink | null; empty: ReactNode }) {
  const { t, i18n } = useTranslation()
  const reason = useReasonWords()
  if (!groups.length) return <p className="empty-line">{empty}</p>
  const sentence = (w: string): string => w.charAt(0).toLocaleUpperCase(i18n.language) + w.slice(1)
  const rows: GroupRow[] = groups.filter((g) => reason(g.key).known).map((g) => ({ key: g.key ?? 'none', text: sentence(reason(g.key).text), calls: g.calls, last: lastOf(g), link: linkOf(g) }))
  const unknown = groups.filter((g) => !reason(g.key).known)
  if (unknown.length) rows.push({ key: '~other', text: sentence(t('group.other')), calls: unknown.reduce((n, g) => n + g.calls, 0), last: Math.max(...unknown.map((g) => lastOf(g) ?? 0)) || null, link: null })
  const { top, rest } = topGroups(rows)
  return <GroupRows label={t('col.reason')} rows={top} more={rest} lost />
}
