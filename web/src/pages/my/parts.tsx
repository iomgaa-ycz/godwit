import { ChevronDown } from 'lucide-react'
import { useNavigate } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DataTable, type Column } from '../../components/blocks/DataTable'
import { VolumeChart } from '../../components/blocks/VolumeChart'
import { ProjectName, When } from '../../components/data/names'
import { OutcomeWord } from '../../components/data/Outcome'
import { ProcessTags } from '../../components/data/Process'
import { UsagePair } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { Badge, Chip } from '../../components/ui/badge'
import { Hint } from '../../components/ui/hint'
import { Menu, MenuContent, MenuItem, MenuLabel, MenuTrigger } from '../../components/ui/menu'
import { Na } from '../../components/ui/page'
import { Panel } from '../../components/ui/panel'
import type { MyCallRow, MyCallsStatsAnswer, MyProject } from '../../data'
import { REST_OUTCOMES } from '../../data/views/calls'
import { formatInstant } from '../../data/views/settings'
import { deliveryOf, fillBuckets, subtractRefusedBuckets } from '../../data/views/stats'
import { fmtInt, fmtShare, fmtWaitParts } from '../../lib/format'
import { myCallLink, myCallsLink, type Search } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useMedium, useNarrow } from '../../lib/narrow'
import type { useMyCallsPage } from './data'
import { NS } from './i18n'

type Counts = Pick<MyCallsStatsAnswer['total'], 'calls' | 'segments' | 'outcomes'>

function searchValues(raw: Search): Record<string, string | number | boolean> {
  const out: Record<string, string | number | boolean> = {}
  for (const [k, v] of Object.entries(raw)) {
    if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') out[k] = v
  }
  return out
}

const LOOKS = {
  first_try: 'delivery__seg--first',
  recovered: 'delivery__seg--recovered',
  not_recovered: 'pat-lost-dots',
  other: 'pat-other-stripe',
  undetermined: 'pat-undetermined-stripe',
} as const

/** How the user's own calls ended: the share delivered of those the gateway took on, and the five results, refused calls left out of both. */
export function Delivery({ metrics, scope = {} }: { metrics: Counts | null; scope?: Search }) {
  const { t, i18n } = useTranslation(NS)
  const navigate = useNavigate()
  const goCalls = (search: Search) => void navigate({ to: '/my/calls', search: searchValues(search) })
  const lang = i18n.language
  const d = metrics ? deliveryOf(metrics) : null
  const accepted = d?.accepted ?? 0
  const others = REST_OUTCOMES.map((o) => ({ value: o, count: metrics?.outcomes[o] ?? 0 })).filter((o) => o.count > 0)
  const rows = [
    { key: 'first_try', n: d?.firstTry ?? null, always: true },
    { key: 'recovered', n: d?.recovered ?? null, always: true },
    { key: 'not_recovered', n: d?.notRecovered ?? null, always: true },
    { key: 'other', n: d?.other ?? null, always: false },
    { key: 'undetermined', n: d?.undetermined ?? null, always: false },
  ] as const
  const body = (key: (typeof rows)[number]['key'], n: number | null) => {
    const bad = key === 'not_recovered' && n !== null && n > 0
    return (
      <>
        <span className={`delivery__swatch ${LOOKS[key]}`} aria-hidden="true" />
        <span className={bad ? 'delivery__name tone-bad' : 'delivery__name'}>
          {key === 'undetermined' ? <Hint text={t('hint.undetermined')}>{t('result.undetermined')}</Hint> : t(`result.${key}`)}
          {key === 'other' && others.length > 0 ? <ChevronDown size={13} strokeWidth={2} className="delivery__chev" aria-hidden="true" /> : null}
        </span>
        <span className={bad ? 'delivery__count tnum tone-bad emph' : 'delivery__count tnum'}>{n === null ? <Na /> : fmtInt(n, lang)}</span>
      </>
    )
  }
  return (
    <div className="delivery">
      <div className="delivery__head">
        <span className="delivery__label">
          {t('editorial.deliveryRate')}
          {accepted > 0 ? (
            <Hint text={t('editorial.deliveryNote', { n: fmtInt(accepted, lang) })}>
              <span className="delivery__note tnum">({fmtInt(accepted, lang)})</span>
            </Hint>
          ) : null}
        </span>
        <div className="delivery__rate display-40">{d === null || d.rate === null ? <Na /> : fmtShare(d.rate)}</div>
      </div>
      <div className="delivery__bar" aria-hidden="true">
        {accepted > 0 ? (
          rows.map(({ key, n }) => (n ? <span key={key} className={`delivery__seg ${LOOKS[key]}`} style={{ width: `${(n / accepted) * 100}%` }} /> : null))
        ) : (
          <span className="delivery__seg delivery__seg--empty" style={{ width: '100%' }} />
        )}
      </div>
      <ul className="delivery__list">
        {rows
          .filter((r) => r.always || (r.n ?? 0) > 0)
          .map(({ key, n }) => (
            <li key={key} className="delivery__row">
              {key !== 'other' ? (
                <AppLinkTo link={myCallsLink({ ...scope, result: key })} className="delivery__row-link">
                  {body(key, n)}
                </AppLinkTo>
              ) : others.length > 0 ? (
                <Menu>
                  <MenuTrigger asChild>
                    <button type="button" className="delivery__row-link delivery__row-btn">
                      {body(key, n)}
                    </button>
                  </MenuTrigger>
                  <MenuContent align="end">
                    <MenuLabel>{t('result.otherAcceptedHint')}</MenuLabel>
                    {others.map((o) => (
                      <MenuItem key={o.value} onSelect={() => goCalls(myCallsLink({ ...scope, outcome: o.value }).search)}>
                        <span>{t(`end.${o.value}`)}</span>
                        <span className="menu__n tnum">{fmtInt(o.count, lang)}</span>
                      </MenuItem>
                    ))}
                  </MenuContent>
                </Menu>
              ) : (
                <div className="delivery__row-link">{body(key, n)}</div>
              )}
            </li>
          ))}
      </ul>
    </div>
  )
}

