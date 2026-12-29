import { useParams } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataTable, type Column } from '../../components/blocks/DataTable'
import { CellError, DataState, StaleNote } from '../../components/blocks/DataState'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { PageTabs, useTabParam } from '../../components/blocks/PageTabs'
import { SummaryRow, type SummaryItem } from '../../components/blocks/SummaryRow'
import { AccountActionButton, useReadCheck } from '../../components/data/AccountAction'
import { OutcomeBars, OutcomeLegend } from '../../components/data/charts'
import { NS_DATA } from '../../components/data/i18n'
import { CallLink, presetName, ProjectName, When } from '../../components/data/names'
import { MeterCell } from '../../components/data/QuotaMeter'
import { BandAlone, BandKey, BandLimits, StatusBand } from '../../components/events/StatusBand'
import { Phrases } from '../../components/events/parts'
import { AppLinkTo } from '../../components/ui/app-link'
import { Button, buttonClass } from '../../components/ui/button'
import { CopyButton } from '../../components/ui/copy-button'
import { Na } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import { fmtInt } from '../../lib/format'
import { accountEditLink, plainLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useNarrow } from '../../lib/narrow'
import { refreshModels, useAccount, useAccounts, useCallList, useCallsStats, useCallsStatsQueries, useConfig, useEvents, usePresets, useWrite, type WireAccount } from '../../data'
import { failureCode } from '../../data/errors'
import { accountKey } from '../../data/views/writes'
import { fillBuckets } from '../../data/views/stats'
import { attemptsOf, coverOf, DAY_BY_ACCOUNT, dayEvents, discoveryView, failureOn, fileEditable, FIRST_PROJECTS, rankProjects, settingsView, shownFile, watchdogOf, type Cover } from '../../data/views/account'
import { extraOpsOf, meteringOf, needsPresets, presetMap, primaryOf, secondaryRelogin } from '../../data/views/accounts'
import { listsNaming } from '../../data/views/rules'
import { formatInstant } from '../../data/views/settings'
import { useHasFeature, useHasPermission } from '../../runtime'
import './accounts.css'
import { ListNextStep, ListsNote, StateWithTime, TagChip } from './bits'
import { NS } from './i18n'
import './i18n-view'

const POLL_MS = 10_000

const refreshId = (id: string): string => id
const refreshFn = (id: string) => refreshModels(id)

/**
 * `/accounts/$id` 账号详情: name, preset and state with the one button the
 * state offers and "编辑"; the facts; three tabs — 概况 (24 hours of calls
 * over the account's own state, the discovered models, the projects that used
 * it), 最近失败, 配置. The account
 * is read every 10 s. The calls of the last 24 hours and the pool's events of
 * the same day are asked for together; every other request waits for the
 * calls and uses their answer's own window, and the events are drawn on it
 * too, so all of the page belongs to the same span.
 */
export default function AccountDetailPage() {
  const { id = '' } = useParams({ strict: false })
  return <AccountDetail key={id} id={id} />
}

