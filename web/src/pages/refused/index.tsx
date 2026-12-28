import { useSearch } from '@tanstack/react-router'
import { Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { CallsTable } from '../../components/blocks/CallsTable'
import { CellError, DataState, StaleNote } from '../../components/blocks/DataState'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { Pager } from '../../components/blocks/DataTable'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { GroupRows, lastOf, type GroupRow } from '../../components/blocks/GroupRows'
import { SummaryRow } from '../../components/blocks/SummaryRow'
import { VolumeChart } from '../../components/blocks/VolumeChart'
import { fillBuckets } from '../../data/views/stats'
import { AppLinkTo } from '../../components/ui/app-link'
import { Button, buttonClass } from '../../components/ui/button'
import { Hint } from '../../components/ui/hint'
import { Panel } from '../../components/ui/panel'
import { PeriodSwitch } from '../../components/ui/period'
import { Tooltip } from '../../components/ui/tooltip'
import { fmtInt } from '../../lib/format'
import { callsLink, plainLink, refusedLink, type AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { ackRefused, isRefusedAcked, useRefusedAcks, type RefusedGroup } from '../../lib/refused-ack'
import { useRefusedData, type StatsGroup } from '../../data'
import { topGroups } from '../../data/views/calls'
import { refusedKeys } from '../../data/views/home'
import { emptyWindow } from '../../data/views/window'
import { useHasFeature, useHasPermission } from '../../runtime'
import { NS } from './i18n'
import './refused.css'

/** Refused calls grouped by the key, or by the project the caller named: the most first, eight at most before the fold. */
function Groups({ label, groups, nameless, mono = false, linkOf }: { label: string; groups: readonly StatsGroup[]; nameless: string; mono?: boolean; linkOf: (key: string) => AppLink }) {
  const { t } = useTranslation(NS)
  const rows: GroupRow[] = groups.map((g) => ({ key: g.key ?? '~none', text: g.key ?? nameless, mono: mono && g.key !== null && monoClass(g.key) !== undefined, calls: g.calls, last: lastOf(g), link: g.key === null ? null : linkOf(g.key) }))
  const { top, rest } = topGroups(rows, 8)
  return rows.length === 0 ? <EmptyLine>{t('empty')}</EmptyLine> : <GroupRows label={label} rows={top} more={rest} />
}

/** Tells the home page that these refused calls were seen, and says so once they were; a call refused later brings the button back. */
function Seen({ groups }: { groups: readonly RefusedGroup[] }) {
  const { t } = useTranslation(NS)
  const acks = useRefusedAcks()
  if (groups.length === 0) return null
  return groups.every((g) => isRefusedAcked(g, acks)) ? (
    <span className="refused-seen" role="status">
      <Check size={14} strokeWidth={2} aria-hidden="true" />
      {t('marked')}
    </span>
  ) : (
    <Tooltip content={t('markTip')}>
      <Button variant="secondary" size="sm" onClick={() => ackRefused(groups)}>
        {t('mark')}
      </Button>
    </Tooltip>
  )
}

/** The first read of the row of counts that still shows an earlier answer and failed since: one note for the row. */
const staleOf = <Q extends { data?: unknown; isError: boolean }>(...queries: Q[]): Q | undefined => queries.find((q) => q.data !== undefined && q.isError)

/**
 * `/calls/refused` 被拒的调用: the calls the gateway refused. Four counts
 * (all, those that named no project where their key requires one, those that
 * named a project their key may not report, the keys), the refused calls by
 * key and by the project they named, and the calls themselves. Once read they
 * can be marked, and "要你处理" on the home page lets go of them.
 */
export default function RefusedPage() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const ledgerOn = hasLedger && canReadCalls
  const address = useSearch({ strict: false }) as Record<string, string | number | boolean>
  useCanonicalWindow(address)
  const data = useRefusedData(address)
  const total = data.total.data
  const keys = data.byKey.data?.groups
  const declared = data.byProject.data?.groups?.filter((g): g is StatsGroup & { key: string } => g.key !== null && g.key !== 'none')
  const notAllowed = data.notAllowed.data
  const noProject = data.noProject.data
  const stale = staleOf(data.total, data.noProject, data.notAllowed)
  const list = data.rows.list.data
  const crumbs = [{ label: t('crumb'), link: plainLink('/calls') }, { label: t('title') }]
  if (!ledgerOn) {
    return (
      <div className="page">
        <DetailHeader crumbs={crumbs} title={t('title')} />
        <EmptyLine framed>{t(!hasLedger ? 'ledgerDisabled' : 'noPermission')}</EmptyLine>
      </div>
    )
  }
  return (
    <div className="page">
      <DetailHeader
        crumbs={crumbs}
        title={t('title')}
        actions={
          <>
            <Seen groups={total && data.byKey.data ? refusedKeys(data.byKey.data) : []} />
            <PeriodSwitch />
          </>
        }
      />
      {data.blocked ? (
        <EmptyLine framed>{t('badWindow')}</EmptyLine>
      ) : !total ? (
        <DataState query={data.total} framed />
      ) : emptyWindow(total.window) ? (
        <>
          <StaleNote query={data.total} />
          <EmptyLine framed>{t('noWindow')}</EmptyLine>
        </>
      ) : (
        <>
          {stale ? <StaleNote query={stale} /> : null}
          <SummaryRow
            size="num"
            items={[
              { label: t('refused'), value: fmtInt(total.total.calls, lang), link: callsLink({ outcome: 'refused' }) },
              { label: <Hint text={t('noProjectHint')}>{t('noProject')}</Hint>, value: noProject ? fmtInt(noProject.total.calls, lang) : data.noProject.isError ? <CellError query={data.noProject} /> : '…', link: noProject ? callsLink({ outcome: 'refused', code: 'project_required' }) : undefined },
              { label: t('declared'), value: notAllowed ? fmtInt(notAllowed.total.calls, lang) : data.notAllowed.isError ? <CellError query={data.notAllowed} /> : '…', link: notAllowed ? callsLink({ outcome: 'refused', code: 'project_not_allowed' }) : undefined },
              { label: t('keys'), value: keys ? fmtInt(keys.filter((g) => g.key !== null).length, lang) : data.byKey.isError ? <CellError query={data.byKey} /> : '…' },
            ]}
          />
          {total.total.calls === 0 ? null : (
            <>
              <VolumeChart
                id="refused"
                title={t('chartTitle')}
                buckets={fillBuckets(total.window, total.bucket_ms, total.buckets)}
                window={total.window}
                lane={false}
                refusedOnly
                empty={t('empty')}
              />
              <div className="refused-by">
                <Panel title={t('byKey')} flush>
                  <StaleNote query={data.byKey} />
                  {keys ? <Groups label={t('col.key')} groups={keys} nameless={t('unknownKey')} mono linkOf={(key) => callsLink({ outcome: 'refused', key_id: key })} /> : <DataState query={data.byKey} />}
                </Panel>
                {declared?.length === 0 ? null : (
                  <Panel title={t('byDeclared')} flush>
                    <StaleNote query={data.byProject} />
                    {declared ? <Groups label={t('col.declared')} groups={declared} nameless="" mono={false} linkOf={(key) => callsLink({ outcome: 'refused', declared_project: key })} /> : <DataState query={data.byProject} />}
                  </Panel>
                )}
              </div>
            </>
          )}
          <Panel title={t('rows')} flush>
            <StaleNote query={data.rows.list} />
            {list ? (
              list.rows.length === 0 && list.total > 0 ? (
                <EmptyLine action={<AppLinkTo link={refusedLink({ page: null })} className={buttonClass('secondary', 'sm')}>{t('firstPage')}</AppLinkTo>}>{t('noSuchPage')}</EmptyLine>
              ) : (
                <>
                  <CallsTable rows={list.rows} empty={t('empty')} label={t('tableLabel')} />
                  <Pager page={Math.floor(list.offset / list.limit) + 1} pages={Math.max(1, Math.ceil(list.total / list.limit))} total={list.total} pageSize={list.limit} linkOf={(p) => refusedLink({ page: p > 1 ? p : null })} />
                </>
              )
            ) : (
              <DataState query={data.rows.list} />
            )}
          </Panel>
        </>
      )}
    </div>
  )
}
