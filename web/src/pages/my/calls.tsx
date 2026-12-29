import { useNavigate, useSearch } from '@tanstack/react-router'
import { ArrowDownUp, ArrowRight, Check, ChevronDown } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Pager } from '../../components/blocks/DataTable'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { FilterBar, type FilterDef } from '../../components/blocks/FilterBar'
import { ListHeader, StatusCounts } from '../../components/blocks/ListHeader'
import { useReasonWords } from '../../components/blocks/LossGroupList'
import { useCanonical } from '../../components/blocks/useCanonical'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from '../../components/ui/menu'
import { PageHeader } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import { snapshotNow, toMyStatsQuery, useMyCallsStats, useMyKeys, useMyProjects, useMySources } from '../../data'
import { canonicalCalls, LIST_SORTS, OUTCOMES, readCalls, REST_OUTCOMES, restOf, restPatch, RUNNING_SORTS, sortOf, tileOf, tilePatch, TILES, type Address, type RestOutcome, type Tile } from '../../data/views/calls'
import { emptyWindow, requestWindow } from '../../data/views/window'
import { fmtInt, fmtSpan } from '../../lib/format'
import { plainLink, type Search } from '../../lib/links'
import { useGate, useHasFeature } from '../../runtime'
import { ownAddress, useMyCallsPage } from './data'
import { NS } from './i18n'
import { OwnCallsTable, OwnVolume } from './parts'
import './my.css'

const ENDED_ONLY = ['reason', 'code', 'code_missing', 'stop', 'status', 'outcome'] as const
const FLAT_OUTCOMES: ReadonlySet<unknown> = new Set(['internal_error', 'exhausted', 'stalled', 'deadline_exceeded'])
const PHASES = ['in_flight', 'queued', 'waiting', 'attempting'] as const
const PROCESSES = ['queued', 'switched', 'waited'] as const
const text = (v: unknown): string | undefined => (typeof v === 'string' ? v : undefined)

/** `/my/calls` 调用记录: the user's own calls, by the filters that are theirs to use. */
export default function MyCallsPage() {
  const { t } = useTranslation(NS)
  const allowed = useGate({ permission: 'calls.read_own' })
  const ledger = useHasFeature('ledger')
  return allowed && ledger ? (
    <List />
  ) : (
    <div className="page">
      <PageHeader title={t('nav.myCalls')} />
      <EmptyLine framed>{t(allowed ? 'ledgerOff' : 'gate.forbidden')}</EmptyLine>
    </div>
  )
}

