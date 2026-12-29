import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Hint } from '../../components/ui/hint'
import type { CallDetail } from '../../data'
import { NS } from './i18n'
import { partsOf, wholePct, type Phase } from './phases'
import type { Step } from './steps'
import { spanText, useLength } from './words'

export const LOOKS: Record<Phase | 'final', string> = { wait: 'tseg tseg--wait', failed: 'tseg tseg--failed', final: 'tseg tseg--final', queue: 'tseg tseg--queue', first: 'tseg tseg--first', stream: 'tseg tseg--stream', rest: 'tseg tseg--rest' }

const partKey = (phase: Phase, written: boolean): string => `part.${phase === 'first' && !written ? 'answer' : phase}`

export function Cost({ call, steps, from, to, children }: { call: CallDetail; steps: readonly Step[]; from: number; to: number; children?: ReactNode }) {
  const { t, i18n } = useTranslation(NS)
  const lengthOf = useLength()
  const title = useId()
  const parts = partsOf(steps, from, to)
  if (parts.length === 0) return null
  const written = parts.some((p) => p.phase === 'stream')
  return (
    <section className="calls-cost" aria-labelledby={title}>
      <div className="calls-cost__head">
        <h2 id={title}>{t('cost.title')}</h2>
        <span>{t(call.ended_at === null ? 'cost.soFar' : 'cost.whole', { dur: spanText(call.duration_ms, i18n.language) })}</span>
      </div>
      <span className="calls-cost__bar" aria-hidden="true">
        {parts.map((p) => (
          <span key={p.phase} className={LOOKS[p.phase]} style={{ flexGrow: p.ms }} />
        ))}
      </span>
      <div className="calls-cost__key">
        <ul className="calls-cost__parts">
          {parts.map((p) => {
            const word = t(partKey(p.phase, written))
            return (
              <li key={p.phase}>
                <span className={`calls-sw ${LOOKS[p.phase]}`} aria-hidden="true" />
                {p.phase === 'rest' ? <Hint text={t('cost.restHint')}>{word}</Hint> : word}
                <span className="calls-cost__n" title={p.exact ? undefined : t('tl.atMostWhy')}>
                  {lengthOf({ from: 0, to: p.ms, exact: p.exact })}
                </span>
                <span>({wholePct(p.ms / (to - from))})</span>
              </li>
            )
          })}
        </ul>
        {children}
      </div>
    </section>
  )
}
