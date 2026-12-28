import { useNavigate, useSearch } from '@tanstack/react-router'
import { ArrowDownUp, ArrowRight, Check, ChevronDown } from 'lucide-react'
import { useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { CallsTable } from '../../components/blocks/CallsTable'
import { Pager } from '../../components/blocks/DataTable'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { FilterBar, type FilterDef } from '../../components/blocks/FilterBar'
import { ListHeader, StatusCounts } from '../../components/blocks/ListHeader'
import { LossGroupList } from '../../components/blocks/LossGroupList'
import { EventTag } from '../../components/events/EventTag'
import { NS_EVENTS } from '../../components/events/i18n'
import { useCanonical } from '../../components/blocks/useCanonical'
import { VolumeChart } from '../../components/blocks/VolumeChart'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from '../../components/ui/menu'
import { Panel } from '../../components/ui/panel'
import { Segmented } from '../../components/ui/segmented'
import { fmtInt, fmtSpan } from '../../lib/format'
import { plainLink, type Search } from '../../lib/links'
import { snapshotNow, useAccounts, useCallsPage, useConfig, useStatus } from '../../data'
import { emptyWindow } from '../../data/views/window'
import { IMPACT_ORDER } from '../../data/views/events'
import { canonicalCalls, LIST_SORTS, OUTCOMES, projectNames, readCalls, REST_OUTCOMES, restOf, restPatch, RUNNING_SORTS, sortOf, tileOf, tilePatch, TILES, type Address, type RestOutcome, type Tile } from '../../data/views/calls'
import { formatInstant } from '../../data/views/settings'
import { fillBuckets, subtractRefusedBuckets } from '../../data/views/stats'
import { useHasFeature, useHasPermission } from '../../runtime'
import './calls.css'
import { NS } from './i18n'
import { rememberList } from './memory'

const ENDED_ONLY = ['reason', 'code', 'code_missing', 'stop', 'status', 'outcome'] as const
const FLAT_OUTCOMES: ReadonlySet<string> = new Set(['internal_error', 'exhausted', 'stalled', 'deadline_exceeded'])

/**
 * `/calls` 调用: "哪些调用出了问题？" The title row holds the counts that are
 * the filter, the rarer outcomes behind one that opens a menu of them; filters
 * stay in view or behind "更多筛选"; a collapsible volume chart follows every
 * filter; the table is a page of calls and a row opens the call, under a line
 * that says how many more are running. "按原因归组" narrows the page to the
 * calls that were not recovered and swaps their table for the reasons.
 */
export default function CallsPage() {
  const { t, i18n } = useTranslation(NS)
  const { t: tEvents } = useTranslation(NS_EVENTS)
  const lang = i18n.language
  const address = useSearch({ from: '/calls' }) as Address
  const navigate = useNavigate()
  const now = snapshotNow()
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const ledgerOn = hasLedger && canReadCalls
  const read = readCalls(address, now)
  const canonical = useMemo(() => canonicalCalls(address, snapshotNow()), [address])
  const data = useCallsPage(address, ledgerOn)
  const optionsWanted = ledgerOn && (data.list.isFetched || data.plan.list === null)
  const config = useConfig({ enabled: optionsWanted })
  const accounts = useAccounts({ enabled: optionsWanted })
  useStatus({ every: 15_000, enabled: ledgerOn })
  useCanonical(address, canonical)
  useEffect(() => rememberList(canonical as Search), [canonical])

  if (!ledgerOn) {
    return (
      <div className="page calls-page">
        <ListHeader title={t('nav.calls')} />
        <EmptyLine framed>{t(!hasLedger ? 'ledgerDisabled' : 'noPermissionList')}</EmptyLine>
      </div>
    )
  }

  const { plan } = data
  const grouped = canonical.group === 1
  const go = (patch: Address) => {
    const next: Address = { ...canonical, page: undefined }
    for (const [k, v] of Object.entries(patch)) if (v === undefined) delete next[k]
    else next[k] = v
    void navigate({ to: '/calls', search: next } as unknown as Parameters<typeof navigate>[0])
  }
  const linkWith = (patch: Address) => {
    const next: Address = { ...canonical }
    for (const [k, v] of Object.entries(patch)) if (v === undefined) delete next[k]
    else next[k] = v
    return plainLink('/calls', next as Search)
  }
  /** The reasons are those of the calls that were not recovered: the view picks that count, and every other count leaves the view. */
  const tileLink = (v: Tile) => linkWith({ ...tilePatch(v), ...(v === 'not_recovered' ? {} : { group: undefined }) })

  if (plan.blocked) {
    return (
      <div className="page calls-page">
        <ListHeader title={t('nav.calls')} />
        <EmptyLine framed action={<AppLinkTo link={plainLink('/calls')} className={buttonClass('secondary', 'sm')}>{t('blocked.clear')}</AppLinkTo>}>
          {plan.blocked.kind === 'call_id' ? t('blocked.callId') : plan.blocked.kind === 'window' ? t('blocked.window') : t('blocked.filter', { key: plan.blocked.key })}
        </EmptyLine>
      </div>
    )
  }

  const f = read.filters
  const configData = config.data
  const models = (configData?.models ?? []).map((m) => m.model)
  const keys = (configData?.keys ?? []).map((k) => k.id)
  const policies = (configData?.policies ?? []).map((p) => p.name)
  const projects = configData ? projectNames(configData) : []
  const ids = (accounts.data?.accounts ?? []).map((a) => a.id)
  const mono = (list: readonly string[], now?: unknown) => [...new Set([...list, ...(typeof now === 'string' ? [now] : [])])].map((v) => ({ value: v, label: v, mono: true }))
  const withNone = (current: unknown, label: string) => [...mono(projects, current).filter((o) => o.value !== 'none'), { value: 'none', label, mono: false }]
  const span = read.window.ok && 'start_time' in read.window.params
  const allTime = read.window.ok && 'period' in read.window.params && read.window.params.period === 'all'
  const filters: FilterDef[] = [
    { key: 'project', label: t('f.project'), value: typeof f.project === 'string' ? f.project : undefined, options: withNone(f.project, t('common.noProject')) },
    { key: 'model', label: t('f.model'), value: typeof f.model === 'string' ? f.model : undefined, options: mono(models, f.model) },
    { key: 'outcome', label: t('f.outcome'), value: typeof f.outcome === 'string' ? f.outcome : undefined, options: OUTCOMES.map((o) => ({ value: o, label: t(`outcome.${o}`) })) },
    {
      key: 'period',
      label: t('period.label'),
      value: span || read.result === 'running' || allTime ? undefined : address.period === '24h' ? '24h' : '7d',
      required: true,
      display: read.result === 'running' ? t('nowWindow') : allTime ? tEvents('allTime') : span ? fmtSpan(Number(address.from), Number(address.to), lang) : undefined,
      options: [
        { value: '24h', label: t('period.24h') },
        { value: '7d', label: t('period.7d') },
      ],
    },
    {
      key: 'event',
      label: tEvents('tag.label'),
      value: typeof f.event === 'string' ? f.event : undefined,
      options: [...(typeof f.event === 'string' && f.event !== 'none' ? [{ value: f.event, label: tEvents('tag.this') }] : []), { value: 'none', label: tEvents('tag.none') }],
      ...(f.event !== undefined || f.event_impact !== undefined
        ? { tag: { content: <EventTag event={typeof f.event === 'string' ? f.event : undefined} impact={IMPACT_ORDER.find((w) => w === f.event_impact)} />, clearKey: f.event === undefined ? 'event_impact' : 'event' } }
        : {}),
    },
    { key: 'account', label: t('f.account'), value: typeof f.account === 'string' ? f.account : undefined, options: mono(ids, f.account) },
    { key: 'key_id', label: t('f.key'), value: typeof f.key_id === 'string' ? f.key_id : undefined, options: mono(keys, f.key_id) },
    { key: 'policy', label: t('f.mode'), value: typeof f.policy === 'string' ? f.policy : undefined, options: mono(policies, f.policy) },
    { key: 'declared_project', label: t('f.declared'), value: typeof f.declared_project === 'string' ? f.declared_project : undefined, options: withNone(f.declared_project, t('f.declaredNone')) },
    {
      key: 'process',
      label: t('f.process'),
      value: f.queued ? 'queued' : f.switched ? 'switched' : f.waited ? 'waited' : undefined,
      options: (['queued', 'switched', 'waited'] as const).map((p) => ({ value: p, label: t(`process.${p}`) })),
    },
    ...(read.result === 'running' ? [{ key: 'phase', label: t('f.phase'), value: read.phase, options: (['in_flight', 'queued'] as const).map((p) => ({ value: p, label: t(`phase.${p}`) })) }] : []),
  ]
  const onFilter = (k: string, v: string | undefined) => {
    if (k === 'period') return go({ period: v === '24h' ? '24h' : undefined, from: undefined, to: undefined })
    if (k === 'event') return go({ event: v, ...(v !== undefined && v === address.event && v !== 'none' ? {} : { event_impact: undefined }) })
    if (k === 'process') return go({ queued: v === 'queued' ? true : undefined, switched: v === 'switched' ? true : undefined, waited: v === 'waited' ? true : undefined })
    go({ [k]: v })
  }

  const total = data.tiles.data?.total
  const tile = tileOf(address, now)
  const counts: Record<Tile, number | null> = {
    all: total?.calls ?? null,
    first_try: total?.segments.first_try ?? null,
    recovered: total?.segments.recovered ?? null,
    undetermined: total?.segments.undetermined ?? null,
    not_recovered: total?.segments.not_recovered ?? null,
    refused: total ? (total.outcomes.refused ?? 0) : null,
    running: data.running.data?.total ?? null,
  }
  /** Only a record of an older version can leave the result of a call undetermined: that count stands where there are some. */
  const tiles = TILES.filter((v) => v !== 'undetermined' || tile === v || counts[v])
  const rest = grouped ? null : restOf(address, now)
  const others = REST_OUTCOMES.map((o) => ({ value: o, label: t(`outcome.${o}`), count: total ? (total.outcomes[o] ?? 0) : null })).filter((o) => o.count || o.value === rest)
  const list = data.list.data
  const sort = sortOf(address, now)
  const sorts = read.result === 'running' ? RUNNING_SORTS : LIST_SORTS
  /** What a list with no rows says: the condition that leaves it empty, or that there is nothing at all. */
  const emptyText = (): string => {
    const narrowed = read.phase !== undefined || Object.keys(f).length > 0
    if (read.result === 'running') return t(ENDED_ONLY.some((k) => k in f) ? 'emptyRunning' : narrowed ? 'noMatch' : 'noneRunning')
    if (list && emptyWindow(list.window)) return t('noWindow')
    if (read.result !== undefined && f.outcome !== undefined) return t('emptyBoth')
    return t(narrowed || read.result !== undefined ? 'noMatch' : 'noCalls')
  }
  const outOfRange = list !== undefined && list.rows.length === 0 && list.total > 0
  const live =
    read.result !== 'running' && counts.running ? (
      <p className="calls-live">
        <span className="calls-live__dot" aria-hidden="true" />
        {t('runningNote', { count: counts.running, n: fmtInt(counts.running, lang) })}
        <AppLinkTo link={tileLink('running')} className="calls-live__go">
          {t('seeRunning')}
          <ArrowRight size={14} strokeWidth={2} aria-hidden="true" />
        </AppLinkTo>
      </p>
    ) : null

  return (
    <div className="page calls-page">
      <ListHeader
        title={t('nav.calls')}
        actions={
          <Segmented<'list' | 'group'>
            label={t('view.label')}
            value={grouped ? 'group' : 'list'}
            onChange={(v) => go(v === 'group' ? { ...tilePatch('not_recovered'), group: 1 } : { group: undefined })}
            options={[
              { value: 'list', label: t('view.list') },
              { value: 'group', label: t('view.group') },
            ]}
          />
        }
        counts={
          <>
            {total || !data.tiles.isError ? <StaleNote query={data.tiles.isError ? data.tiles : data.running} /> : <DataState query={data.tiles} />}
            <StatusCounts<Tile, RestOutcome>
              label={t('f.outcome')}
              busy={!total && !data.tiles.isError}
              value={grouped ? 'not_recovered' : tile}
              linkOf={tileLink}
              items={tiles.map((v) => ({ value: v, label: t(`tile.${v}`), count: counts[v], ...(v === 'not_recovered' ? { tone: 'bad' as const } : {}), ...(v === 'refused' ? { hint: t('refusedHint') } : {}), ...(v === 'running' ? { hint: t('runningHint'), divided: true } : {}) }))}
              rest={others.length > 0 ? { label: t('tile.other'), count: total ? others.reduce((n, o) => n + (o.count ?? 0), 0) : null, value: rest, title: t('otherMenu'), items: others, onSelect: (o) => go(restPatch(o)) } : undefined}
            />
          </>
        }
      />
      <FilterBar
        filters={filters}
        onChange={onFilter}
        onClear={() => void navigate({ to: '/calls', search: { period: canonical.period, from: canonical.from, to: canonical.to } } as unknown as Parameters<typeof navigate>[0])}
        aside={
          grouped ? null : (
            <Menu>
              <MenuTrigger asChild>
                <button type="button" className={buttonClass('tertiary', 'sm', false, 'calls-sort')}>
                  <ArrowDownUp size={14} strokeWidth={2} aria-hidden="true" />
                  <span className="calls-sort__label">{t('sort.label')}</span>
                  <span className="calls-sort__value">{t(`sort.${sort}`)}</span>
                  <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />
                </button>
              </MenuTrigger>
              <MenuContent align="end">
                <MenuLabel>{t('sort.label')}</MenuLabel>
                {sorts.map((s) => (
                  <MenuItem key={s} onSelect={() => go({ sort_by: s === 'start' ? undefined : s })}>
                    <span className="menu__check">{sort === s ? <Check size={16} strokeWidth={2} /> : null}</span>
                    {t(`sort.${s}`)}
                  </MenuItem>
                ))}
              </MenuContent>
            </Menu>
          )
        }
      />
      {read.result === 'running' ? null : (
        <>
          <StaleNote query={data.chart} />
          {!data.chart.data ? (
            <Panel title={t('volume')}>
              <DataState query={data.chart} />
            </Panel>
          ) : data.chart.data.total.calls > 0 ? (
            (() => {
              const isRefusedOnly = f.outcome === 'refused'
              const exclRefused = !f.outcome && (data.chart.data.total.outcomes.refused ?? 0) > 0
              const refusedApplied = exclRefused && data.refusedChart.data !== undefined
              const filled = fillBuckets(data.chart.data.window, data.chart.data.bucket_ms, data.chart.data.buckets)
              const chartBuckets = refusedApplied ? subtractRefusedBuckets(filled, data.refusedChart.data?.buckets) : filled
              const noteParts = [
                data.chart.data.window.clipped ? t('since', { from: formatInstant(data.chart.data.window.from, lang) }) : null,
                refusedApplied ? t('editorial.chartNoRefused') : null,
              ].filter(Boolean)
              const onlyRefused = refusedApplied && chartBuckets.every((b) => b.calls === 0)
              return (
                <>
                  {data.refusedChart.isError ? <DataState query={data.refusedChart} /> : null}
                  <VolumeChart
                    id="calls"
                    title={t('volume')}
                    buckets={chartBuckets}
                    window={data.chart.data.window}
                    lane={tile === 'all' && !isRefusedOnly}
                    refusedOnly={isRefusedOnly}
                    exclRefused={refusedApplied}
                    onSelect={(from, to) => go({ from, to, period: undefined })}
                    empty={onlyRefused ? t('onlyRefused') : t('noMatch')}
                    note={noteParts.length > 0 ? noteParts.join(' · ') : undefined}
                  />
                </>
              )
            })()
          ) : null}
        </>
      )}
      {grouped ? (
        <Panel title={t('groups.title')} flush>
          <StaleNote query={data.groups} />
          {live}
          {data.groups.data ? (
            <LossGroupList
              groups={data.groups.data.groups ?? []}
              empty={t('groups.empty')}
              linkOf={(g) => plainLink('/calls', { ...(canonical as Search), page: null, group: null, result: 'not_recovered', outcome: null, ...(g.key === null ? { code_missing: true, code: null } : { code: g.key, code_missing: null }) })}
            />
          ) : plan.groups === null ? (
            <EmptyLine>{t('groups.empty')}</EmptyLine>
          ) : (
            <DataState query={data.groups} />
          )}
        </Panel>
      ) : list ? (
        <div className="calls-list">
          <StaleNote query={data.list} />
          <Panel flush>
            {live}
            {outOfRange ? (
              <EmptyLine action={<AppLinkTo link={linkWith({ page: undefined })} className={buttonClass('secondary', 'sm')}>{t('firstPage')}</AppLinkTo>}>{t('noSuchPage')}</EmptyLine>
            ) : (
              <>
                <CallsTable rows={list.rows} empty={emptyText()} label={t('tableLabel')} hideProject={false} flat={read.result === 'not_recovered' || (typeof f.outcome === 'string' && FLAT_OUTCOMES.has(f.outcome))} />
                <Pager page={read.page} pages={Math.max(1, Math.ceil(list.total / list.limit))} total={list.total} pageSize={list.limit} linkOf={(p) => linkWith({ page: p > 1 ? p : undefined })} />
              </>
            )}
          </Panel>
        </div>
      ) : (
        <DataState query={data.list} framed />
      )}
    </div>
  )
}
