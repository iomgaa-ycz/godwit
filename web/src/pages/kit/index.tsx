import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AttentionCard, accountRows } from '../../components/blocks/AttentionCard'
import { CallsTable } from '../../components/blocks/CallsTable'
import { DataTable, Pager, type Column } from '../../components/blocks/DataTable'
import { LossGroupList } from '../../components/blocks/LossGroupList'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { DataState } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { FilterBar, type FilterDef } from '../../components/blocks/FilterBar'
import { ListHeader, StatusCounts } from '../../components/blocks/ListHeader'
import { PageTabs } from '../../components/blocks/PageTabs'
import { SummaryRow } from '../../components/blocks/SummaryRow'
import { VolumeChart } from '../../components/blocks/VolumeChart'
import { AccountActionButton } from '../../components/data/AccountAction'
import { TrendSpark } from '../../components/data/charts'
import { VendorIcon } from '../../components/data/marks'
import { AccountName, ProjectName } from '../../components/data/names'
import { MeterCell } from '../../components/data/QuotaMeter'
import { QuotaPeek } from '../../components/data/QuotaPeek'
import { StateLabel } from '../../components/data/StateLabel'
import { Panel } from '../../components/ui/panel'
import { PeriodSwitch } from '../../components/ui/period'
import { fmtInt, fmtShare } from '../../lib/format'
import { accountEditLink, callsLink, plainLink, projectLink } from '../../lib/links'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { NS } from './i18n'
import { presetMap } from '../../data/views/accounts'
import { projectRows, type ProjectRow } from '../../data/views/home'
import { fillBuckets } from '../../data/views/stats'
import { SlotOutlet } from '../../runtime'
import { useAccount, useAccounts, useCallsPage, useCallsStats, usePresets, type WireAccount } from '../../data'

const OUTCOMES = ['first_try', 'recovered', 'undetermined', 'not_recovered'] as const

