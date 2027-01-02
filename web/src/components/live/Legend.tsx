import { useTranslation } from 'react-i18next'
import type { LiveFrame } from '../../data'
import { fmtInt } from '../../lib/format'
import { Peek } from '../ui/peek'
import { Dot, type Shape } from './Dot'
import { awaiting, type Stages } from './graph'
import { useRetryNote } from './hooks'
import { NS_LIVE } from './i18n'

export function LiveLegend({ stages }: { stages: Stages }) {
  const { t, i18n } = useTranslation(NS_LIVE)
  const note = useRetryNote()(stages)
  const keys = [
    { kind: 'out', word: t('awaiting'), n: awaiting(stages) },
    { kind: 'back', word: t('streaming'), n: stages.streaming },
    ...(stages.waiting > 0 ? [{ kind: 'wait', word: t('waiting'), n: stages.waiting }] : []),
  ]
  return (
    <ul className="lkeys">
      {keys.map(({ kind, word, n }) => (
        <li key={kind} className="lkey">
          <i className={`lkey__mark lkey__mark--${kind}`} aria-hidden="true" />
          {word} <span className="lkey__n tnum">{fmtInt(n, i18n.language)}</span>
        </li>
      ))}
      {note === null ? null : (
        <li className="lkey lkey--aside tnum">
          <i className="lkey__mark lkey__mark--switch" aria-hidden="true" />
          {note}
        </li>
      )}
    </ul>
  )
}

const SHAPES: readonly Exclude<Shape, 'project'>[] = ['idle', 'normal', 'quota_tight', 'cooling', 'breaker_open', 'half_open', 'quota_exhausted', 'locked', 'low_balance', 'balance_exhausted']

export function NodeKey() {
  const { t } = useTranslation([NS_LIVE, 'translation'])
  return (
    <Peek
      card
      content={
        <ul className="lnodes">
          {SHAPES.map((shape) => (
            <li key={shape}>
              <Dot shape={shape} />
              {shape === 'idle' || shape === 'normal' ? t(`node.${shape}`) : t(`translation:state.${shape}`)}
            </li>
          ))}
          <li>
            <i className="lkey__mark lkey__mark--switch" aria-hidden="true" />
            {t('node.switch')}
          </li>
        </ul>
      }
    >
      <button type="button" className="peek lnodes__open">
        {t('node.key')}
      </button>
    </Peek>
  )
}

export function RecentEnds({ recent, className }: { recent: LiveFrame['recent']; className?: string }) {
  const { t, i18n } = useTranslation(NS_LIVE)
  const n = (v: number) => fmtInt(v, i18n.language)
  if (recent.window_s === 0) return null
  return <span className={className ? `tnum ${className}` : 'tnum'}>{t(recent.not_recovered > 0 ? 'recentLost' : 'recent', { s: n(recent.window_s), ended: n(recent.ended), recovered: n(recent.recovered), lost: n(recent.not_recovered) })}</span>
}
