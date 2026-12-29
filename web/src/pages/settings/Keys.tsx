import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { CellError, DataState, StaleNote } from '../../components/blocks/DataState'
import { DataTable, type Column } from '../../components/blocks/DataTable'
import { Hint } from '../../components/ui/hint'
import { Note } from '../../components/ui/note'
import { Panel } from '../../components/ui/panel'
import { Peek } from '../../components/ui/peek'
import { fmtInt } from '../../lib/format'
import { monoClass } from '../../lib/mono'
import { useMedium, useNarrow } from '../../lib/narrow'
import { useCallsStats, useConfig } from '../../data'
import { formatInstant, keyListing, type KeyRow } from '../../data/views/settings'
import { useHasFeature, useHasPermission } from '../../runtime'
import { NS } from './i18n'
import { Projects, SectionHead, State } from './parts'

/** What a key that may name no project says, by what a call without one gets. */
const NO_PROJECT_WORDS: Record<NonNullable<KeyRow['noProject']>, string> = { allow: 'keys.noneAllow', reject: 'keys.noneReject', personal: 'keys.nonePersonal' }

/**
 * 调用方 key: the projects each key may name, its calls over the last 24
 * hours, and whether it may bring its own upstream key. The calls column is
 * its own block: when the ledger cannot answer, that column says so and the
 * rest of the table reads on. A medium screen has the upstream key under the
 * caller's; a narrow one has the projects there too.
 */
export function KeysSection() {
  const { t, i18n } = useTranslation(NS)
  const { t: tc } = useTranslation()
  const lang = i18n.language
  const narrow = useNarrow()
  const medium = useMedium()
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const ledgerOn = hasLedger && canReadCalls
  const config = useConfig()
  const stats = useCallsStats({ dimension: 'key_id', period: 'last:24h' }, { enabled: config.data?.keys_listed === true })
  const sub = ledgerOn ? t('keys.sub') : t('keys.subNoLedger')
  const head = (
    <>
      <SectionHead id="set-keys" title={t('nav.keys')} sub={sub} />
      <StaleNote query={config} />
    </>
  )
  if (!config.data) {
    return (
      <section className="set-sec" aria-labelledby="set-keys">
        {head}
        <DataState query={config} framed />
      </section>
    )
  }
  const listing = keyListing(config.data, stats.data)
  if (listing.kind === 'unlisted') {
    return (
      <section className="set-sec" aria-labelledby="set-keys">
        {head}
        <Note tone="warning">{t(`keys.unlisted.${listing.error}`)}</Note>
      </section>
    )
  }
  const gatewayByok = config.data.byok
  const callsCell = (r: KeyRow) => {
    if (stats.isError) return <CellError query={stats} />
    if (listing.cover?.kind === 'empty') return <span className="ink-2">{t('keys.noLedger')}</span>
    if (r.calls === null) return <span className="ink-2 late">{tc('data.loading')}</span>
    return <span className={r.calls > 0 ? 'ink-1' : 'ink-2'}>{fmtInt(r.calls, lang)}</span>
  }
  const id = (r: KeyRow) => <span className={monoClass(r.id)}>{r.id}</span>
  const projects = (r: KeyRow) =>
    r.projects.length > 0 ? (
      <Projects names={r.projects} />
    ) : (
      <span className="ink-1">{t((r.noProject && NO_PROJECT_WORDS[r.noProject]) ?? 'keys.none')}</span>
    )
  const byok = (r: KeyRow) => (
    <Peek content={t(r.byok.allowed ? 'keys.byokYesTip' : r.byok.blocked === 'gateway' ? 'keys.byokNoGateway' : 'keys.byokNoKey')}>
      <button type="button" className="peek">
        <State on={r.byok.allowed}>{t(r.byok.allowed ? 'keys.byokYes' : 'keys.byokNo')}</State>
      </button>
    </Peek>
  )
  const wide: Column<KeyRow>[] = [
    { key: 'key', header: t('keys.col.key'), primary: true, cell: id },
    { key: 'projects', header: t('keys.col.projects'), cell: projects },
    ...(ledgerOn ? [{ key: 'calls', header: t('keys.col.calls'), num: true, answer: true, width: 152, cell: callsCell } satisfies Column<KeyRow>] : []),
    { key: 'byok', header: <Hint text={gatewayByok ? t('keys.byokTip') : t('keys.byokOffTip')}>{t('keys.col.byok')}</Hint>, width: 176, className: 'set-key__byok', cell: byok },
  ]
  /** A line under the key ID: the head of its column, then what it says there. A name too long for the rest of the line goes below in one piece. */
  const line = (what: string, value: ReactNode) => (
    <span className="crow__line set-key__line">
      <span>{what}</span>
      {value}
    </span>
  )
  const folded: Column<KeyRow>[] = [
    {
      key: 'key',
      header: t('keys.col.key'),
      primary: true,
      className: 'crow-cell',
      cell: (r) => (
        <span className="crow">
          {id(r)}
          {!narrow ? null : r.projects.length > 0 ? line(t('keys.projectsLine'), projects(r)) : <span className="crow__line">{projects(r)}</span>}
          {line(t('keys.col.byok'), byok(r))}
        </span>
      ),
    },
    ...(narrow ? [] : [{ key: 'projects', header: t('keys.col.projects'), className: 'crow-cell', cell: projects }]),
    ...(ledgerOn ? [{ key: 'calls', header: t('keys.col.calls'), num: true, answer: true, className: 'crow-cell', cell: callsCell } satisfies Column<KeyRow>] : []),
  ]
  return (
    <section className="set-sec" aria-labelledby="set-keys">
      {head}
      {listing.complete ? null : <Note tone="warning">{t('keys.incomplete')}</Note>}
      {ledgerOn && listing.cover?.kind === 'clipped' ? <Note>{t('keys.since', { from: formatInstant(listing.cover.from, lang) })}</Note> : null}
      <Panel flush className="set-table">
        <DataTable columns={medium ? folded : wide} rows={listing.rows} rowKey={(r) => r.rowKey} empty={t('keys.empty')} label={t('keys.label')} />
      </Panel>
    </section>
  )
}
