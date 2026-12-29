import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { ShareBar, type ShareItem } from '../../components/data/ShareBar'
import { AppLinkTo } from '../../components/ui/app-link'
import { KeyNum } from '../../components/ui/page'
import type { TeamKey, useCallsStats } from '../../data'
import { fmtInt } from '../../lib/format'
import { settingsLink } from '../../lib/links'
import { NS } from './i18n'

/** The keys at a glance: how many work, and which of them carry the traffic. `fixed` is the read-only keys of the configuration file, null while one owner's keys are shown: those have no owner. */
export function Strip({ keys, fixed, ledger, stats, calls }: { keys: readonly TeamKey[]; fixed: number | null; ledger: boolean; stats: ReturnType<typeof useCallsStats>; calls: ReadonlyMap<string, number> | undefined }) {
  const { t, i18n } = useTranslation(NS)
  const n = (v: number) => fmtInt(v, i18n.language)
  const active = keys.filter((k) => k.status === 'active')
  const roots = active.filter((k) => k.parent_id === null).length
  const items = useMemo<ShareItem[]>(() => {
    const names = new Map(keys.map((k) => [k.id, k.name]))
    return [...(calls ?? [])]
      .filter(([id]) => fixed !== null || names.has(id))
      .map(([id, value]) => ({ key: id, label: names.get(id) ?? id, mono: !names.has(id), value, formatted: fmtInt(value, i18n.language) }))
  }, [keys, calls, fixed, i18n.language])
  return (
    <section className="keys-strip" aria-label={t('strip.label')}>
      <div className="keys-strip__count">
        <span className="keys-strip__word">{t('strip.active')}</span>
        <KeyNum value={n(active.length)} />
        <span className="keys-strip__split tnum">{t('strip.split', { roots: n(roots), children: n(active.length - roots) })}</span>
        {fixed ? (
          <span className="keys-strip__origin tnum">
            {t('strip.origin', { store: n(active.length), config: n(fixed) })}
            <AppLinkTo link={settingsLink('keys')} className="link">
              {t('strip.readOnly')}
            </AppLinkTo>
          </span>
        ) : null}
      </div>
      <div className="keys-strip__share">
        {!ledger ? (
          <p className="keys-note">{t('strip.ledgerOff')}</p>
        ) : stats.data === undefined ? (
          <DataState query={stats} />
        ) : items.some((i) => i.value > 0) ? (
          <ShareBar title={t('strip.share')} items={items} otherLabel={t('strip.rest')} formatValue={n} />
        ) : (
          <p className="keys-note">{t('strip.noCalls')}</p>
        )}
        {ledger ? <StaleNote query={stats} /> : null}
      </div>
    </section>
  )
}