/** An account the call names; a dash for one the user may no longer use. */
export function Account({ id }: { id: string | null }) {
  return id === null ? <Na /> : <span className={['my-account', monoClass(id)].filter(Boolean).join(' ')}>{id}</span>
}

export function Model({ name }: { name: string | null }) {
  return name === null ? <Na /> : <span className={monoClass(name)}>{name}</span>
}

const processOf = ({ attempts, switches, queued_ms, waited_ms }: MyCallRow) => ({ attempts, switches, queued_ms, waited_ms })

export function useLasted(): (c: Pick<MyCallRow, 'ended_at' | 'duration_ms'>) => string {
  const { t, i18n } = useTranslation()
  return (c) => {
    const dur = fmtWaitParts(c.duration_ms, i18n.language)
    return c.ended_at === null ? t('process.soFar', { dur }) : dur
  }
}

/** The user's own calls as rows, seven columns on a wide screen, folded to five and to two on narrower ones. A row opens the call. */
export function OwnCallsTable({ rows, empty, label, flat = false, hideProject = false }: { rows: readonly MyCallRow[]; empty: ReactNode; label: string; flat?: boolean; hideProject?: boolean }) {
  const { t } = useTranslation(NS)
  const narrow = useNarrow()
  const medium = useMedium()
  const lasted = useLasted()
  const when = (c: MyCallRow) => <When t={Date.parse(c.started_at)} seconds />
  const project = (c: MyCallRow) => <ProjectName project={c.project} link={false} />
  const outcome = (c: MyCallRow) => <OutcomeWord call={c} />
  const tags = (c: MyCallRow) => <ProcessTags call={processOf(c)} />
  const usage = (c: MyCallRow) => <UsagePair usage={c.usage} />
  const wide: Column<MyCallRow>[] = [
    { key: 'time', header: t('col.time'), primary: true, width: 144, cell: when },
    ...(hideProject ? [] : [{ key: 'project', header: t('col.project'), cell: project }]),
    { key: 'model', header: t('col.model'), cell: (c) => <Model name={c.model} /> },
    { key: 'account', header: t('calls.account'), cell: (c) => <Account id={c.account} /> },
    { key: 'outcome', header: t('col.outcome'), answer: true, width: 240, className: 'crow-cell', cell: (c) => <span className="crow">{outcome(c)}</span>, under: tags },
    { key: 'duration', header: t('col.duration'), num: true, width: 104, cell: lasted },
    { key: 'usage', header: t('col.usagePair'), num: true, width: 176, cell: usage },
  ]
  const folded: Column<MyCallRow>[] = [
    { key: 'time', header: t('col.time'), primary: true, className: 'crow-cell', cell: when },
    {
      key: 'model',
      header: hideProject ? t('col.model') : `${t('col.model')} · ${t('col.project')}`,
      className: 'crow-cell',
      cell: (c) => (
        <span className="crow">
          <Model name={c.model} />
          {hideProject ? null : <span className="crow__line">{project(c)}</span>}
        </span>
      ),
    },
    {
      key: 'outcome',
      header: `${t('col.outcome')} · ${t('calls.account')}`,
      answer: true,
      className: 'crow-cell',
      cell: (c) => (
        <span className="crow">
          {outcome(c)}
          <span className="crow__line">
            <Account id={c.account} />
          </span>
        </span>
      ),
      under: tags,
    },
    { key: 'duration', header: t('col.duration'), num: true, cell: lasted },
    { key: 'usage', header: t('col.usagePair'), num: true, className: 'crow-cell', cell: usage },
  ]
  const two: Column<MyCallRow>[] = [
    {
      key: 'call',
      header: t('col.time'),
      primary: true,
      className: 'crow-cell',
      under: tags,
      cell: (c) => (
        <span className="crow">
          <span className="crow__head">
            {when(c)}
            {outcome(c)}
          </span>
          <span className="crow__line">
            <Model name={c.model} />
          </span>
          {hideProject ? null : <span className="crow__line">{project(c)}</span>}
          <span className="crow__line">
            <Account id={c.account} />
          </span>
        </span>
      ),
    },
    {
      key: 'usage',
      header: t('col.usagePair'),
      num: true,
      className: 'crow-cell',
      cell: (c) => (
        <span className="crow">
          {usage(c)}
          <span className="crow__line">{lasted(c)}</span>
        </span>
      ),
    },
  ]
  return (
    <DataTable
      label={label}
      columns={narrow ? two : medium ? folded : wide}
      rows={rows as MyCallRow[]}
      rowKey={(c) => `${c.id}@${c.process_start}`}
      rowLink={(c) => myCallLink(c.id, c.process_start)}
      rowClass={(c) => (!flat && (c.segment === 'not_recovered' || c.outcome === 'internal_error') ? 'is-alert' : undefined)}
      empty={empty}
    />
  )
}

