import { ArrowRight } from 'lucide-react'
import { Fragment } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, type BadgeTone } from '../../components/ui/badge'
import { splitUnit } from '../../components/ui/page'
import { Peek } from '../../components/ui/peek'
import { fmtDur } from '../../lib/format'
import { monoClass } from '../../lib/mono'
import type { Clause, FallbackRow, PolicyCard, PolicyRow, Quantity } from '../../data/views/settings'
import { NS } from './i18n'

/** What a clause says at a glance: a few words, in a badge when it has a tone, and a quiet word after them. A default steps back as a whole. */
interface Short {
  words: string
  tone?: BadgeTone
  note?: string
  isDefault?: boolean
}

/** What a mode does for one parameter: the short words of a cell and the full wording behind them. */
function useClauseWords(): { short: (c: Clause) => Short; full: (c: Clause) => string } {
  const { t } = useTranslation(NS)
  const { t: tc } = useTranslation()
  const words = (q: Quantity): string => (q.kind === 'dur' ? fmtDur(q.ms, tc, true) : q.kind === 'count' ? q.n : q.kind === 'unlimited' ? t('policy.v.unlimited') : q.text)
  const value = (c: Clause) => (c.value ? words(c.value) : '')
  const full = (c: Clause): string => {
    if (!c.rule) return t(`policy.v.${c.key}`, { v: value(c) })
    const { retry, count, max } = c.rule
    if (!retry) return t('policy.v.noRetry')
    const limit = max.kind === 'count' ? t('policy.v.max', { count: Number(max.n) }) : max.kind === 'unlimited' ? t('policy.v.noMax') : words(max)
    return t('policy.v.retry', { limit, count: t(count ? 'policy.v.count' : 'policy.v.noCount') })
  }
  const short = (c: Clause): Short => {
    const isDefault = t('policy.s.default')
    if (c.rule) {
      const { retry, count, max } = c.rule
      if (!retry) return { tone: 'amber', words: t('policy.s.noRetry') }
      return { tone: 'gray', words: max.kind === 'unlimited' ? t('policy.s.retryFree') : t('policy.s.retryMax', { n: words(max) }), note: t(count ? 'policy.s.count' : 'policy.s.noCount') }
    }
    switch (c.key) {
      case 'default':
      case 'fallback_unset':
        return { words: isDefault, isDefault: true }
      case 'stall_unset':
        return { words: value(c), note: isDefault, isDefault: true }
      case 'on_full_unset':
        return { words: t('policy.s.on_full_end'), note: isDefault, isDefault: true }
      case 'on_full_end':
        return { tone: 'gray', words: t('policy.s.on_full_end') }
      case 'on_full_wait':
        return { tone: 'blue', words: t('policy.s.on_full_wait') }
      case 'fallback_on':
        return { tone: 'green', words: t('policy.s.fallback_on') }
      case 'fallback_off':
        return { tone: 'gray', words: t('policy.s.fallback_off') }
      case 'deadline_none':
        return { words: t('policy.s.deadline_none') }
      default:
        return { words: full(c) }
    }
  }
  return { short, full }
}

/** The key of a clause, with its value when the mode sets one: `max_rounds: 3`, as the configuration writes it. */
const written = (c: Clause): string => (c.raw === 'null' ? c.field : `${c.field}: ${c.raw}`)

/** A model and the ones it may move to, in order; the line breaks before an arrow, never after one. */
export function Chain({ row }: { row: FallbackRow }) {
  return (
    <span className="set-chain">
      <span className={['set-chip', monoClass(row.model)].filter(Boolean).join(' ')}>{row.model}</span>
      {row.fallback.map((m) => (
        <span key={m} className="set-chain__to">
          <ArrowRight size={12} strokeWidth={2} aria-label="→" />
          <span className={['set-chip', monoClass(m)].filter(Boolean).join(' ')}>{m}</span>
        </span>
      ))}
    </span>
  )
}

/**
 * What a mode does for one parameter, short; behind it stand the full wording,
 * the value as the configuration writes it and, with `chains`, the fallback
 * models. The keyboard reads the same behind the parameter's name (`Param`),
 * so the cells are no stops of their own.
 */
export function Said({ clause, chains, big = false }: { clause: Clause; chains?: FallbackRow[]; big?: boolean }) {
  const { t } = useTranslation(NS)
  const { short, full } = useClauseWords()
  const said = short(clause)
  const note = said.note ?? (chains ? (chains.length > 0 ? t('policy.s.chains', { count: chains.length }) : t('policy.s.noChains')) : undefined)
  const [figure, unit] = big ? splitUnit(said.words) : [said.words, '']
  return (
    <Peek
      content={
        <span className="set-full">
          <span>{full(clause)}</span>
          {chains?.map((row) => (
            <span key={row.model} className="mono">
              {[row.model, ...row.fallback].join(' → ')}
            </span>
          ))}
          <span className="mono">{written(clause)}</span>
        </span>
      }
    >
      <button type="button" tabIndex={-1} className={['peek set-said', big ? 'is-big' : '', said.isDefault ? 'is-default' : ''].filter(Boolean).join(' ')}>
        {said.tone ? (
          <Badge size="md" tone={said.tone}>
            {said.words}
          </Badge>
        ) : (
          <span className="set-said__words">
            {figure}
            {unit ? <span className="set-said__unit">{unit}</span> : null}
          </span>
        )}
        {note ? <span className="set-said__note">{note}</span> : null}
      </button>
    </Peek>
  )
}

/** The parameter's name; behind it its key in the configuration, what it decides, and what each mode does there in full. */
export function Param({ row, cards }: { row: PolicyRow; cards: PolicyCard[] }) {
  const { t } = useTranslation(NS)
  const { full } = useClauseWords()
  const label = t(`policy.label.${row.field}`)
  return (
    <Peek
      card
      content={
        <div className="set-param">
          <p className="set-param__head">
            <span>{label}</span>
            <span className="mono">{row.field}</span>
          </p>
          <p>{t(`policy.about.${row.field}`)}</p>
          <dl>
            {cards.map((card, i) => (
              <Fragment key={card.name}>
                <dt>{card.name}</dt>
                <dd>{full(row.cells[i])}</dd>
              </Fragment>
            ))}
          </dl>
        </div>
      }
    >
      <button type="button" className="peek">
        {label}
      </button>
    </Peek>
  )
}
