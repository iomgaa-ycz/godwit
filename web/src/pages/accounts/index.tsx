import { useNavigate, useSearch } from '@tanstack/react-router'
import { CircleQuestionMark, Plus } from 'lucide-react'
import { useEffect, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { AttentionCard, accountRows } from '../../components/blocks/AttentionCard'
import { DataTable, type Column, type TableGroup } from '../../components/blocks/DataTable'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { NS_EVENTS } from '../../components/events/i18n'
import { Phrases } from '../../components/events/parts'
import { BandHead, BandKey, BandLimits, StatusBand } from '../../components/events/StatusBand'
import { ListHeader, StatusCounts } from '../../components/blocks/ListHeader'
import { AccountActionButton } from '../../components/data/AccountAction'
import { VendorIcon } from '../../components/data/marks'
import { PresetName, presetName } from '../../components/data/names'
import { MeterCell } from '../../components/data/QuotaMeter'
import { AppLinkTo } from '../../components/ui/app-link'
import { Badge } from '../../components/ui/badge'
import { Button, buttonClass } from '../../components/ui/button'
import { Panel } from '../../components/ui/panel'
import { accountLink, plainLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useNarrow } from '../../lib/narrow'
import { prefersReducedMotion, useAccounts, useCallsStats, useConfig, useEvents, usePresets, useStatus, type AccountBucket, type WireAccount } from '../../data'
import { coverOf, DAY_BY_ACCOUNT, dayEvents } from '../../data/views/account'
import { listsNaming } from '../../data/views/rules'
import { bucketOf, countBuckets, downGroups, groupAccounts, meteringOf, needsPresets, otherModels, presetMap, primaryOf, type AccountGroup } from '../../data/views/accounts'
import './accounts.css'
import { StateWithTime } from './bits'
import { useClosedGroups } from './closed'
import { NS } from './i18n'
import './i18n-view'
import { PoolPicture } from './Pool'

const POLL_MS = 3000
const BAND_POLL_MS = 30_000

const domId = (group: string): string => `acct-g-${encodeURIComponent(group)}`

/**
 * `/accounts` 账号: the title row with the three status counts (正常 · 恢复中
 * · 要处理, filters of the table), "要你处理" for the accounts that need a
 * person, the pool now, and the accounts under their models, whose bands open
 * and close. The accounts and the gateway's status are read every 3 s, the
 * events and the calls behind the 24-hour strips every 30 s; without the calls
 * the strips still show what went wrong. On a narrow screen a row keeps the
 * name, under it the state of an account that is not normal, and the meter;
 * the 24 hours are on the account's own page.
 */
export default function AccountsPage() {
  const { t } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const { bucket } = useSearch({ from: '/accounts' })
  const navigate = useNavigate()
  const accountsQuery = useAccounts({ every: POLL_MS })
  const statusQuery = useStatus({ every: POLL_MS })
  const configQuery = useConfig()
  const narrow = useNarrow()
  const eventsQuery = useEvents(dayEvents(), { every: BAND_POLL_MS })
  const dayQuery = useCallsStats(DAY_BY_ACCOUNT, { every: BAND_POLL_MS, enabled: !narrow })
  const accounts = accountsQuery.data?.accounts
  const presetsQuery = usePresets({ enabled: needsPresets(accounts) })
  const presets = useMemo(() => presetMap(presetsQuery.data?.presets), [presetsQuery.data])
  const order = useMemo(() => (configQuery.data?.models ?? []).map((m) => m.model), [configQuery.data])
  const groups = useMemo(() => groupAccounts(accounts ?? [], order), [accounts, order])
  const down = downGroups(groups, statusQuery.data?.models_without_callable)
  const closed = useClosedGroups(bucket)
  /** The group to bring into view once the full list is on the page. */
  const target = useRef<string | null>(null)
  useEffect(() => {
    if (target.current === null || bucket) return
    document.getElementById(domId(target.current))?.scrollIntoView({ block: 'start', behavior: prefersReducedMotion() ? 'auto' : 'smooth' })
    target.current = null
  })
  const answer = eventsQuery.data
  const cover = answer ? coverOf(answer.window) : null
  /** The reads behind the strips: what failed of them is one line over the table, and its retry reads that again. */
  const failed = [eventsQuery, dayQuery].filter((q) => q.isError)
  const counts = accounts ? countBuckets(accounts) : null
  const head = (
    <ListHeader
      title={t('nav.accounts')}
      actions={
        <AppLinkTo link={plainLink('/accounts/new')} className={buttonClass('secondary', 'sm')}>
          <Plus size={16} strokeWidth={2} aria-hidden="true" />
          {t('add')}
        </AppLinkTo>
      }
      counts={
        <StatusCounts<AccountBucket | 'all'>
          label={t('bucket.label')}
          busy={!accounts && !accountsQuery.isError}
          value={bucket ?? 'all'}
          linkOf={(v) => plainLink('/accounts', v === bucket || v === 'all' ? {} : { bucket: v })}
          items={[
            { value: 'normal', label: t('bucket.normal'), count: counts?.normal ?? null },
            { value: 'resting', label: t('bucket.resting'), count: counts?.resting ?? null, tone: 'warn' },
            { value: 'attention', label: t('bucket.attention'), count: counts?.attention ?? null, tone: 'bad' },
          ]}
        />
      }
    />
  )
  if (!accounts) {
    return (
      <div className="page acct-page">
        {head}
        <DataState query={accountsQuery} framed />
      </div>
    )
  }
  const presetOf = (a: Pick<WireAccount, 'preset'>): string => (a.preset === null ? t('list.noPreset') : (presetName(a.preset, presets.get(a.preset), t) ?? a.preset))

  type Row = { a: WireAccount; group: string }
  const shown: TableGroup<Row>[] = groups
    .map((g) => ({
      key: g.id,
      id: domId(g.id),
      label: g.kind === 'model' ? <span className={monoClass(g.key)}>{g.key}</span> : t(`list.${g.kind}`),
      meta: <GroupMarks group={g} down={down.has(g.id)} />,
      rows: (bucket ? g.rows.filter((a) => bucketOf(a) === bucket) : g.rows).map((a) => ({ a, group: g.key })),
      open: !closed.has(g.id),
      onToggle: () => closed.set([g.id], !closed.has(g.id)),
    }))
    .filter((g) => g.rows.length)
  const anyOpen = shown.some((g) => g.open)
  /** From a pool row that folded some of its accounts away: that model's rows, open and in view. */
  const goTo = (group: string) => {
    target.current = group
    closed.open(group)
    if (bucket) void navigate({ to: '/accounts', search: {} })
  }

  const stateOf = (a: WireAccount) => {
    const action = bucketOf(a) === 'resting' ? primaryOf(a, a.preset === null ? null : presets.get(a.preset)) : null
    return (
      <span className="acct-row__state">
        <StateWithTime account={a} compact />
        <AccountActionButton account={a} entry={action && 'ops' in action ? action : null} variant="secondary" size="xs" />
      </span>
    )
  }
  const columns: Column<Row>[] = [
    {
      key: 'name',
      header: t('table.account'),
      primary: true,
      under: narrow ? ({ a }) => (a.state === 'normal' ? null : stateOf(a)) : undefined,
      cell: ({ a, group }) => {
        const more = otherModels(a, group)
        return (
          <span className="acct-row__name">
            <VendorIcon preset={a.preset} />
            <span className="acct-row__text">
              <span className="mono">{a.id}</span>
              <Phrases
                className="acct-row__sub"
                parts={[
                  a.preset === null ? t('list.noPreset') : <PresetName key="preset" id={a.preset} read={presets.get(a.preset)} className="acct-row__preset" />,
                  ...(more > 0 ? [t('list.otherModels', { n: more, count: more })] : []),
                ]}
              />
            </span>
          </span>
        )
      },
    },
    { key: 'state', header: t('table.state'), width: 220, cell: ({ a }) => stateOf(a) },
    { key: 'meter', header: t('table.meter'), width: narrow ? undefined : 280, className: 'acct-c-meter', cell: ({ a }) => <MeterCell account={a} metering={meteringOf(a, presets)} /> },
    {
      key: 'day',
      header: <BandHead>{t('table.day')}</BandHead>,
      className: 'acct-c-day',
      cell: ({ a }) =>
        answer === undefined ? (
          eventsQuery.isError ? <span>{tEvents('statusUnread')}</span> : <span className="late">{t('data.loading')}</span>
        ) : cover?.kind === 'empty' ? (
          <span>{t('d.emptyWindow')}</span>
        ) : (
          <StatusBand account={a.id} events={answer.events} window={answer.window} stats={dayQuery.data} size="compact" />
        ),
    },
  ]
  const legend =
    narrow || cover?.kind === 'empty' || (answer === undefined && eventsQuery.isError) ? null : (
      <BandKey counted={dayQuery.data !== undefined || !dayQuery.isError} clipped={cover?.kind === 'clipped'}>
        <Button variant="ghost" size="xs">
          <CircleQuestionMark size={14} strokeWidth={2} aria-hidden="true" />
          {tEvents('legend.open')}
        </Button>
      </BandKey>
    )
  const fold =
    shown.length > 1 ? (
      <Button variant="tertiary" size="xs" onClick={() => closed.set(shown.map((g) => g.key), anyOpen)}>
        {t(anyOpen ? 'table.closeAll' : 'table.openAll')}
      </Button>
    ) : null

  return (
    <div className="page acct-page">
      {head}
      <StaleNote query={accountsQuery} />
      <AttentionCard rows={accountRows(accounts, presets)} />
      {accountsQuery.isError ? null : <StaleNote query={statusQuery} />}
      <PoolPicture groups={groups} status={statusQuery.data} presetOf={presetOf} listsOf={(id) => listsNaming(id, configQuery.data?.projects ?? [])} onGroup={goTo} />
      <Panel
        flush
        className="acct-table"
        title={t('table.title')}
        sub={t('table.by')}
        actions={
          legend || fold ? (
            <>
              {legend}
              {fold}
            </>
          ) : null
        }
      >
        {failed.length > 0 ? <DataState query={{ isError: true, error: failed[0].error, refetch: () => failed.map((q) => q.refetch()) }} /> : null}
        <DataTable
          label={t('table.label')}
          columns={narrow ? columns.filter((c) => c.key === 'name' || c.key === 'meter') : columns}
          groups={shown}
          rowKey={(r) => r.a.id}
          rowLink={(r) => accountLink(r.a.id)}
          rowClass={(r) => (bucket !== 'attention' && bucketOf(r.a) === 'attention' ? 'is-alert' : undefined)}
          empty={t(`table.empty.${bucket ?? 'all'}`)}
        />
        {answer ? <BandLimits answer={answer} since={cover?.kind === 'clipped' ? cover.from : null} /> : null}
      </Panel>
    </div>
  )
}

/** Beside a model's name, open or closed: how many of its accounts can take calls, red once no account takes the model's calls, and the ones that recover or need a person. */
function GroupMarks({ group, down }: { group: AccountGroup; down: boolean }) {
  const { t } = useTranslation(NS)
  const counts = countBuckets(group.rows)
  return (
    <span className="acct-marks">
      <Badge tone={down ? 'red' : 'gray'}>{t('table.callable', { n: group.callable, total: group.rows.length })}</Badge>
      {counts.resting ? <Badge tone="amber">{t('table.resting', { n: counts.resting })}</Badge> : null}
      {counts.attention ? <Badge tone="red">{t('table.attention', { n: counts.attention, count: counts.attention })}</Badge> : null}
    </span>
  )
}
