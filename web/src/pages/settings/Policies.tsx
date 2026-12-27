import { useLocation } from '@tanstack/react-router'
import { Hourglass, LifeBuoy, SlidersHorizontal, Zap, type LucideIcon } from 'lucide-react'
import { useEffect, useRef, useState, type CSSProperties } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { Select } from '../../components/ui/field'
import { Na } from '../../components/ui/page'
import { Segmented } from '../../components/ui/segmented'
import { useConfig } from '../../data'
import { projectsUsing } from '../../data/views/rules'
import { comparedCards, FAILURE_FIELDS, POLICY_FIELDS, policyCards, policyRows, TRAITS, type FallbackRow, type PolicyCard, type PolicyRow } from '../../data/views/settings'
import { NS } from './i18n'
import { Card, Joined, Projects, SectionHead } from './parts'
import { Chain, Param, Said } from './Said'

/** Fallback lists shown before the rest fold. */
const CHAINS = 4

/** The mark of each mode the gateway ships, by the plugin it comes from; any other mode takes the plain one. */
const MARKS: Record<string, LucideIcon> = { experiment: Hourglass, online: Zap, standard: LifeBuoy }

/** A mode at a glance: its name, where it comes from, what it is for, the four values that tell its character, and the projects that use it by default. Links to `#policy-<name>` land here. */
function ModeCard({ card, projects, aimed }: { card: PolicyCard; projects: string[]; aimed: boolean }) {
  const { t, i18n } = useTranslation(NS)
  const origin = card.plugin ? (card.plugin === card.name ? t('policy.origin.plugin') : t('policy.origin.pluginId', { id: card.plugin })) : card.base ? t('policy.origin.derived', { base: card.base }) : card.builtin ? t('policy.origin.builtin') : t('policy.origin.custom')
  const kind = card.plugin ?? (card.builtin && card.base === null ? 'standard' : '')
  const Mark = MARKS[kind] ?? SlidersHorizontal
  const purpose = `policy.purpose.${kind}`
  return (
    <li id={`policy-${card.name}`} className={aimed ? 'panel set-mode is-aimed' : 'panel set-mode'}>
      <div className="set-mode__head">
        <h3 className="set-mode__name">
          <Mark size={16} strokeWidth={2} aria-hidden="true" />
          <span>{card.name}</span>
        </h3>
        <Badge>{origin}</Badge>
        <p className="set-mode__for">{kind && i18n.exists(`${NS}:${purpose}`) ? t(purpose) : null}</p>
      </div>
      <dl className="set-mode__traits">
        {TRAITS.map((field) => {
          const clause = card.clauses[POLICY_FIELDS.indexOf(field)]
          return (
            <div key={field}>
              <dt>{t(`policy.label.${field}`)}</dt>
              <dd>
                <Said big clause={clause} chains={clause.key === 'fallback_on' ? card.fallbacks : undefined} />
              </dd>
            </div>
          )
        })}
      </dl>
      <p className="set-mode__users">
        <span>{t('policy.usedBy')}</span>
        {projects.length > 0 ? <Projects names={projects} /> : <Na label={t('policy.usedByNone')} />}
      </p>
    </li>
  )
}

/** The models a mode may move, each with the ones it moves to; a long list folds. */
function Chains({ rows }: { rows: FallbackRow[] }) {
  const { t } = useTranslation(NS)
  const [all, setAll] = useState(false)
  const shown = all ? rows : rows.slice(0, CHAINS)
  return (
    <>
      <ul className="set-chains">
        {shown.map((f) => (
          <li key={f.model}>
            <Chain row={f} />
          </li>
        ))}
      </ul>
      {shown.length < rows.length ? (
        <Button variant="tertiary" size="xs" onClick={() => setAll(true)}>
          {t('policy.moreChains', { n: rows.length - shown.length })}
        </Button>
      ) : null}
    </>
  )
}

/**
 * The modes side by side: a column per mode, a row per parameter, all of them
 * or only the ones that tell the modes apart. The parameters come in two
 * groups, each under a head of its own with the modes' names. The column of the
 * mode a link asked for lights up once. A phone shows one mode at a time.
 */