/** One account's page. Moving to another account's page starts it afresh: what was written or checked belongs to the account it was for. */
function AccountDetail({ id }: { id: string }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const canReadAccounts = useHasPermission('accounts.read_all')
  const canManage = useHasPermission('accounts.manage')
  const hasLedger = useHasFeature('ledger')
  const hasEvents = useHasFeature('events')
  const canReadCalls = useHasPermission('calls.read_all')
  const ledgerOn = hasLedger && canReadCalls
  const eventsOn = hasEvents && canReadAccounts
  const query = useAccount(id, { every: POLL_MS })
  const gone = failureCode(query.error) === 'account_not_found'
  const detail = gone ? undefined : query.data
  const accounts = useAccounts()
  const config = useConfig({ enabled: canReadAccounts })
  const stats = useCallsStats(DAY_BY_ACCOUNT, { enabled: canReadAccounts })
  const window = stats.data?.window
  const cover = window === undefined ? null : coverOf(window)
  const span = window !== undefined && cover?.kind !== 'empty' ? { start_time: window.from, end_time: window.to } : null
  const presets = usePresets({ enabled: detail !== undefined && needsPresets([detail]) })
  const presetsById = useMemo(() => presetMap(presets.data?.presets), [presets.data])
  const projects = useCallsStats({ account: id, dimension: 'project', ...span }, { enabled: canReadAccounts && span !== null })
  const failures = useCallList({ account: id, failed: true, sort_by: 'start', order: 'desc', limit: 20, ...span }, { enabled: canReadAccounts && span !== null })
  const [tab, setTab] = useTabParam(['overview', 'failures', 'config'] as const)
  const troubles = useEvents(dayEvents(id), { enabled: tab === 'overview' })
  const crumbs = [{ label: t('nav.accounts'), link: plainLink('/accounts') }, { label: id, mono: true }]

  if (!canReadAccounts) {
    return (
      <div className="page acct-page">
        <DetailHeader crumbs={crumbs} title={id} />
        <EmptyLine framed>{t('noPermissionDetail')}</EmptyLine>
      </div>
    )
  }

  if (!detail) {
    return (
      <div className="page acct-page">
        <DetailHeader crumbs={crumbs} title={id} />
        {gone ? (
          <EmptyLine
            framed
            action={
              <AppLinkTo link={plainLink('/accounts')} className="link">
                {t('detail.notFoundBack')}
              </AppLinkTo>
            }
          >
            {t('detail.notFound', { id })}
          </EmptyLine>
        ) : (
          <DataState query={query} framed />
        )}
      </div>
    )
  }

  const a = detail
  const preset = a.preset === null ? undefined : presetsById.get(a.preset)
  const name = a.preset === null ? t('list.noPreset') : presetName(a.preset, preset, t)
  const madeFrom = name ?? <span className="mono">{a.preset}</span>
  /** The IDs under the name, each once; an ID that has no name already stands in its place. */
  const ids = [a.preset, a.adapter].filter((x, i, all) => x !== null && x !== (name ?? a.preset) && all.indexOf(x) === i)
  const l = a.limits
  const action = canManage ? primaryOf(a, preset) : null
  const extra = canManage ? extraOpsOf(a, preset) : null
  const again = canManage ? secondaryRelogin(a, action) : null
  const allowlistProjects = listsNaming(a.id, config.data?.projects ?? [])
  const summary: SummaryItem[] = [
    { label: t('detail.model'), value: a.models.length > 0 ? a.models.join(', ') : <Na />, mono: true, wide: 'narrow' },
    {
      label: t('detail.preset'),
      value: (
        <span className="acct-two">
          <span>{madeFrom}</span>
          {ids.length > 0 ? <Phrases className="acct-two__sub" parts={ids.map((id) => <span key={id} className="mono">{id}</span>)} /> : null}
        </span>
      ),
    },
    {
      label: t('detail.concurrency'),
      value:
        l.max_concurrency > 0 ? (
          <>
            <span className="tnum">{fmtInt(l.max_concurrency, lang)}</span>
            <span className="acct-flight-sub tnum">
              {t('detail.inFlightNow', { n: a.admission.active })}
              {a.admission.queued > 0 ? ` · ${t('pool.waiting', { n: a.admission.queued })}` : null}
            </span>
          </>
        ) : (
          t('list.unlimited')
        ),
    },
    { label: t('detail.rpm'), value: l.max_rpm > 0 ? <span className="tnum">{fmtInt(l.max_rpm, lang)}</span> : t('list.unlimited') },
    { label: t('detail.meter'), value: <MeterCell account={a} metering={meteringOf(a, presetsById)} />, wide: 'narrow' },
    { label: t('detail.weight'), value: <span className="tnum">{a.weight}</span> },
    { label: t('detail.priority'), value: <span className="tnum">{a.priority}</span> },
    { label: t('detail.proxy'), value: a.proxy_set ? t('common.yes') : t('common.no') },
    {
      label: t('sourceTags.label'),
      value:
        a.source_tags.length > 0 ? (
          <span className="acct-tags">
            {a.source_tags.map((tag) => (
              <TagChip key={tag} tag={tag} />
            ))}
          </span>
        ) : (
          <Na label={t('sourceTags.none')} />
        ),
    },
    ...(allowlistProjects.length > 0
      ? [
          {
            label: t('editorial.projectAllowlist'),
            value: (
              <span className="acct-allowlist">
                {allowlistProjects.map((project, idx) => (
                  <span key={project}>
                    {idx > 0 ? ', ' : null}
                    <ProjectName project={project} />
                  </span>
                ))}
              </span>
            ),
            wide: 'narrow' as const,
          },
        ]
      : []),
  ]
  const failuresTotal = failures.data?.total

  return (
    <div className="page acct-page acct-detail">
      <DetailHeader
        crumbs={crumbs}
        title={
          <span className="acct-dtitle">
            {a.id}
            <span className="acct-dtitle__preset">{madeFrom}</span>
          </span>
        }
        state={<StateWithTime account={a} />}
        actions={
          <>
            <AccountActionButton account={a} entry={action} variant="primary" />
            <AccountActionButton account={a} entry={extra ? { ops: extra } : null} variant="secondary" />
            <AccountActionButton account={a} entry={again ? { manual: again } : null} variant="secondary" />
            {canManage ? (
              <AppLinkTo link={accountEditLink(a.id)} className={buttonClass('secondary', 'sm')}>
                {t('action.edit')}
              </AppLinkTo>
            ) : null}
          </>
        }
      />
      <StaleNote query={query} />
      <SummaryRow items={summary} columns={4} />
      <PageTabs
        label={t('detail.tabs')}
        value={tab}
        onChange={setTab}
        items={[
          { value: 'overview', label: t('detail.overview') },
          { value: 'failures', label: t('detail.failures'), count: failuresTotal },
          { value: 'config', label: t('detail.config') },
        ]}
      />
      {tab === 'overview' ? (
        <Overview account={a} storage={accounts.data?.discovery_storage} stats={stats} troubles={troubles} projects={projects} cover={cover} ledgerOn={ledgerOn} eventsOn={eventsOn} hasLedger={hasLedger} />
      ) : tab === 'failures' ? (
        <Failures id={a.id} failures={failures} stats={stats} cover={cover} ledgerOn={ledgerOn} hasLedger={hasLedger} />
      ) : (
        <ConfigTab detail={detail} accountsDir={config.data?.accounts_dir} configQuery={config} />
      )}
    </div>
  )
}

