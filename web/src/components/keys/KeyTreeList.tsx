import { Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { fmtInt, fmtShare } from '../../lib/format'
import { monoClass } from '../../lib/mono'
import { EmptyLine } from '../blocks/EmptyLine'
import { ProjectName } from '../data/names'
import { Chip } from '../ui/badge'
import { Checkbox } from '../ui/checkbox'
import { Input } from '../ui/field'
import { NS_KEYS } from './i18n'
import { KeyStatus } from './KeyStatus'
import type { KeyItem } from './scope'

interface Branch<K> {
  key: K
  children: K[]
}

/** The keys as their list gives them, each derived one under its own; one whose parent is not in the list stands for itself. */
export function keyTree<K extends KeyItem>(keys: readonly K[]): Branch<K>[] {
  const here = new Set(keys.map((k) => k.id))
  return keys.filter((k) => k.parent_id === null || !here.has(k.parent_id)).map((key) => ({ key, children: keys.filter((k) => k.parent_id === key.id) }))
}

const matches = (k: KeyItem, needle: string): boolean => [k.name, k.id, k.prefix, k.owner_username, k.bound_project, ...k.projects].some((v) => v?.toLowerCase().includes(needle))

/** The branches a search leaves: a key that matches brings the one above it, and one with keys below that match brings only those. */
function sift<K extends KeyItem>(tree: Branch<K>[], needle: string): Branch<K>[] {
  if (needle === '') return tree
  return tree.flatMap(({ key, children }) => {
    if (matches(key, needle)) return [{ key, children }]
    const kept = children.filter((c) => matches(c, needle))
    return kept.length > 0 ? [{ key, children: kept }] : []
  })
}

/** Where the calls of a key may go: the one project it is bound to, or how many it may name. */
function Projects({ item }: { item: KeyItem }) {
  const { t } = useTranslation(NS_KEYS)
  if (item.bound_project !== null) return <ProjectName project={item.bound_project} link={false} />
  const n = item.projects.length
  return <Chip mono={false}>{n === 0 ? t(item.no_project === 'personal' ? 'origin.personal' : 'tree.noProjects') : t('tree.projects', { count: n, n })}</Chip>
}

function Row({ item, parent, selected, calls, total, owner, onSelect }: { item: KeyItem; parent?: KeyItem; selected: boolean; calls: number | null; total: number; owner: boolean; onSelect: () => void }) {
  const { t, i18n } = useTranslation(NS_KEYS)
  const share = calls !== null && total > 0 ? calls / total : 0
  return (
    <button type="button" className="keytree__row" aria-current={selected || undefined} data-over={item.status !== 'active' || undefined} onClick={onSelect}>
      <span className="keytree__main">
        <span className="keytree__line">
          <span className={['keytree__name', monoClass(item.name)].filter(Boolean).join(' ')} title={item.name}>
            {item.name}
          </span>
          {parent ? <span className="sr-only">{t('tree.childOf', { parent: parent.name })}</span> : null}
          <KeyStatus status={item.status} />
        </span>
        <span className="keytree__line keytree__line--sub">
          <Projects item={item} />
          {owner && item.owner_username ? <span className="keytree__owner">{item.owner_username}</span> : null}
          {item.prefix ? <span className="keytree__prefix mono">{item.prefix}</span> : null}
        </span>
      </span>
      {calls === null ? null : (
        <span className="keytree__use" title={total > 0 ? t('tree.share', { share: fmtShare(share) }) : undefined}>
          <span className="keytree__calls tnum">{t('tree.calls', { count: calls, n: fmtInt(calls, i18n.language) })}</span>
          <span className="keytree__bar" aria-hidden="true">
            <span className="keytree__fill" style={{ width: `${share * 100}%` }} />
          </span>
        </span>
      )}
    </button>
  )
}

/**
 * The keys of the team, of one member or of one project, in the order their
 * list gives: a key and, one step in, those derived from it. `calls` is the
 * requests of each key by its ID over the page's window; without it (no ledger,
 * not read yet) the rows show no traffic. The share is of the listed keys, a
 * search left aside.
 */
export function KeyTreeList<K extends KeyItem>({
  keys,
  selected,
  onSelect,
  calls,
  showOwner = false,
  archived,
  onArchivedChange,
}: {
  keys: readonly K[]
  selected: string | null
  onSelect: (key: K) => void
  calls?: ReadonlyMap<string, number>
  showOwner?: boolean
  /** The list's own `include_archived`: a change of it is a new read. */
  archived?: boolean
  onArchivedChange?: (archived: boolean) => void
}) {
  const { t } = useTranslation(NS_KEYS)
  const [q, setQ] = useState('')
  const needle = q.trim().toLowerCase()
  const tree = useMemo(() => sift(keyTree(keys), needle), [keys, needle])
  const total = calls ? keys.reduce((sum, k) => sum + (calls.get(k.id) ?? 0), 0) : 0
  const words = t(showOwner ? 'tree.search' : 'tree.searchOwn')
  const row = (item: K, parent?: K) => (
    <Row item={item} parent={parent} selected={item.id === selected} calls={calls ? (calls.get(item.id) ?? 0) : null} total={total} owner={showOwner} onSelect={() => onSelect(item)} />
  )
  return (
    <div className="keytree">
      <div className="keytree__tools">
        <Input type="search" className="keytree__search" prefix={<Search size={14} strokeWidth={2} aria-hidden="true" />} value={q} placeholder={words} aria-label={words} onChange={(e) => setQ(e.target.value)} />
        {onArchivedChange ? (
          <Checkbox checked={archived ?? false} onChange={onArchivedChange}>
            {t('tree.archived')}
          </Checkbox>
        ) : null}
      </div>
      {tree.length === 0 ? (
        <EmptyLine>{needle === '' ? t('tree.none') : t('tree.noMatch', { q: q.trim() })}</EmptyLine>
      ) : (
        <ul className="keytree__list" aria-label={t('tree.label')}>
          {tree.map(({ key, children }) => (
            <li key={key.id}>
              {row(key)}
              {children.length > 0 ? (
                <ul className="keytree__children">
                  {children.map((child) => (
                    <li key={child.id} className="keytree__child">
                      {row(child, key)}
                    </li>
                  ))}
                </ul>
              ) : null}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
