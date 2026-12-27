import { useTranslation } from 'react-i18next'
import type { ReactNode } from 'react'
import { fmtWaitParts } from '../../lib/format'
import { callLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useMedium, useNarrow } from '../../lib/narrow'
import type { CallRow } from '../../data'
import { ProjectName, When } from '../data/names'
import { OutcomeWord } from '../data/Outcome'
import { ProcessTags } from '../data/Process'
import { UsagePair } from '../data/Usage'
import { Na } from '../ui/page'
import { DataTable, type Column } from './DataTable'

/**
 * The calls as rows: time, project, model, outcome, process, duration, usage.
 * A call still running shows how long it has run. A row opens the call by its
 * identity. A mixed list shades the rows that were not recovered or ended in
 * an internal error; a list already filtered down to them (`flat`) shades
 * none, and the outcome word still says it. A medium screen has the project
 * under the model and the process under the outcome. A narrow one says the same
 * in two cells: when, how it ended, the model, the project and what the gateway
 * did for it; then the usage over the duration.
 */
export function CallsTable({ rows, empty, hideProject = false, flat = false, label }: { rows: readonly CallRow[]; empty: ReactNode; hideProject?: boolean; flat?: boolean; label?: string }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const narrow = useNarrow()
  const medium = useMedium()
  const lasted = (c: CallRow) => (c.ended_at === null ? t('process.soFar', { dur: fmtWaitParts(c.duration_ms, lang) }) : fmtWaitParts(c.duration_ms, lang))
  const model = (c: CallRow) => (c.model ? <span className={monoClass(c.model)}>{c.model}</span> : <Na />)
  const wide: Column<CallRow>[] = [
    { key: 'time', header: t('col.time'), primary: true, width: 144, cell: (c) => <When t={Date.parse(c.started_at)} seconds /> },
    ...(hideProject ? [] : [{ key: 'project', header: t('col.project'), cell: (c: CallRow) => <ProjectName project={c.project} /> }]),
    { key: 'model', header: t('col.model'), cell: model },
    { key: 'outcome', header: t('col.outcome'), answer: true, width: 240, cell: (c) => <OutcomeWord call={c} /> },
    { key: 'process', header: t('col.process'), width: 152, cell: (c) => <ProcessTags call={c} none={<Na label={t('process.none')} />} /> },
    { key: 'duration', header: t('col.duration'), num: true, width: 104, cell: lasted },
    { key: 'usage', header: t('col.usagePair'), num: true, width: 176, cell: (c) => <UsagePair usage={c.usage} /> },
  ]
  const folded: Column<CallRow>[] = [
    { key: 'time', header: t('col.time'), primary: true, className: 'crow-cell', cell: (c) => <When t={Date.parse(c.started_at)} seconds /> },
    {
      key: 'model',
      header: hideProject ? t('col.model') : `${t('col.model')} · ${t('col.project')}`,
      className: 'crow-cell',
      cell: (c) => (
        <span className="crow">
          {model(c)}
          {hideProject ? null : (
            <span className="crow__line">
              <ProjectName project={c.project} />
            </span>
          )}
        </span>
      ),
    },
    {
      key: 'outcome',
      header: `${t('col.outcome')} · ${t('col.process')}`,
      answer: true,
      className: 'crow-cell',
      cell: (c) => (
        <span className="crow">
          <OutcomeWord call={c} />
        </span>
      ),
      under: (c) => <ProcessTags call={c} />,
    },
    { key: 'duration', header: t('col.duration'), num: true, cell: lasted },
    { key: 'usage', header: t('col.usagePair'), num: true, className: 'crow-cell', cell: (c) => <UsagePair usage={c.usage} /> },
  ]
  const two: Column<CallRow>[] = [
    {
      key: 'call',
      header: t('col.time'),
      primary: true,
      className: 'crow-cell',
      under: (c) => <ProcessTags call={c} />,
      cell: (c) => (
        <span className="crow">
          <span className="crow__head">
            <When t={Date.parse(c.started_at)} seconds />
            <OutcomeWord call={c} />
          </span>
          {c.model ? <span className="crow__line">{model(c)}</span> : null}
          {hideProject ? null : (
            <span className="crow__line">
              <ProjectName project={c.project} link={false} />
            </span>
          )}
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
          <UsagePair usage={c.usage} />
          <span className="crow__line">{lasted(c)}</span>
        </span>
      ),
    },
  ]
  return (
    <DataTable
      label={label}
      columns={narrow ? two : medium ? folded : wide}
      rows={rows as CallRow[]}
      rowKey={(c) => `${c.id}@${c.process_start}`}
      rowLink={(c) => callLink(c.id, c.process_start)}
      rowClass={(c) => (!flat && (c.segment === 'not_recovered' || c.outcome === 'internal_error') ? 'is-alert' : undefined)}
      empty={empty}
    />
  )
}