type Query<T> = { data: T | undefined; isError: boolean; error: unknown; isPending?: boolean; refetch?: () => unknown }

function Overview({
  account,
  storage,
  stats,
  troubles,
  projects,
  cover,
  ledgerOn,
  eventsOn,
  hasLedger,
}: {
  account: WireAccount & { file: unknown }
  storage: 'file' | 'memory' | undefined
  stats: ReturnType<typeof useCallsStats>
  troubles: ReturnType<typeof useEvents>
  projects: ReturnType<typeof useCallsStats>
  cover: Cover | null
  ledgerOn: boolean
  eventsOn: boolean
  hasLedger: boolean
}) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const buckets = stats.data ? fillBuckets(stats.data.window, stats.data.bucket_ms, stats.data.groups?.find((g) => g.key === account.id)?.buckets ?? []) : []
  const total = buckets.reduce((n, b) => n + b.calls, 0)
  const own = attemptsOf(stats.data?.groups, account.id)
  const named = rankProjects(projects.data?.groups)
  const listed = named.slice(0, FIRST_PROJECTS)
  const overviewConfig = useConfig()
  const lists = listsNaming(account.id, overviewConfig.data?.projects ?? [])
  const window = ledgerOn ? stats.data?.window : troubles.data?.window
  const bandOn = window !== undefined && cover?.kind !== 'empty'
  const day = useMemo(() => (window === undefined ? null : { from: window.from, to: window.to, requested_from: null }), [window])
  const perProject = useCallsStatsQueries(ledgerOn ? listed.map((g) => ({ dimension: 'account' as const, project: g.key ?? '', start_time: window?.from, end_time: window?.to })) : [])
  const since = cover?.kind === 'clipped' ? t('d.since', { from: formatInstant(cover.from, lang) }) : null
  const attempts = (i: number) => attemptsOf(perProject[i]?.data?.groups, account.id)
  const failed = (i: number) => perProject[i]?.isError === true && !perProject[i]?.data
  const state = (i: number) => {
    const q = perProject[i]
    if (q?.data) return null
    return q?.isError ? <CellError query={q} /> : <span className="muted late">{t('data.loading')}</span>
  }
  const staleNote = (i: number) => {
    const q = perProject[i]
    return q?.isError && q.data ? <CellError query={q} /> : null
  }
  const cols: Column<{ g: (typeof listed)[number]; i: number }>[] = [
    { key: 'project', header: t('detail.project'), primary: true, cell: ({ g }) => <ProjectName project={g.key} search={{ period: '24h' }} /> },
    { key: 'calls', header: t('d.calls'), num: true, width: 140, cell: ({ g }) => fmtInt(g.calls, lang) },
    {
      key: 'attempts',
      header: t('detail.attempts'),
      num: true,
      width: 180,
      cell: ({ i }) => (
        <>
          {state(i) ?? (attempts(i) ? fmtInt(attempts(i)?.attempts ?? 0, lang) : <Na />)}
          {staleNote(i)}
        </>
      ),
    },
    { key: 'failed', header: t('detail.failed'), num: true, width: 140, cell: ({ i }) => (!failed(i) && attempts(i) ? fmtInt(attempts(i)?.failed ?? 0, lang) : <Na />) },
  ]
  const band = eventsOn && bandOn && day && troubles.data ? { account: account.id, events: troubles.data.events, window: day } : null
  const strip = band ? <StatusBand {...band} stats={ledgerOn ? stats.data : undefined} size="detail" /> : null
  const stripName = (
    <BandKey counted={ledgerOn && stats.data !== undefined} clipped={false}>
      <button type="button" className="peek term">
        <span className="term__line">{t('detail.state')}</span>
      </button>
    </BandKey>
  )
  const ledgerOffText = hasLedger ? t('callsNoPermissionStats') : t('ledgerDisabledStats')
  return (
    <>
      {ledgerOn || eventsOn ? (
        <Panel
          className="vchart"
          title={t('detail.band')}
          sub={
            ledgerOn && total > 0 ? (
              <>
                <span>{t('chart.byOutcome')}</span>
                <OutcomeLegend buckets={buckets} />
              </>
            ) : undefined
          }
        >
          {since ? <p className="obars__note">{since}</p> : null}
          {ledgerOn ? <StaleNote query={stats} /> : null}
          {!ledgerOn ? (
            <>
              <EmptyLine>{ledgerOffText}</EmptyLine>
              {eventsOn && !troubles.data ? <DataState query={troubles} /> : null}
              {band ? (
                <BandAlone name={stripName} window={band.window}>
                  {strip}
                </BandAlone>
              ) : null}
            </>
          ) : cover?.kind === 'empty' ? (
            <EmptyLine>{t('d.emptyWindow')}</EmptyLine>
          ) : !stats.data ? (
            <DataState query={stats} />
          ) : total === 0 ? (
            <EmptyLine>{t('detail.noLoad')}</EmptyLine>
          ) : (
            <OutcomeBars
              buckets={buckets}
              window={stats.data.window}
              height={96}
              label={t(cover?.kind === 'clipped' ? 'table.loadSince' : 'table.load', { n: fmtInt(total, lang), from: since ? formatInstant(stats.data.window.from, lang) : '' })}
              note={own ? t('d.attemptsSum', { count: own.attempts, n: fmtInt(own.attempts, lang), failed: fmtInt(own.failed, lang) }) : null}
              track={strip ? { label: stripName, node: strip } : undefined}
            />
          )}
          {ledgerOn && eventsOn && bandOn && !band ? <DataState query={troubles} /> : null}
          {ledgerOn && band && total === 0 ? (
            <BandAlone name={stripName} window={band.window}>
              {strip}
            </BandAlone>
          ) : null}
          {eventsOn && bandOn ? <StaleNote query={troubles} /> : null}
          {eventsOn && bandOn && troubles.data ? <BandLimits answer={troubles.data} /> : null}
        </Panel>
      ) : null}
      <DiscoveryPanel account={account} storage={storage} />
      {ledgerOn ? (
        <Panel className="acct-uses" title={t('detail.projects')} sub={since ?? t('detail.projectsSub')} flush>
          {cover?.kind === 'empty' ? (
            <EmptyLine>{t('d.emptyWindow')}</EmptyLine>
          ) : !projects.data ? (
            <DataState query={stats.isError ? stats : projects} />
          ) : (
            <>
              <DataTable columns={cols} rows={listed.map((g, i) => ({ g, i }))} rowKey={({ g }) => g.key ?? 'none'} empty={t(cover?.kind === 'clipped' ? 'd.noProjectsSince' : 'detail.noProjects')} />
              {listed.length > 0 ? null : lists.length > 0 ? (
                <div className="acct-next">
                  <p className="acct-next__text">
                    <ListsNote lists={lists} />
                  </p>
                </div>
              ) : (
                <ListNextStep id={account.id} />
              )}
            </>
          )}
          <StaleNote query={projects} />
          {named.length > FIRST_PROJECTS && projects.data ? (
            <p className="acct-file__foot acct-file__foot--inset">
              <Trans t={t} i18nKey="d.projectsCap" components={{ w: <When t={Date.parse(projects.data.snapshot_at)} seconds inText /> }} />
            </p>
          ) : null}
        </Panel>
      ) : null}
    </>
  )
}

