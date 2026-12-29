import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { mayUseProject } from '../../components/keys'
import { Select } from '../../components/ui/field'
import { useTeamKeys, useTeamProjects, type TeamGroup, type TeamKey, type TeamProject, type TeamUser } from '../../data'
import { allOf, groupReach, isPersonalProject, keyReach, litRoutes, OPEN, projectReach, routesOf, userReach, type PoolAccount } from '../../data/views/rules'
import { modelBody, sourceBody, type GroupDraft } from './access'
import { NS } from './i18n'

const NO_KEYS: readonly TeamKey[] = []
const NO_PROJECTS: readonly TeamProject[] = []

const mayReport = (key: TeamKey, project: string): boolean => (key.bound_project === null ? key.projects.includes(project) || (key.no_project === 'personal' && isPersonalProject(project)) : key.bound_project === project)

/** `null` while the reader has not chosen: then the first there is. */
const chosen = (pick: string | null, offered: readonly string[]): string => (pick !== null && (pick === '' || offered.includes(pick)) ? pick : (offered[0] ?? ''))

/** Neighbours that are lit alike, as one stretch of the strip. */
function stretches(lit: readonly boolean[]): { from: number; n: number }[] {
  const out: { from: number; n: number }[] = []
  lit.forEach((on, i) => {
    const last = out.at(-1)
    if (!on) return
    if (last && last.from + last.n === i) last.n++
    else out.push({ from: i, n: 1 })
  })
  return out
}

/**
 * What each layer lets a member's call through to, over the same strip of
 * accounts under their models, and what all of them leave. The group as it is
 * ticked now stands in for the saved one.
 */
export function NarrowBars({ group, draft, groups, users, pool }: { group: TeamGroup; draft: GroupDraft; groups: readonly TeamGroup[]; users: readonly TeamUser[]; pool: readonly PoolAccount[] }) {
  const { t } = useTranslation(NS)
  const projects = useTeamProjects().data?.projects ?? NO_PROJECTS
  const keys = useTeamKeys().data?.keys ?? NO_KEYS
  const [memberPick, setMember] = useState<string | null>(null)
  const [projectPick, setProject] = useState<string | null>(null)
  const [keyPick, setKey] = useState<string | null>(null)

  const people = draft.members.flatMap((id) => users.find((u) => u.id === id) ?? [])
  const member = people.find((u) => u.id === chosen(memberPick, people.map((u) => u.id)))
  const offeredProjects = projects.filter((p) => (member ? mayUseProject(member, p) : !p.is_personal)).map((p) => p.name)
  const projectName = chosen(projectPick, offeredProjects)
  const project = projects.find((p) => p.name === projectName)
  const offeredKeys = keys.filter((k) => k.status === 'active' && member !== undefined && k.owner_id === member.id && (project === undefined || mayReport(k, project.name)))
  const key = offeredKeys.find((k) => k.id === chosen(keyPick, offeredKeys.map((k) => k.id)))

  const routes = useMemo(() => routesOf(pool), [pool])
  const now = { name: group.name, source_access: sourceBody(draft.sources), model_access: modelBody(draft.models), members: draft.members.map((user_id) => ({ user_id, username: '' })) }
  const parent = key?.parent_id ? keys.find((k) => k.id === key.parent_id) : undefined
  const layers = {
    project: project ? projectReach(project) : OPEN,
    group: member ? userReach(member, groups.map((g) => (g.name === group.name ? now : g))) : groupReach(now),
    key: key ? keyReach(...(parent ? [parent, key] : [key])) : OPEN,
  }
  const total = new Set(routes.map((r) => r.model)).size
  if (routes.length === 0) return <p className="team-quiet">{t('bars.none')}</p>
  const rows = [...Object.entries(layers), ['actual', allOf(...Object.values(layers))] as const].map(([layer, reach]) => ({ layer, ...litRoutes(routes, reach) }))
  const picks = [
    { of: 'member', value: member?.id ?? '', set: setMember, options: people.map((u) => ({ value: u.id, label: u.username })) },
    { of: 'project', value: projectName, set: setProject, options: offeredProjects.map((p) => ({ value: p, label: p })) },
    { of: 'key', value: key?.id ?? '', set: setKey, options: offeredKeys.map((k) => ({ value: k.id, label: k.name })) },
  ]
  return (
    <div className="team-bars">
      <div className="team-bars__picks">
        {picks.map((p) => (
          <label key={p.of} className="team-bars__pick">
            <span>{t(`bars.${p.of}`)}</span>
            <Select value={p.value} disabled={p.options.length === 0} onChange={(e) => p.set(e.target.value)}>
              <option value="">{t('bars.any')}</option>
              {p.options.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </Select>
          </label>
        ))}
      </div>
      <dl className="team-bars__rows">
        {rows.map((r) => (
          <div key={r.layer} className={r.layer === 'actual' ? 'team-bar team-bar--actual' : 'team-bar'} data-layer={r.layer}>
            <dt>{t(`bars.layer.${r.layer}`)}</dt>
            <dd>
              <span className="team-bar__strip" role="img" aria-label={t('bars.strip', { layer: t(`bars.layer.${r.layer}`), n: r.models, all: total, routes: r.lit.filter(Boolean).length, total: routes.length })}>
                {stretches(r.lit).map((s) => (
                  <span key={s.from} className="team-bar__lit" style={{ left: `${(s.from / routes.length) * 100}%`, width: `${(s.n / routes.length) * 100}%` }} />
                ))}
              </span>
              <span className="team-bar__n">{t('bars.count', { n: r.models, all: total })}</span>
            </dd>
          </div>
        ))}
      </dl>
    </div>
  )
}