/** The head of an open block: its title, and what stands at its end. */
export function BlockHead({ title, children }: { title: ReactNode; children?: ReactNode }) {
  return (
    <div className="my-head">
      <h2 className="my-head__title">{title}</h2>
      {children}
    </div>
  )
}

/** Where a project is written down; a personal one says that instead, for nobody else has it. */
export function ProjectOrigin({ project }: { project: Pick<MyProject, 'is_personal' | 'origin'> }) {
  const { t } = useTranslation(NS)
  return project.is_personal ? <Badge>{t('origin.personal')}</Badge> : <Chip>{project.origin}</Chip>
}

type Page = ReturnType<typeof useMyCallsPage>

/** The volume of the calls a list shows, by how they ended. Refused calls are taken out, unless they are what the list is of. */
export function OwnVolume({ id, chart, refused, lane = true, refusedOnly = false, onSelect }: { id: string; chart: Page['chart']; refused: Page['refused']; lane?: boolean; refusedOnly?: boolean; onSelect?: (from: number, to: number) => void }) {
  const { t, i18n } = useTranslation(NS)
  const answer = chart.data
  if (answer === undefined) {
    return (
      <Panel title={t('calls.volume')}>
        <DataState query={chart} />
      </Panel>
    )
  }
  if (answer.total.calls === 0) return <StaleNote query={chart} />
  const out = refused.wanted ? refused.query.data : undefined
  const filled = fillBuckets(answer.window, answer.bucket_ms, answer.buckets)
  const buckets = out ? subtractRefusedBuckets(filled, out.buckets) : filled
  const note = [answer.window.clipped ? t('since', { from: formatInstant(answer.window.from, i18n.language) }) : null, out ? t('editorial.chartNoRefused') : null].filter(Boolean).join(' · ')
  return (
    <>
      <StaleNote query={chart} />
      {refused.wanted && refused.query.isError ? <DataState query={refused.query} /> : null}
      <VolumeChart
        id={id}
        title={t('calls.volume')}
        buckets={buckets}
        window={answer.window}
        lane={lane && !refusedOnly}
        refusedOnly={refusedOnly}
        exclRefused={out !== undefined}
        onSelect={onSelect}
        empty={t(out !== undefined && buckets.every((b) => b.calls === 0) ? 'calls.onlyRefused' : 'calls.noMatch')}
        note={note || undefined}
      />
    </>
  )
}
