import { useSearch } from '@tanstack/react-router'
import { Plus, Search } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DataTable, rowLinkOf, type Column } from '../../components/blocks/DataTable'
import { FilterBar } from '../../components/blocks/FilterBar'
import { useRewriteSearch } from '../../components/blocks/PageTabs'
import { ProjectName } from '../../components/data/names'
import { Badge, Chip } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { Input } from '../../components/ui/field'
import { Na } from '../../components/ui/page'
import { useTeamProjects, type TeamProject } from '../../data'
import { fmtInt } from '../../lib/format'
import { teamLink } from '../../lib/links'
import { useNarrow } from '../../lib/narrow'
import { useHasPermission } from '../../runtime'
import { deadlineWord } from './bits'
import { NS } from './i18n'
import { ProjectSheet } from './ProjectSheet'
import { useSaved } from './saved'

const nameOf = (p: TeamProject): string => p.name

/** 存储项目: every project with its settings; a row opens it beside the list, one of the configuration file to read only. */
export function ProjectsTab() {
  const { t, i18n } = useTranslation(NS)
  const search = useSearch({ from: '/team' })
  const rewrite = useRewriteSearch()
  const narrow = useNarrow()
  const manage = useHasPermission('projects.manage')
  const query = useTeamProjects()
  const [projects, put] = useSaved(query.data?.projects, query.dataUpdatedAt, nameOf)
  const [q, setQ] = useState('')
  const [origin, setOrigin] = useState<string | undefined>()
  const [creating, setCreating] = useState(false)
  const button = useRef<HTMLButtonElement>(null)

  if (projects === undefined) return <DataState query={query} framed />
  const needle = q.trim().toLowerCase()
  const rows = projects.filter((p) => p.name.toLowerCase().includes(needle) && (origin === undefined || p.origin === origin))
  const open = creating || search.project === undefined ? undefined : projects.find((p) => p.name === search.project)
  const show = (name: string | undefined) => rewrite((prev) => ({ ...prev, tab: 'projects', project: name }))

  const name: Column<TeamProject> = {
    key: 'name',
    header: t('projects.col.name'),
    primary: true,
    cell: (p) => (
      <span className="team-name">
        <ProjectName project={p.name} link={false} />
        {p.is_personal ? <Badge tone="gray">{t('origin.personal')}</Badge> : null}
      </span>
    ),
  }
  const from: Column<TeamProject> = { key: 'origin', header: t('projects.col.origin'), cell: (p) => <Chip title={t(`origin.${p.origin}`)}>{p.origin}</Chip> }
  const members: Column<TeamProject> = { key: 'members', header: t('projects.col.members'), num: true, cell: (p) => (p.is_personal ? t('projects.owner') : fmtInt(p.members.length, i18n.language)) }
  const columns: Column<TeamProject>[] = narrow
    ? [name, from, members]
    : [
        name,
        from,
        { key: 'policy', header: t('projects.col.policy'), cell: (p) => (p.policy === null ? <Na /> : <span className="mono">{p.policy}</span>) },
        { key: 'deadline', header: t('projects.col.deadline'), num: true, cell: (p) => (p.deadline === null ? <Na /> : deadlineWord(p.deadline, t)) },
        { key: 'max', header: t('projects.col.max'), num: true, cell: (p) => (p.max_concurrency === null ? <Na /> : p.max_concurrency === 0 ? t('projects.unlimited') : fmtInt(p.max_concurrency, i18n.language)) },
        {
          key: 'models',
          header: t('projects.col.models'),
          className: 'team-models',
          cell: (p) =>
            p.models === null ? (
              t('projects.all')
            ) : (
              <span className="team-models__cell" title={p.models.join(', ')}>
                <span className="mono">{p.models[0]}</span>
                {p.models.length > 1 ? <span className="team-more">{t('projects.more', { n: p.models.length })}</span> : null}
              </span>
            ),
        },
        members,
      ]
  return (
    <>
      <div className="team-bar-top">
        <Input className="team-search" type="search" prefix={<Search size={14} strokeWidth={2} aria-hidden="true" />} value={q} placeholder={t('projects.search')} aria-label={t('projects.search')} onChange={(e) => setQ(e.target.value)} />
        <FilterBar filters={[{ key: 'origin', label: t('projects.col.origin'), value: origin, options: (['store', 'config'] as const).map((value) => ({ value, label: t(`origin.${value}`) })) }]} onChange={(_, value) => setOrigin(value)} />
        {manage ? (
          <div className="team-new">
            <Button ref={button} variant={open || creating ? 'secondary' : 'primary'} size="sm" onClick={() => setCreating(true)}>
              <Plus size={14} strokeWidth={2} aria-hidden="true" />
              {t('projects.new')}
            </Button>
          </div>
        ) : null}
      </div>
      <StaleNote query={query} />
      {search.project !== undefined && !creating && open === undefined ? <p className="team-quiet">{t('projects.gone', { name: search.project })}</p> : null}
      <DataTable columns={columns} rows={rows} rowKey={nameOf} rowId={nameOf} resetScroll={false} rowLink={(p) => teamLink('projects', { project: p.name })} rowClass={(p) => (p.name === open?.name ? 'is-selected' : undefined)} empty={t('projects.none')} label={t('projects.label')} />
      {creating || open ? (
        <ProjectSheet
          key={creating ? '+' : `=${open?.name}`}
          project={creating ? null : (open ?? null)}
          taken={projects.map((p) => p.name)}
          manage={manage}
          onClose={() => (creating ? setCreating(false) : show(undefined))}
          onSaved={(p) => {
            put(p.name, p)
            if (!creating) return
            setCreating(false)
            show(p.name)
          }}
          onDeleted={(gone) => {
            put(gone, null)
            show(undefined)
          }}
          // The sheet closes with the props it was last drawn with, so the row is still known; a deleted project has none.
          returnFocus={() => (open ? rowLinkOf(open.name) : null) ?? button.current}
        />
      ) : null}
    </>
  )
}