/** A maker can list hundreds of models: the first ones, then the rest on demand. */
const FIRST_MODELS = 40

function ModelTags({ models }: { models: readonly string[] }) {
  const { t } = useTranslation(NS)
  const [all, setAll] = useState(false)
  const more = models.length - FIRST_MODELS
  return (
    <ul className="acct-models">
      {(all ? models : models.slice(0, FIRST_MODELS)).map((m) => (
        <li key={m} className={['acct-model', monoClass(m)].filter(Boolean).join(' ')}>
          {m}
        </li>
      ))}
      {more > 0 ? (
        <li>
          <Button variant="tertiary" size="xs" aria-expanded={all} onClick={() => setAll(!all)}>
            {all ? t('d.fewerModels') : t('d.moreModels', { n: more })}
          </Button>
        </li>
      ) : null}
    </ul>
  )
}

function DiscoveryPanel({ account, storage }: { account: WireAccount; storage: 'file' | 'memory' | undefined }) {
  const { t } = useTranslation(NS)
  const { t: tw } = useTranslation(NS_DATA)
  const canManage = useHasPermission('accounts.manage')
  const [refresh, state, reset] = useWrite('refresh', refreshId, refreshFn)
  const check = useReadCheck()
  const view = discoveryView(account.discovery)
  const code = state.failure ? failureCode(state.failure) : null
  const result = state.result
  const errorWord = (e: string, status: number | null): string => t(`discoveryError.${e}`, { status: status ?? '' })
  return (
    <Panel
      title={t('d.discovery')}
      sub={
        view.kind === 'listed' ? (
          view.fetchedAt ? (
            <Trans t={t} i18nKey="d.discoveryGood" values={{ n: view.models.length }} components={{ w: <When t={Date.parse(view.fetchedAt)} inText /> }} />
          ) : (
            t('d.discoveryCount', { n: view.models.length })
          )
        ) : undefined
      }
      actions={
        view.kind === 'unsupported' || !canManage ? null : (
          <Button
            variant="secondary"
            size="xs"
            disabled={state.pending || check.phase === 'checking' || code === 'discovery_unavailable'}
            onClick={() => {
              check.drop()
              void refresh(account.id)
            }}
          >
            {state.pending ? t('d.refreshing') : t('d.refresh')}
          </Button>
        )
      }
    >
      {view.kind === 'unsupported' ? <EmptyLine>{t('d.discoveryNone')}</EmptyLine> : null}
      {view.kind === 'never' ? <EmptyLine>{t('d.discoveryNever')}</EmptyLine> : null}
      {view.kind === 'listed' ? <ModelTags models={view.models} /> : null}
      {view.kind === 'listed' && view.lastError ? <p className="acct-action__err">{t('d.discoveryLast', { why: errorWord(view.lastError, view.lastStatus) })}</p> : null}
      {view.kind === 'failed' ? <p className="acct-action__err">{t('d.discoveryLast', { why: errorWord(view.lastError, view.lastStatus) })}</p> : null}
      {view.kind !== 'unsupported' ? (
        <p className="acct-file__foot">
          <span>{account.auto_models ? t('d.discoveryAuto') : t('d.discoveryManual')}</span>
          {storage === 'memory' ? (
            <>
              <span className="sep"> · </span>
              <span>{t('d.storageMemory')}</span>
            </>
          ) : null}
        </p>
      ) : null}
      {code ? (
        <p className="acct-action__err">
          {code === 'discovery_unavailable' ? t('d.refreshUnavailable') : state.cls === 'U' ? t('action.unknown') : t(`discoveryRefresh.${code}`, { defaultValue: t('action.failed', { code }) })}
          {state.cls === 'U' ? (
            <>
              {check.phase === 'failed' ? ` ${tw('check.failed')}` : null}
              <Button variant="secondary" size="xs" disabled={check.phase === 'checking'} onClick={() => check.run([accountKey(account.id), ['accounts'], ['status']], reset)}>
                {t('action.check')}
              </Button>
            </>
          ) : null}
        </p>
      ) : null}
      {result?.result === 'failed' && result.discovery.last_error ? <p className="acct-action__err">{t('d.discoveryLast', { why: errorWord(result.discovery.last_error, result.discovery.last_error_status) })}</p> : null}
    </Panel>
  )
}