function List() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const raw = useSearch({ from: '/my/calls' }) as Address
  const address = useMemo(() => ownAddress(raw), [raw])
  const navigate = useNavigate()
  const reason = useReasonWords()
  const now = snapshotNow()
  const read = readCalls(address, now)
  // The week is what the page shows without a word; one that a link wrote out stays, so that the way back is the same address.
  const canonical = useMemo(() => canonicalCalls(address, snapshotNow(), address.period === '7d' && address.from === undefined ? ['period'] : []), [address])
  useCanonical(raw, canonical)
  const data = useMyCallsPage(address)
  const { plan } = data

  const projects = useMyProjects()
  const sources = useMySources()
  const keys = useMyKeys({ include_archived: true })
  // Projects the user has left still have their calls: the window names them.
  const span = requestWindow({ period: address.period === 'all' ? undefined : address.period, from: address.from, to: address.to }, now)
  const past = useMyCallsStats(toMyStatsQuery({ dimension: 'project', ...(span.ok ? span.params : {}) }), { enabled: span.ok })

  const clean = (search: Address): Record<string, string | number | boolean> => {
    const out: Record<string, string | number | boolean> = {}
    for (const [k, v] of Object.entries(search)) {
      if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') out[k] = v
    }
    return out
  }
  const to = (search: Address) => void navigate({ to: '/my/calls', search: clean(search) })
  const patched = (base: Address, patch: Address): Address => {
    const next = { ...base }
    for (const [k, v] of Object.entries(patch)) if (v === undefined) delete next[k]
    else next[k] = v
    return next
  }
  const go = (patch: Address) => to(patched({ ...canonical, page: undefined }, patch))
  const linkWith = (patch: Address) => plainLink('/my/calls', patched(canonical, patch) as Search)

  if (plan.blocked) {
    return (
      <div className="page my-callspage">
        <ListHeader title={t('nav.myCalls')} />
        <EmptyLine framed action={<AppLinkTo link={plainLink('/my/calls')} className={buttonClass('secondary', 'sm')}>{t('calls.blocked.clear')}</AppLinkTo>}>
          {plan.blocked.kind === 'call_id' ? t('calls.blocked.callId') : plan.blocked.kind === 'window' ? t('calls.blocked.window') : t('calls.blocked.filter', { key: plan.blocked.key })}
        </EmptyLine>
      </div>
    )
  }

  const f = read.filters
  const running = read.result === 'running'
  const options = (list: readonly (string | null)[], current: unknown) => [...new Set([...list, text(current) ?? null])].filter((v): v is string => v !== null && v !== 'none').sort((a, b) => a.localeCompare(b, 'en'))
  const plain = (v: string) => ({ value: v, label: v })
  const mono = (v: string) => ({ value: v, label: v, mono: true })
  const none = (label: string) => ({ value: 'none', label })
  const ownNames = options([...(projects.data?.projects ?? []).map((p) => p.name), ...(past.data?.groups ?? []).map((g) => g.key)], f.project)
  const keyNames = new Map((keys.data?.keys ?? []).map((k) => [k.id, k.name]))
  const ranged = read.window.ok && 'start_time' in read.window.params
  const filters: FilterDef[] = [
    { key: 'project', label: t('calls.f.project'), value: text(f.project), options: [...ownNames.map(plain), none(t('common.noProject'))] },
    { key: 'model', label: t('calls.f.model'), value: text(f.model), options: options((sources.data?.sources ?? []).flatMap((s) => s.models), f.model).map(mono) },
    { key: 'key_id', label: t('calls.f.key'), value: text(f.key_id), options: options([...keyNames.keys()], f.key_id).map((id) => ({ value: id, label: keyNames.get(id) ?? id, text: `${keyNames.get(id) ?? ''} ${id}`.trim() })) },
    {
      key: 'period',
      label: t('period.label'),
      value: ranged || running ? undefined : address.period === '24h' ? '24h' : '7d',
      required: true,
      display: running ? t('calls.nowWindow') : ranged ? fmtSpan(Number(address.from), Number(address.to), lang) : undefined,
      options: [
        { value: '24h', label: t('period.24h') },
        { value: '7d', label: t('period.7d') },
      ],
    },
    { key: 'outcome', label: t('calls.f.outcome'), value: text(f.outcome), options: OUTCOMES.map((o) => ({ value: o, label: t(`calls.outcome.${o}`) })) },
    { key: 'process', label: t('calls.f.process'), value: PROCESSES.find((p) => f[p]), options: PROCESSES.map((p) => ({ value: p, label: t(`process.${p}`) })) },
    ...(running ? [{ key: 'phase', label: t('calls.f.phase'), value: read.phase, options: PHASES.map((p) => ({ value: p, label: t(`calls.phase.${p}`) })) }] : []),
    // Reached by links from other pages: shown so that they can be cleared.
    ...(f.code !== undefined || f.code_missing !== undefined
      ? [{ key: 'code', label: t('calls.f.code'), value: text(f.code) ?? 'none', options: [text(f.code) === undefined ? none(t('group.none')) : { value: String(f.code), label: reason(String(f.code)).text }] }]
      : []),
    ...(f.policy !== undefined ? [{ key: 'policy', label: t('calls.f.policy'), value: text(f.policy), options: [mono(String(f.policy))] }] : []),
    ...(f.declared_project !== undefined ? [{ key: 'declared_project', label: t('calls.f.declared'), value: text(f.declared_project), options: [f.declared_project === 'none' ? none(t('calls.f.declaredNone')) : plain(String(f.declared_project))] }] : []),
  ]
  const onFilter = (k: string, v: string | undefined) => {
    if (k === 'period') return go({ period: v === '24h' ? '24h' : undefined, from: undefined, to: undefined })
    if (k === 'process') return go(Object.fromEntries(PROCESSES.map((p) => [p, v === p ? true : undefined])))
    if (k === 'code') return go({ code: undefined, code_missing: undefined })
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
  const rest = restOf(address, now)
  const others = REST_OUTCOMES.map((o) => ({ value: o, label: t(`calls.outcome.${o}`), count: total ? (total.outcomes[o] ?? 0) : null })).filter((o) => o.count || o.value === rest)
  const sort = sortOf(address, now)
  const list = data.list.data
  const narrowed = read.phase !== undefined || Object.keys(f).length > 0
  const empty = (): string => {
    if (running) return t(ENDED_ONLY.some((k) => k in f) ? 'calls.emptyRunning' : narrowed ? 'calls.noMatch' : 'calls.noneRunning')
    if (list && emptyWindow(list.window)) return t('noWindow')
    if (read.result !== undefined && f.outcome !== undefined) return t('calls.emptyBoth')
    return t(narrowed || read.result !== undefined ? 'calls.noMatch' : 'noCalls')
  }

  return (
    <div className="page my-callspage">
      <ListHeader
        title={t('nav.myCalls')}
        counts={
          <>
            {total === undefined && data.tiles.isError ? <DataState query={data.tiles} /> : <StaleNote query={data.tiles} />}
            <StatusCounts<Tile, RestOutcome>
              label={t('calls.outcomeLabel')}
              busy={!total && !data.tiles.isError}
              value={tile}
              linkOf={(v) => linkWith(tilePatch(v))}
              items={TILES.filter((v) => v !== 'undetermined' || tile === v || counts[v]).map((v) => ({
                value: v,
                label: t(`calls.tile.${v}`),
                count: counts[v],
                ...(v === 'not_recovered' ? { tone: 'bad' as const } : {}),
                ...(v === 'refused' ? { hint: t('calls.refusedHint') } : {}),
                ...(v === 'running' ? { hint: t('calls.runningHint'), divided: true } : {}),
              }))}
              rest={others.length > 0 ? { label: t('calls.tile.other'), count: total ? others.reduce((n, o) => n + (o.count ?? 0), 0) : null, value: rest, title: t('calls.otherMenu'), items: others, onSelect: (o) => go(restPatch(o)) } : undefined}
            />
          </>
        }
      />
      <FilterBar
        filters={filters}
        onChange={onFilter}
        onClear={() => to({ period: canonical.period, from: canonical.from, to: canonical.to })}
        aside={
          <Menu>
            <MenuTrigger asChild>
              <button type="button" className={buttonClass('tertiary', 'sm', false, 'my-sort')}>
                <ArrowDownUp size={14} strokeWidth={2} aria-hidden="true" />
                <span className="my-sort__label">{t('calls.sort.label')}</span>
                <span>{t(`calls.sort.${sort}`)}</span>
                <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />
              </button>
            </MenuTrigger>
            <MenuContent align="end">
              <MenuLabel>{t('calls.sort.label')}</MenuLabel>
              {(running ? RUNNING_SORTS : LIST_SORTS).map((s) => (
                <MenuItem key={s} onSelect={() => go({ sort_by: s === 'start' ? undefined : s })}>
                  <span className="menu__check">{sort === s ? <Check size={16} strokeWidth={2} /> : null}</span>
                  {t(`calls.sort.${s}`)}
                </MenuItem>
              ))}
            </MenuContent>
          </Menu>
        }
      />
      {running ? null : <OwnVolume id="my-calls" chart={data.chart} refused={data.refused} lane={tile === 'all'} refusedOnly={f.outcome === 'refused'} onSelect={(from, end) => go({ from, to: end, period: undefined })} />}
      {list === undefined ? (
        <DataState query={data.list} framed />
      ) : (
        <>
          <StaleNote query={data.list} />
          <Panel flush>
            {!running && counts.running ? (
              <p className="my-live tnum">
                <span className="my-live__dot" aria-hidden="true" />
                {t('calls.runningNote', { count: counts.running, n: fmtInt(counts.running, lang) })}
                <AppLinkTo link={linkWith({ ...tilePatch('running') })} className="link">
                  {t('calls.seeRunning')}
                  <ArrowRight size={14} strokeWidth={2} aria-hidden="true" />
                </AppLinkTo>
              </p>
            ) : null}
            {list.rows.length === 0 && list.total > 0 ? (
              <EmptyLine action={<AppLinkTo link={linkWith({ page: undefined })} className={buttonClass('secondary', 'sm')}>{t('calls.firstPage')}</AppLinkTo>}>{t('calls.noSuchPage')}</EmptyLine>
            ) : (
              <>
                <OwnCallsTable rows={list.rows} label={t('calls.table')} empty={empty()} flat={read.result === 'not_recovered' || FLAT_OUTCOMES.has(f.outcome)} />
                <Pager page={read.page} pages={Math.max(1, Math.ceil(list.total / list.limit))} total={list.total} pageSize={list.limit} linkOf={(p) => linkWith({ page: p > 1 ? p : undefined })} />
              </>
            )}
          </Panel>
        </>
      )}
    </div>
  )
}
