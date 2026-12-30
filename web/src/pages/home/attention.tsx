import { useMemo } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { accountRows } from '../../components/blocks/AttentionCard'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { NumLink } from '../../components/ui/num-link'
import { snapshotNow, useAccounts, useCallsStats, usePresets } from '../../data'
import { toStatsQuery } from '../../data/contract'
import { needsPresets, presetMap } from '../../data/views/accounts'
import { refusedKeys } from '../../data/views/home'
import { requestWindow, type WindowKeys } from '../../data/views/window'
import { fmtInt } from '../../lib/format'
import { callsLink, refusedLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { ackRefused, isRefusedAcked, useRefusedAcks } from '../../lib/refused-ack'
import { useHasFeature, useHasPermission, type AttentionReport, type OverviewSlotProps } from '../../runtime'
import { NS } from './i18n'

const notLooked = (note: string): AttentionReport => ({ rows: [], failures: [], waiting: false, note })

export function useAccountsAttention(): AttentionReport {
  const { t } = useTranslation(NS)
  const canReadAccounts = useHasPermission('accounts.read_all')
  const query = useAccounts({ every: 15_000 })
  const accounts = query.data?.accounts
  const presetsQuery = usePresets({ enabled: needsPresets(accounts) })
  const presets = useMemo(() => presetMap(presetsQuery.data?.presets), [presetsQuery.data])
  if (!canReadAccounts) return notLooked(t('partialNoAccounts'))
  return {
    rows: accounts ? accountRows(accounts, presets) : [],
    failures: query.isError ? [{ key: 'accounts', what: t('unreadAccounts'), query }] : [],
    waiting: !query.isSuccess,
    note: null,
  }
}

export function useRefusedAttention({ windowSearch }: OverviewSlotProps): AttentionReport | null {
  const { t, i18n } = useTranslation(NS)
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const query = useCallsStats(toStatsQuery({ outcome: 'refused', dimension: 'key_id', ...(w.ok ? w.params : {}) }), { enabled: w.ok })
  const acks = useRefusedAcks()
  const refused = useMemo(() => (query.data ? refusedKeys(query.data).filter((g) => !isRefusedAcked(g, acks)) : []), [query.data, acks])
  if (!hasLedger) return null
  if (!canReadCalls) return notLooked(t('partialNoRefused'))
  if (!w.ok) return notLooked(t('badWindow'))
  return {
    rows: refused.map((r) => ({
      key: `refused-${r.key ?? ''}`,
      body: (
        <Trans
          t={t}
          i18nKey={r.key === null ? 'refusedNoKey' : 'refusedKey'}
          count={r.calls}
          values={{ key: r.key, n: fmtInt(r.calls, i18n.language) }}
          components={{
            k: <span className={r.key === null ? undefined : monoClass(r.key)} />,
            n: <NumLink to={callsLink({ outcome: 'refused', ...(r.key ? { key_id: r.key } : {}) })} emph className="tnum" />,
          }}
        />
      ),
      action: (
        <AppLinkTo link={refusedLink()} className={buttonClass('secondary', 'sm')}>
          {t('attention.seeRefused')}
        </AppLinkTo>
      ),
      dismiss: {
        label: r.key === null ? t('dismissNoKey') : t('dismissKey', { key: r.key }),
        tip: t('dismissTip'),
        onPress: () => ackRefused([r]),
      },
    })),
    failures: query.isError ? [{ key: 'refused', what: t('unreadRefused'), query }] : [],
    waiting: !query.isSuccess,
    note: null,
  }
}