/** The calls that failed on the account. A narrow screen says a call in two cells: when, which and whose it was; then what went wrong over the model. */
function Failures({
  id,
  failures,
  stats,
  cover,
  ledgerOn,
  hasLedger,
}: {
  id: string
  failures: ReturnType<typeof useCallList>
  stats: ReturnType<typeof useCallsStats>
  cover: Cover | null
  ledgerOn: boolean
  hasLedger: boolean
}) {
  const { t, i18n } = useTranslation(NS)
  const narrow = useNarrow()
  const since = cover?.kind === 'clipped' ? t('d.since', { from: formatInstant(cover.from, i18n.language) }) : null
  type Row = NonNullable<typeof failures.data>['rows'][number]
  const time = (r: Row) => <When t={Date.parse(r.started_at)} seconds />
  const call = (r: Row) => <CallLink id={r.id} process={r.process_start} />
  const project = (r: Row) => <ProjectName project={r.project} search={{ period: '24h' }} />
  const model = (r: Row) => (r.model ? <span className={monoClass(r.model)}>{r.model}</span> : <Na />)
  const status = (r: Row) => { const f = failureOn(r, id); return f?.status ? <span className="mono">{f.status}</span> : null }
  const kind = (r: Row) => { const f = failureOn(r, id); return f?.word ? t(`category.${f.word}`) : <Na /> }
  const cols: Column<Row>[] = narrow
    ? [
        {
          key: 'time',
          header: t('detail.time'),
          primary: true,
          className: 'crow-cell',
          cell: (r) => (
            <span className="crow">
              {time(r)}
              <span className="crow__line">{call(r)}</span>
              <span className="crow__line">{project(r)}</span>
            </span>
          ),
        },
        {
          key: 'category',
          header: t('detail.category'),
          num: true,
          answer: true,
          className: 'crow-cell',
          cell: (r) => (
            <span className="crow">
              <span>
                {status(r)} {kind(r)}
              </span>
              <span className="crow__line">{model(r)}</span>
            </span>
          ),
        },
      ]
    : [
        { key: 'time', header: t('detail.time'), primary: true, cell: time },
        { key: 'call', header: t('detail.callId'), cell: call },
        { key: 'project', header: t('detail.project'), cell: project },
        { key: 'model', header: t('detail.model'), cell: model },
        { key: 'status', header: t('detail.status'), cell: (r) => status(r) ?? <Na /> },
        { key: 'category', header: t('detail.category'), answer: true, cell: kind },
      ]
  return (
    <Panel className="acct-fails" title={t('detail.failures')} sub={t('d.failuresNote')} flush>
      {!ledgerOn ? (
        <EmptyLine>{hasLedger ? t('callsNoPermissionFailures') : t('ledgerDisabledFailures')}</EmptyLine>
      ) : cover?.kind === 'empty' ? (
        <EmptyLine>{t('d.emptyWindow')}</EmptyLine>
      ) : !failures.data ? (
        <DataState query={failures.isPending && !stats.isError ? { isError: false, error: null } : stats.isError ? stats : failures} />
      ) : (
        <>
          {since ? <p className="acct-file__foot acct-file__foot--inset">{since}</p> : null}
          <StaleNote query={failures} />
          <DataTable columns={cols} rows={failures.data.rows} rowKey={(r) => `${r.id}-${r.process_start}`} empty={t('detail.noFailures')} />
          {failures.data.total > failures.data.rows.length ? <p className="acct-file__foot acct-file__foot--inset">{t('d.failuresCap', { total: fmtInt(failures.data.total, i18n.language), n: failures.data.rows.length })}</p> : null}
        </>
      )}
    </Panel>
  )
}

