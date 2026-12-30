import { useNavigate, useSearch } from '@tanstack/react-router'
import { CircleQuestionMark } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AttentionCard, accountRows } from '../../components/blocks/AttentionCard'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DataTable, type Column, type TableGroup } from '../../components/blocks/DataTable'
import { slotColumns } from '../../components/blocks/slot-columns'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { ListHeader, StatusCounts } from '../../components/blocks/ListHeader'
import { AccountActionButton } from '../../components/data/AccountAction'
import { VendorIcon } from '../../components/data/marks'
import { PresetName } from '../../components/data/names'
import { MeterCell } from '../../components/data/QuotaMeter'
import { NS_EVENTS } from '../../components/events/i18n'
import { Phrases } from '../../components/events/parts'
import { BandHead, BandKey, BandLimits, StatusBand } from '../../components/events/StatusBand'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { Panel } from '../../components/ui/panel'
import { fmtInt } from '../../lib/format'
import { accountLink, plainLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useNarrow } from '../../lib/narrow'
import {
  prefersReducedMotion,
  useAccounts,
  useCallsStats,
  useConfig,
  useEvents,
  usePresets,
  useStatus,
  type AccountBucket,
  type WireAccount,
} from '../../data'
import { toStatsQuery } from '../../data/contract'
import { coverOf, DAY_BY_ACCOUNT, DAY_BY_MODEL, dayEvents } from '../../data/views/account'
import { bucketOf, countBuckets, downGroups, groupAccounts, meteringOf, modelKey, needsPresets, otherModels, presetMap, primaryOf, type AccountGroup } from '../../data/views/accounts'
import { listsNaming } from '../../data/views/rules'
import { sameWindow } from '../../data/views/window'
import { PageActionsOutlet, SlotFeet, useHasFeature, useHasPermission, useSlotItems } from '../../runtime'
import './accounts.css'
import { StateWithTime, TagChip } from './bits'
import { useClosedGroups } from './closed'
import { NS } from './i18n'
import './i18n-view'
import { ModelStabilityStrip } from './ModelStabilityStrip'

const POLL_MS = 3000
const BAND_POLL_MS = 30_000

const domId = (group: string): string => `acct-g-${encodeURIComponent(group)}`