function Matrix({ cards, aimed }: { cards: PolicyCard[]; aimed: string | undefined }) {
  const { t } = useTranslation(NS)
  const [only, setOnly] = useState(false)
  const [picked, setPicked] = useState<string>()
  const shown = picked ?? aimed ?? cards[0]?.name
  const column = useRef<HTMLTableCellElement>(null)
  // Only sideways: the page itself stays at the mode's card.
  useEffect(() => {
    const head = column.current
    const box = head?.closest('.set-matrix__scroll')
    if (head && box) box.scrollLeft = Math.max(0, head.offsetLeft + head.offsetWidth - box.clientWidth)
  }, [aimed])
  const rows = policyRows(cards)
  const differing = rows.filter((r) => r.differs)
  const splits = differing.length > 0 && differing.length < rows.length
  const listed = splits && only ? differing : rows
  const compared = comparedCards(cards)
  const names = (of: readonly PolicyCard[]) => <Joined items={of.map((c) => c.name)} />
  const cls = (name: string, more?: string) => [name === shown ? 'is-shown' : '', name === aimed ? 'is-aimed' : '', more ?? ''].filter(Boolean).join(' ') || undefined
  const line = (row: PolicyRow) => (
    <tr key={row.field} className={row.field === 'fallback' && cards.some((c) => c.fallbacks.length > 0) ? 'is-tall' : undefined}>
      <th scope="row">
        <Param row={row} cards={cards} />
      </th>
      {cards.map((card, i) => (
        <td key={card.name} className={cls(card.name)}>
          <Said clause={row.cells[i]} />
          {row.field === 'fallback' && card.fallbacks.length > 0 ? <Chains rows={card.fallbacks} /> : null}
        </td>
      ))}
    </tr>
  )
  const groups = [
    { label: t('policy.group.limits'), rows: listed.filter((r) => !FAILURE_FIELDS.has(r.field)) },
    { label: t('policy.group.failures'), rows: listed.filter((r) => FAILURE_FIELDS.has(r.field)) },
  ].filter((g) => g.rows.length > 0)
  return (
    <Card
      id="set-matrix"
      title={t('policy.matrix')}
      sub={<span className="panel__sub">{t('policy.hint')}</span>}
      actions={
        splits ? (
          <Segmented<'all' | 'differs'>
            label={t('policy.show')}
            value={only ? 'differs' : 'all'}
            onChange={(v) => setOnly(v === 'differs')}
            options={(['all', 'differs'] as const).map((value) => ({
              value,
              label: (
                <>
                  {t(`policy.${value}`)}
                  <span className="seg__count">{value === 'all' ? rows.length : differing.length}</span>
                </>
              ),
            }))}
          />
        ) : undefined
      }
    >
      <div className="panel__body panel__body--flush set-matrix">
        <div className="set-matrix__pick">
          <Select aria-label={t('policy.pick')} value={shown} onChange={(e) => setPicked(e.target.value)}>
            {cards.map((c) => (
              <option key={c.name} value={c.name}>
                {c.name}
              </option>
            ))}
          </Select>
        </div>
        <div className="set-matrix__scroll">
          <table className="table set-matrix__table" aria-label={t('policy.table')} style={{ '--n': cards.length } as CSSProperties}>
            <thead>
              <tr>
                <th scope="col">{groups[0].label}</th>
                {cards.map((c) => (
                  <th key={c.name} ref={c.name === aimed ? column : undefined} scope="col" className={cls(c.name)}>
                    {c.name}
                  </th>
                ))}
              </tr>
            </thead>
            {groups.map((g, i) => (
              <tbody key={g.label}>
                {i > 0 ? (
                  <tr className="set-matrix__band">
                    <th scope="rowgroup">{g.label}</th>
                    {cards.map((c) => (
                      <td key={c.name} aria-hidden="true" className={cls(c.name)}>
                        {c.name}
                      </td>
                    ))}
                  </tr>
                ) : null}
                {g.rows.map(line)}
              </tbody>
            ))}
          </table>
        </div>
        {listed.length < rows.length ? (
          <p className="set-matrix__rest">
            <Trans t={t} i18nKey={compared.length < cards.length ? 'policy.sameBut' : 'policy.same'} values={{ n: rows.length - listed.length }} components={{ m: names(compared), r: names(cards.filter((c) => !compared.includes(c))) }} />
          </p>
        ) : null}
      </div>
    </Card>
  )
}

/** 失败模式: what the gateway does after a failed attempt. A card per mode for its character, then every parameter side by side. */
export function PoliciesSection() {
  const { t } = useTranslation(NS)
  const query = useConfig()
  const hash = useLocation({ select: (l) => l.hash })
  const cards = query.data ? policyCards(query.data) : []
  const aimed = cards.find((c) => hash === `policy-${c.name}`)?.name
  // The router goes to the anchor as the page opens; while the configuration is still being read there is none yet.
  const late = useRef(!query.data)
  useEffect(() => {
    if (!aimed || !late.current) return
    late.current = false
    document.getElementById(`policy-${aimed}`)?.scrollIntoView?.()
  }, [aimed])
  return (
    <section className="set-sec" aria-labelledby="set-policies">
      <SectionHead id="set-policies" title={t('nav.policies')} sub={t('policy.sub')} />
      <StaleNote query={query} />
      {query.data ? (
        <>
          <ul className="set-modes">
            {cards.map((c) => (
              <ModeCard key={c.name} card={c} projects={projectsUsing(c.name, query.data?.projects ?? [])} aimed={c.name === aimed} />
            ))}
          </ul>
          <Matrix cards={cards} aimed={aimed} />
        </>
      ) : (
        <DataState query={query} framed />
      )}
    </section>
  )
}