function ConfigTab({ detail, accountsDir, configQuery }: { detail: NonNullable<ReturnType<typeof useAccount>['data']>; accountsDir: string | undefined; configQuery: Query<unknown> }) {
  const { t } = useTranslation(NS)
  const status = detail.file_status
  const editable = fileEditable(status)
  const settings = settingsView(detail.file)
  const watch = watchdogOf(detail.file)
  const path = accountsDir === undefined ? undefined : `${accountsDir.replace(/\/$/, '')}/${detail.id}.json`
  const text = editable && detail.file ? JSON.stringify(shownFile(detail.file), null, 2) : null
  const defect = settings.kind === 'none' ? t('d.settingsNone') : settings.kind === 'empty' ? t('d.settingsEmpty') : settings.kind === 'bad' ? t('d.settingsBad') : null
  return (
    <Panel title={t('detail.file')} sub={path ? <span className="mono">{path}</span> : undefined} actions={text === null ? undefined : <CopyButton text={text} label={t('d.copyFile')} showLabel />}>
      {path ? <StaleNote query={configQuery} /> : configQuery.isError ? <DataState query={configQuery} /> : null}
      <p className="acct-file__status">
        <span>{t(`d.fileStatus.${status}`)}</span>
        {status === 'missing' ? (
          <AppLinkTo link={plainLink('/accounts/new')} className="link">
            {t('d.readd')}
          </AppLinkTo>
        ) : null}
      </p>
      {text === null ? null : (
        <>
          <pre className="acct-file mono">{text}</pre>
          <h3 className="acct-watch__title">{t('d.advanced')}</h3>
          <dl className="acct-watch">
            {defect ? (
              <div>
                <dt>
                  <span className="mono">settings</span>
                </dt>
                <dd>{defect}</dd>
              </div>
            ) : null}
            {watch.map((w) => (
              <div key={w.key}>
                <dt>{t(w.key === 'first_event_wait' ? 'd.firstEvent' : 'd.eventGap')}</dt>
                <dd className="tnum">{w.seconds === null ? t('d.unset') : t('d.seconds', { n: w.seconds })}</dd>
              </div>
            ))}
          </dl>
          <p className="acct-file__foot">{t('detail.fileFoot')}</p>
        </>
      )}
    </Panel>
  )
}