export default function AccountsPage() {
  const { t, i18n } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const lang = i18n.language
  const { bucket } = useSearch({ from: '/accounts' })
  const navigate = useNavigate()
  const canReadAccounts = useHasPermission('accounts.read_all')
  const canManage = useHasPermission('accounts.manage')
  const hasLedger = useHasFeature('ledger')
  const hasEvents = useHasFeature('events')
  const canReadCalls = useHasPermission('calls.read_all')
  const narrow = useNarrow()
  const slots = useSlotItems('accounts:columns')

  const showEvents = hasEvents && canReadAccounts
  const showStats = !narrow && hasLedger && canReadCalls
  const showBandCol = !narrow && showEvents
  const showModelBand = !narrow && (showEvents || showStats)

  const accountsQuery = useAccounts({ every: POLL_MS })
  const statusQuery = useStatus({ every: POLL_MS, enabled: canReadAccounts })
  const configQuery = useConfig({ enabled: canReadAccounts })
  const eventsQuery = useEvents(dayEvents(), { every: BAND_POLL_MS, enabled: showEvents })
  const dayQuery = useCallsStats(DAY_BY_ACCOUNT, { every: BAND_POLL_MS, enabled: canReadAccounts && showStats })
  const modelDayQuery = useCallsStats(DAY_BY_MODEL, { every: BAND_POLL_MS, enabled: canReadAccounts && showStats })
  const modelWin = modelDayQuery.data ? sameWindow(modelDayQuery.data.window) : null
  const needModelRefused = canReadAccounts && showStats && modelWin !== null && (modelDayQuery.data?.total.outcomes.refused ?? 0) > 0
  const modelRefusedQuery = useCallsStats(toStatsQuery({ dimension: 'model', outcome: 'refused', ...modelWin }), {
    enabled: needModelRefused,
  })
  const [lastMatchedModel, setLastMatchedModel] = useState<{
    key: string
    stats: NonNullable<typeof modelDayQuery.data>
    refused: typeof modelRefusedQuery.data
  } | null>(null)
  const modelPairMatched =
    modelDayQuery.data !== undefined &&
    (!needModelRefused ||
      (modelRefusedQuery.data !== undefined &&
        modelRefusedQuery.data.window.from === modelDayQuery.data.window.from &&
        modelRefusedQuery.data.window.to === modelDayQuery.data.window.to))
  const matchedKey =
    modelPairMatched && modelDayQuery.data
      ? `${modelDayQuery.data.snapshot_at}|${needModelRefused ? (modelRefusedQuery.data?.snapshot_at ?? '') : 'none'}`
      : null
  if (matchedKey !== null && modelDayQuery.data && lastMatchedModel?.key !== matchedKey) {
    setLastMatchedModel({
      key: matchedKey,
      stats: modelDayQuery.data,
      refused: needModelRefused ? modelRefusedQuery.data : undefined,
    })
  }
  const effectiveModelPair = !showStats
    ? null
    : modelPairMatched && modelDayQuery.data
      ? { stats: modelDayQuery.data, refused: needModelRefused ? modelRefusedQuery.data : undefined }
      : modelRefusedQuery.isError
        ? null
        : lastMatchedModel
  const accounts = accountsQuery.data?.accounts
  const presetsQuery = usePresets({ enabled: canReadAccounts && needsPresets(accounts) })
  const presets = useMemo(() => presetMap(presetsQuery.data?.presets), [presetsQuery.data])
  const order = useMemo(() => (configQuery.data?.models ?? []).map((m) => m.model), [configQuery.data])
  const groups = useMemo(() => groupAccounts(accounts ?? [], order), [accounts, order])
  const down = downGroups(groups, statusQuery.data?.models_without_callable)
  const closed = useClosedGroups(bucket)
  const target = useRef<string | null>(null)

  useEffect(() => {
    if (target.current === null || bucket) return
    document.getElementById(domId(target.current))?.scrollIntoView({ block: 'start', behavior: prefersReducedMotion() ? 'auto' : 'smooth' })
    target.current = null
  })

  if (!canReadAccounts) {
    return (
      <div className="page acct-page">
        <ListHeader title={t('nav.accounts')} />
        <EmptyLine framed>{t('noPermissionList')}</EmptyLine>
      </div>
    )
  }

  const answer = eventsQuery.data
  const cover = answer ? coverOf(answer.window) : null
  const failed = [
    ...(showEvents ? [eventsQuery] : []),
    ...(showStats ? [dayQuery, modelDayQuery] : []),
    ...(needModelRefused ? [modelRefusedQuery] : []),
  ].filter((q) => q.isError)
  const counts = accounts ? countBuckets(accounts) : null

  const head = (
    <ListHeader
      title={t('nav.accounts')}
      actions={<PageActionsOutlet page="accounts" />}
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

  const goTo = (group: string) => {
    let dest = group
    if (!groups.some((g) => g.id === group) && group.startsWith('model:')) {
      const k = group.slice('model:'.length)
      const hostGroup = groups.find((g) => g.rows.some((a) => a.models.some((m) => modelKey(m) === k)))
      if (hostGroup) dest = hostGroup.id
    }
    target.current = dest
    closed.open(dest)
    if (bucket) void navigate({ to: '/accounts', search: {} })
  }

  const stateOf = (a: WireAccount) => {
    const action = canManage && bucketOf(a) === 'resting' ? primaryOf(a, a.preset === null ? null : presets.get(a.preset)) : null
    return (
      <span className="acct-row__state">
        <StateWithTime account={a} compact />
        <AccountActionButton account={a} entry={action && 'ops' in action ? action : null} variant="secondary" size="xs" />
      </span>
    )
  }

  const context = { day: dayQuery.data, failed: dayQuery.isError }
  const columns: Column<Row>[] = [
    {
      key: 'name',
      header: t('table.account'),
      primary: true,
      under: narrow ? ({ a }) => (a.state === 'normal' ? null : stateOf(a)) : undefined,
      cell: ({ a, group }) => {
        const more = otherModels(a, group)
        const allowlists = listsNaming(a.id, configQuery.data?.projects ?? [])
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
                  ...(allowlists.length > 0 ? [`${t('editorial.projectAllowlist')} ${allowlists.join(', ')}`] : []),
                ]}
              />
              <TagChips tags={a.source_tags} />
            </span>
          </span>
        )
      },
    },
    { key: 'state', header: t('table.state'), width: 200, cell: ({ a }) => stateOf(a) },
    {
      key: 'slots',
      header: t('editorial.inFlightSlots'),
      width: 152,
      className: 'acct-c-slots',
      cell: ({ a }) => {
        const cap = a.limits.max_concurrency
        const active = a.admission.active
        const queued = a.admission.queued
        const ratio = cap > 0 ? Math.min(1, active / cap) : 0
        return (
          <span className="acct-slots tnum">
            <span className="acct-slots__num">
              {fmtInt(active, lang)} / {cap > 0 ? fmtInt(cap, lang) : t('list.unlimited')}
              {queued > 0 ? ` · ${t('pool.waiting', { n: queued })}` : ''}
            </span>
            {cap > 0 ? (
              <span className="acct-slots__track" aria-hidden="true">
                <span className={active >= cap ? 'acct-slots__fill is-full' : 'acct-slots__fill'} style={{ width: `${ratio * 100}%` }} />
              </span>
            ) : null}
          </span>
        )
      },
    },
    { key: 'meter', header: t('table.meter'), width: narrow ? undefined : 240, className: 'acct-c-meter', cell: ({ a }) => <MeterCell account={a} metering={meteringOf(a, presets)} /> },
    ...(showBandCol
      ? [
          {
            key: 'day',
            header: <BandHead>{t('table.day')}</BandHead>,
            className: 'acct-c-day',
            cell: ({ a }: Row) =>
              answer === undefined ? (
                eventsQuery.isError ? <span>{tEvents('statusUnread')}</span> : <span className="late">{t('data.loading')}</span>
              ) : cover?.kind === 'empty' ? (
                <span>{t('d.emptyWindow')}</span>
              ) : (
                <StatusBand account={a.id} events={answer.events} window={answer.window} stats={showStats ? dayQuery.data : undefined} size="compact" />
              ),
          } satisfies Column<Row>,
        ]
      : []),
    ...slotColumns(slots, context).map((c): Column<Row> => ({ key: c.key, header: c.header, num: c.num, width: c.width, cell: (r) => c.cell(r.a) })),
  ]

  const legend =
    !showBandCol || cover?.kind === 'empty' || (answer === undefined && eventsQuery.isError) ? null : (
      <BandKey counted={showStats && (dayQuery.data !== undefined || !dayQuery.isError)} clipped={cover?.kind === 'clipped'}>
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
      <ModelStabilityStrip
        accounts={accounts}
        order={order}
        down={down}
        events={answer?.events}
        eventsExpected={showEvents}
        window={answer?.window ?? effectiveModelPair?.stats.window}
        modelStats={effectiveModelPair?.stats}
        refusedStats={effectiveModelPair?.refused}
        showBand={showModelBand}
        onSelectModel={goTo}
      />
      <AttentionCard rows={accountRows(accounts, presets)} />
      {accountsQuery.isError ? null : <StaleNote query={statusQuery} />}
      <Panel
        flush
        className={slots.length > 0 ? 'acct-table acct-table--more' : 'acct-table'}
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
        {narrow ? null : <SlotFeet items={slots} props={context} />}
        {answer ? <BandLimits answer={answer} since={cover?.kind === 'clipped' ? cover.from : null} /> : null}
      </Panel>
    </div>
  )
}

const TAGS_SHOWN = 3
function TagChips({ tags }: { tags: readonly string[] }) {
  const { t } = useTranslation(NS)
  if (tags.length === 0) return null
  const rest = tags.slice(TAGS_SHOWN)
  return (
    <span className="acct-tags" role="group" aria-label={t('sourceTags.label')}>
      {tags.slice(0, TAGS_SHOWN).map((tag) => (
        <TagChip key={tag} tag={tag} />
      ))}
      {rest.length > 0 ? (
        <span className="acct-tags__more tnum" title={rest.join(', ')}>
          +{rest.length}
        </span>
      ) : null}
    </span>
  )
}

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