export default function KitPage() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const [result, setResult] = useState<string | undefined>()
  const [tab, setTab] = useState<'overview' | 'failures' | 'config'>('overview')
  const accountsQuery = useAccounts()
  const presetsQuery = usePresets()
  const page = useCallsPage({ ...(result ? { result } : {}), period: '24h' })
  const projectsQuery = useCallsStats({ dimension: 'project', period: '7d' })
  const accountId = accountsQuery.data?.accounts[0]?.id ?? ''
  const acctQuery = useAccount(accountId)
  const presets = useMemo(() => presetMap(presetsQuery.data?.presets), [presetsQuery.data])
  const rows = useMemo(() => (projectsQuery.data ? projectRows(projectsQuery.data, []) : []), [projectsQuery.data])

  if (!accountsQuery.data) return <DataState query={accountsQuery} />
  if (!page.list.data || !page.tiles.data) return <DataState query={page.list.data ? page.tiles : page.list} />
  if (!projectsQuery.data) return <DataState query={projectsQuery} />
  const accounts = accountsQuery.data.accounts
  const calls = page.list.data
  const tiles = page.tiles.data.total
  const chart = page.chart.data

  const defs: FilterDef[] = [
    { key: 'result', label: t('result'), value: result, options: OUTCOMES.map((r) => ({ value: r, label: t(`result.${r}`) })) },
    { key: 'period', label: t('period.label'), value: '24h', required: true, options: [{ value: '24h', label: t('period.24h') }, { value: '7d', label: t('period.7d') }] },
  ]
  const projCols: Column<ProjectRow>[] = [
    { key: 'name', header: t('project'), primary: true, cell: (r) => <ProjectName project={r.name} link={false} /> },
    { key: 'calls', header: t('calls'), num: true, cell: (r) => fmtInt(r.calls, lang) },
    { key: 'unsaved', header: t('result.not_recovered'), num: true, cell: (r) => (r.segments.not_recovered ? <span className="tone-bad">{fmtInt(r.segments.not_recovered, lang)} · {fmtShare(r.segments.not_recovered / r.calls)}</span> : <span className="muted">0</span>) },
    { key: 'trend', header: t('trend'), cell: (r) => <TrendSpark buckets={r.buckets} title={t('trend')} label={`${r.name ?? ''} ${t('trend')}`} /> },
  ]
  const a: WireAccount | undefined = accounts.find((r) => r.id === acctQuery.data?.id)
  const metered = accounts.find((r) => r.quota !== null && r.quota.windows.length > 0)
  return (
    <div className="page kit">
      <h2 className="section-title">ListHeader · StatusCounts · FilterBar · VolumeChart · DataTable · Pager</h2>
      <ListHeader
        title={t('nav.calls')}
        actions={<PeriodSwitch />}
        counts={
          <StatusCounts
            label={t('result')}
            value={result ?? 'all'}
            onChange={(v) => setResult(v === 'all' ? undefined : v)}
            items={[
              { value: 'all', label: t('result.all'), count: tiles.calls },
              ...OUTCOMES.map((v) => ({ value: v, label: t(`result.${v}`), count: tiles.segments[v], ...(v === 'not_recovered' ? { tone: 'bad' as const } : {}) })),
            ]}
          />
        }
      />
      <FilterBar filters={defs} onChange={(k, v) => k === 'result' && setResult(v)} onClear={() => setResult(undefined)} />
      {chart ? <VolumeChart id="kit" title={t('volume')} buckets={fillBuckets(chart.window, chart.bucket_ms, chart.buckets)} window={chart.window} empty={t('noCalls')} /> : null}
      <Panel flush>
        <CallsTable rows={calls.rows.slice(0, 8)} empty={t('noCalls')} />
        <Pager page={1} pages={Math.max(1, Math.ceil(calls.total / calls.limit))} total={calls.total} pageSize={calls.limit} linkOf={(p) => plainLink('/calls', { page: p })} />
      </Panel>

      <h2 className="section-title">AttentionCard · EmptyLine · project table</h2>
      <AttentionCard rows={accountRows(accounts, presets)} />
      <EmptyLine>{t('emptyExample')}</EmptyLine>
      <Panel flush>
        <DataTable columns={projCols} rows={rows} rowKey={(r) => r.name ?? 'none'} rowLink={(r) => projectLink(r.name)} />
      </Panel>
      <Panel title={t('losses')} flush>
        <LossGroupList groups={page.groups.data?.groups ?? []} empty={t('emptyExample')} linkOf={(g) => (g.key === null ? null : callsLink({ result: 'not_recovered', code: g.key }))} />
      </Panel>

      <h2 className="section-title">DetailHeader · SummaryRow · PageTabs</h2>
      {a ? (
        <>
          <DetailHeader
            crumbs={[{ label: t('nav.accounts'), link: plainLink('/accounts') }, { label: a.id, mono: true }]}
            title={a.id}
            state={<StateLabel state={a.state} />}
            actions={
              <>
                {a.state === 'cooling' ? <AccountActionButton account={a} entry={{ ops: 'clear_cooldown' }} /> : null}
                <AppLinkTo link={accountEditLink(a.id)} className={buttonClass('secondary', 'sm')}>
                  {t('action.edit')}
                </AppLinkTo>
              </>
            }
          />
          <PageTabs
            label={t('tabs')}
            value={tab}
            onChange={setTab}
            items={[
              { value: 'overview', label: t('overview') },
              { value: 'failures', label: t('failures'), count: 0 },
              { value: 'config', label: t('config') },
            ]}
          />
        </>
      ) : null}
      <SummaryRow
        size="num"
        items={[
          { label: t('calls'), value: fmtInt(tiles.calls, lang), link: callsLink({}) },
          { label: t('result.not_recovered'), value: fmtInt(tiles.segments.not_recovered, lang), link: callsLink({ result: 'not_recovered' }), tone: 'bad' },
          { label: t('term.absorbed.name'), term: 'absorbed', value: fmtInt(tiles.segments.recovered, lang), link: callsLink({ result: 'recovered' }) },
        ]}
      />

      <h2 className="section-title">StateLabel · MeterCell · VendorIcon</h2>
      <Panel title={t('states')}>
        <div className="kit-row">
          {(['normal', 'quota_tight', 'low_balance', 'cooling', 'half_open', 'breaker_open', 'quota_exhausted', 'locked'] as const).map((s) => (
            <StateLabel key={s} state={s} />
          ))}
        </div>
        <div className="kit-grid">
          {accounts.map((r) => (
            <div key={r.id} className="kit-acct">
              <VendorIcon preset={r.preset} />
              <AccountName id={r.id} />
              <MeterCell account={r} />
            </div>
          ))}
        </div>
      </Panel>

      <h2 className="section-title">SpendPeek · QuotaPeek · BudgetPeek</h2>
      <Panel title={t('figures')}>
        <div className="kit-row">
          <SlotOutlet name="kit:figures" props={{ stats: page.tiles.data }} />
          {metered?.quota ? <QuotaPeek windows={metered.quota.windows}>{t('quota')}</QuotaPeek> : null}
        </div>
      </Panel>
    </div>
  )
}
