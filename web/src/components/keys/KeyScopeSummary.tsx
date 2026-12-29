import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { WireAccount } from '../../data'
import { fmtWhole } from '../../lib/format'
import type { AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { AccountCapsules } from '../data/AccountCapsules'
import { ProjectName } from '../data/names'
import { AppLinkTo } from '../ui/app-link'
import { Chip } from '../ui/badge'
import { NS_KEYS } from './i18n'
import { accountsInScope, narrowingOf, type KeyItem, type Narrowing } from './scope'

/** The entries of a list: what the key has, then what the key above has and this one does not, struck through. */
function Entries({ of, entry, mono = true }: { of: Narrowing; entry: (v: string) => ReactNode; mono?: boolean }) {
  const { t } = useTranslation(NS_KEYS)
  const struck = (v: string, why: string) => (
    <li key={v}>
      <Chip mono={mono && monoClass(v) !== undefined} className="keyscope__left" title={why}>
        <s>{v}</s>
        <span className="sr-only">{why}</span>
      </Chip>
    </li>
  )
  return (
    <ul className="keyscope__entries">
      {(of.own ?? []).map((v) => (of.idle.includes(v) ? struck(v, t('scope.idle')) : <li key={v}>{entry(v)}</li>))}
      {of.left.map((v) => struck(v, t('scope.left')))}
    </ul>
  )
}

/**
 * What a key may do. With the key above it, each line stands beside that key's
 * and says what was left out; a line without a limit of its own takes the one
 * above. `accounts` is the pool where the reader may see it: the accounts both
 * keys allow and `ownerAccounts` holds are drawn by their state.
 */
export function KeyScopeSummary({ item, parent = null, accounts, ownerAccounts, projectLink }: { item: KeyItem; parent?: KeyItem | null; accounts?: readonly WireAccount[]; /** The IDs of the accounts the key's owner reaches. */ ownerAccounts?: ReadonlySet<string>; /** Where a project's name leads; without it the names are plain. */ projectLink?: (project: string) => AppLink }) {
  const { t } = useTranslation(NS_KEYS)
  const diff = narrowingOf(item, parent)
  const chip = (v: string) => <Chip mono={monoClass(v) !== undefined}>{v}</Chip>
  const project = (name: string) =>
    projectLink ? (
      <AppLinkTo link={projectLink(name)} className="id-link">
        <ProjectName project={name} link={false} />
      </AppLinkTo>
    ) : (
      <ProjectName project={name} link={false} />
    )
  const quiet = (words: string) => <span className="keyscope__quiet">{words}</span>
  const unlimited = quiet(t(item.parent_id === null ? 'scope.any' : 'scope.same'))
  const cut = (...of: Narrowing[]) => {
    const n = of.reduce((sum, d) => sum + d.left.length, 0)
    return n > 0 ? <span className="keyscope__cut">{t('scope.narrowed', { n })}</span> : null
  }
  const plain = (list: string[] | null, entry: (v: string) => ReactNode) => (list === null ? quiet(t('scope.any')) : list.length === 0 ? quiet(t('scope.nothing')) : <Entries of={{ own: list, above: null, left: [], idle: [] }} entry={entry} />)
  const mine = (of: Narrowing, entry: (v: string) => ReactNode, mono?: boolean) =>
    of.own === null ? (
      unlimited
    ) : (
      <>
        {of.own.length === 0 ? quiet(t('scope.nothing')) : null}
        <Entries of={of} entry={entry} mono={mono} />
      </>
    )
  const onNone = (k: KeyItem) => (k.no_project === null ? quiet(t('scope.bound')) : t(`form.onNone.${k.no_project}`))
  const ends = (k: KeyItem) => (k.expires_at === null ? quiet(t('form.life.never')) : <span className="tnum">{fmtWhole(k.expires_at)}</span>)
  const networks = (k: KeyItem) => (k.allowed_cidrs.length === 0 ? quiet(t('scope.anyAddress')) : <Entries of={{ own: k.allowed_cidrs, above: null, left: [], idle: [] }} entry={chip} />)
  const sources = (tags: ReactNode, ids: ReactNode) => (
    <>
      {tags}
      {ids}
    </>
  )
  const { source_tags: tags, accounts: ids } = diff
  const rows: { id: string; label: string; own: ReactNode; above: ReactNode; cut?: ReactNode }[] = [
    { id: 'projects', label: t('scope.projects'), own: mine(diff.projects, project, false), above: plain(diff.projects.above, project), cut: cut(diff.projects) },
    { id: 'noProject', label: t('scope.noProject'), own: onNone(item), above: parent ? onNone(parent) : null },
    { id: 'models', label: t('scope.models'), own: mine(diff.models, chip), above: plain(diff.models.above, chip), cut: cut(diff.models) },
    {
      id: 'sources',
      label: t('scope.sources'),
      own: tags.own === null ? unlimited : tags.own.length + (ids.own?.length ?? 0) === 0 ? mine(tags, chip) : sources(<Entries of={tags} entry={chip} />, <Entries of={ids} entry={(v) => <span className={monoClass(v)}>{v}</span>} />),
      above: tags.above === null ? plain(null, chip) : sources(plain(tags.above, chip), ids.above?.length ? plain(ids.above, (v) => <span className={monoClass(v)}>{v}</span>) : null),
      cut: cut(tags, ids),
    },
    { id: 'expires', label: t('scope.expires'), own: ends(item), above: parent ? ends(parent) : null },
    { id: 'networks', label: t('scope.networks'), own: networks(item), above: parent ? networks(parent) : null },
  ]
  const pool = accounts ? accountsInScope(accounts, item, parent, ownerAccounts) : []
  return (
    <div className="keyscope">
      <table className="keyscope__table" aria-label={t('scope.label')} data-beside={parent !== null || undefined}>
        {parent ? (
          <thead>
            <tr>
              <td />
              <th scope="col">{t('scope.own')}</th>
              <th scope="col">
                {t('scope.parent')} <span className="keyscope__above">{parent.name}</span>
              </th>
            </tr>
          </thead>
        ) : null}
        <tbody>
          {rows.map((r) => (
            <tr key={r.id}>
              <th scope="row">{r.label}</th>
              <td>
                {r.own}
                {r.cut}
              </td>
              {parent ? <td className="keyscope__beside">{r.above}</td> : null}
            </tr>
          ))}
        </tbody>
      </table>
      {item.has_revoked_entries ? <p className="keyscope__revoked">{t('scope.revoked')}</p> : null}
      {pool.length > 0 ? (
        <div className="keyscope__pool">
          <span className="keyscope__quiet">{t('scope.accounts')}</span>
          <AccountCapsules accounts={pool} />
        </div>
      ) : null}
    </div>
  )
}
