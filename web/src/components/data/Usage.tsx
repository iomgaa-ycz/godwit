import type { ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { fmtInt, fmtTokens } from '../../lib/format'
import { useNarrow } from '../../lib/narrow'
import { usageView, type Figure, type OtherMeasure, type TokenPart, type UsageMap, type UsageView } from '../../lib/usage'
import { KeyNum, Na, splitUnit } from '../ui/page'
import { Peek } from '../ui/peek'

const LINES: readonly TokenPart[] = ['input', 'cacheRead', 'cacheWrite', 'output']
/** The order of the bar: what the prompt was made of, then the answer. */
const SEGMENTS: readonly { part: TokenPart; cls: string }[] = [
  { part: 'cacheRead', cls: 'u-read' },
  { part: 'cacheWrite', cls: 'u-write' },
  { part: 'input', cls: 'u-input' },
  { part: 'output', cls: 'u-output' },
]

/** Figures in words: `≈` marks an estimate, "at least" a sum that misses a side (it may be both), `—` what nobody reported. */
function useFigures() {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const say = (f: Figure & { partial?: boolean }, digits: string) => {
    const n = f.estimated ? `≈${digits}` : digits
    return f.partial ? t('usage.atLeast', { n }) : n
  }
  return {
    exact: (f: Figure | null) => (f ? say(f, fmtInt(f.value, lang)) : '—'),
    short: (f: Figure | null, tight = false) => (f ? say(f, fmtTokens(f.value, lang, tight)) : '—'),
    other: (o: OtherMeasure) => {
      const n = say(o, new Intl.NumberFormat(lang, { maximumFractionDigits: 2 }).format(o.value))
      return o.unit === null ? n : `${n} ${t(`usage.unit.${o.unit}`, { defaultValue: o.unit })}`
    },
  }
}

/** Every measure on a line of its own, exact, with the sum of the tokens and what the marks mean. `sum` is for many calls together, whose input and output open it in short. */
export function UsageLines({ view, sum = false }: { view: UsageView; sum?: boolean }) {
  const { t } = useTranslation()
  const { exact, short, other } = useFigures()
  const notes = [
    view.total?.estimated || view.others.some((o) => o.estimated) ? t('usage.note.estimated') : null,
    view.total?.partial ? t('usage.note.partial') : null,
  ].filter((n) => n !== null)
  return (
    <div className="ulines">
      {sum && view.total ? <div className="ulines__head">{t('usage.flow', { in: short(view.prompt), out: short(view.output) })}</div> : null}
      <dl className="ulines__list">
        {view.total
          ? LINES.map((part) => (
              <div key={part} className="ulines__row">
                <dt>{t(`usage.${part}`)}</dt>
                <dd>{exact(view[part])}</dd>
              </div>
            ))
          : null}
        {view.total ? (
          <div className="ulines__row ulines__row--total">
            <dt>{t('usage.total')}</dt>
            <dd>
              {exact(view.total)} {t('usage.unit.token')}
            </dd>
          </div>
        ) : null}
        {view.others.map((o) => (
          <div key={o.name} className="ulines__row">
            <dt className="mono">{o.name}</dt>
            <dd>{other(o)}</dd>
          </div>
        ))}
      </dl>
      {notes.map((n) => (
        <p key={n} className="ulines__note">
          {n}
        </p>
      ))}
    </div>
  )
}

/** A figure with every measure behind it: pointing at it or focus shows them, a press keeps them open. */
function Measured({ view, sum, children }: { view: UsageView; sum?: boolean; children: ReactNode }) {
  return (
    <Peek content={<UsageLines view={view} sum={sum} />}>
      <button type="button" className="peek ufig">
        {children}
      </button>
    </Peek>
  )
}

/** Input → output of one call or attempt, for a table cell. A call that reported only its cache, or only a measure that is not tokens, says that instead. */
export function UsagePair({ usage }: { usage: UsageMap }) {
  const { t } = useTranslation()
  const { short, other } = useFigures()
  const tight = useNarrow()
  const view = usageView(usage)
  if (!view.total && view.others.length === 0) return <Na label={t('usage.none')} />
  return (
    <Measured view={view}>
      {view.prompt || view.output ? (
        <>
          <span className="ufig__n">{short(view.prompt, tight)}</span>
          <span className="ufig__arrow">{' → '}</span>
          <span className="ufig__n">{short(view.output, tight)}</span>
        </>
      ) : view.total ? (
        <Trans t={t} i18nKey="usage.cacheOnly" values={{ n: short(view.cache, tight) }} components={{ n: <span className="ufig__n" /> }} />
      ) : (
        <span className="ufig__n">{other(view.others[0])}</span>
      )}
    </Measured>
  )
}

/** Format a short token total (preserving `≈` for estimates and "at least" for partial sums) with unit. */
export function useFormatTokenFigure() {
  const { t } = useTranslation()
  const { short } = useFigures()
  return (fig: Figure & { partial?: boolean }): string => `${short(fig)} ${t('usage.unit.token')}`
}

/** The tokens of many calls as one short figure, for a table cell. */
export function UsageTotal({ usage }: { usage: UsageMap }) {
  const { t } = useTranslation()
  const { short, other } = useFigures()
  const view = usageView(usage)
  if (!view.total && view.others.length === 0) return <Na label={t('usage.none')} />
  return (
    <Measured view={view} sum>
      {view.total ? short(view.total) : other(view.others[0])}
    </Measured>
  )
}

/** The same figure as a key number: "5.55 亿 token". Only a Chinese magnitude is set small beside its figure; "554.8M" is one figure. That a side is missing from it is said by the line under it. */
export function UsageKeyNum({ usage }: { usage: UsageMap }) {
  const { t, i18n } = useTranslation()
  const { short, other } = useFigures()
  const view = usageView(usage)
  if (!view.total) return view.others.length > 0 ? <KeyNum value={other(view.others[0])} /> : <Na label={t('usage.none')} />
  const { value, estimated } = view.total
  const text = short({ value, estimated })
  const [figure, unit] = i18n.language.startsWith('zh') ? splitUnit(text) : [text, '']
  return <KeyNum value={figure} unit={`${unit} ${t('usage.unit.token')}`} />
}

/**
 * The line under a key number: "入 5.22 亿 → 出 3,309 万"; where it does not fit
 * it goes on from the arrow, never between a figure and its unit. With a side
 * unknown the other is all the total has: the line says which one is missing.
 * Nothing when no token measure is known.
 */
export function UsageFlow({ usage }: { usage: UsageMap }) {
  const { t } = useTranslation()
  const { short } = useFigures()
  const view = usageView(usage)
  if (!view.total) return null
  if (view.total.partial) {
    return (
      <Measured view={view} sum>
        {t(`usage.missing.${view.prompt ? 'output' : view.output ? 'input' : 'both'}`)}
      </Measured>
    )
  }
  const [prompt, answer] = t('usage.flow', { in: short(view.prompt), out: short(view.output) }).split(/ (?=→)/)
  return (
    <Measured view={view} sum>
      <span>{prompt}</span> <span>{answer}</span>
    </Measured>
  )
}

/** One call's usage in full: input → output, a bar of what the tokens were, and each measure by name. The bar is left out when one measure is all there is; a call without a known measure says so in words. */
export function UsageDetail({ usage }: { usage: UsageMap }) {
  const { t } = useTranslation()
  const { exact, other } = useFigures()
  const view = usageView(usage)
  if (!view.total && view.others.length === 0) return <span className="muted">{t(Object.keys(usage).length === 0 ? 'usage.none' : 'usage.unreported')}</span>
  const sized = SEGMENTS.filter(({ part }) => (view[part]?.value ?? 0) > 0)
  return (
    <div className="udetail">
      {view.total ? (
        <div className="udetail__head">
          <span className="udetail__flow">
            <span className="udetail__side">{t('usage.promptSide')}</span>
            <span className="udetail__n">{exact(view.prompt)}</span>
            <span className="udetail__arrow">→</span>
            <span className="udetail__side">{t('usage.output')}</span>
            <span className="udetail__n">{exact(view.output)}</span>
          </span>
          <span className="udetail__total">{t('usage.totalOf', { n: exact(view.total) })}</span>
        </div>
      ) : null}
      {sized.length > 1 ? (
        <span className="ubar" aria-hidden="true">
          {sized.map(({ part, cls }) => (
            <span key={part} className={`ubar__seg ${cls}`} style={{ flexGrow: view[part]?.value }} />
          ))}
        </span>
      ) : null}
      <ul className="udetail__parts">
        {view.total
          ? SEGMENTS.map(({ part, cls }) => (
              <li key={part}>
                <span className={`ubar__sw ${cls}`} aria-hidden="true" />
                {t(`usage.${part}`)}
                <span className="udetail__v">{exact(view[part])}</span>
              </li>
            ))
          : null}
        {view.others.map((o) => (
          <li key={o.name}>
            <span className="mono">{o.name}</span>
            <span className="udetail__v">{other(o)}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}
