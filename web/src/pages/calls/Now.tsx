import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { MidName } from '../../components/data/names'
import { Hint } from '../../components/ui/hint'
import { useLiveNow, type CallDetail } from '../../data'
import { failureWord } from '../../data/views/call'
import { fmtCountdown } from '../../lib/format'
import { NS } from './i18n'
import { timeOf } from './steps'
import { spanText } from './words'

/** Short facts on one line, "·" between them. */
export function Joined({ parts }: { parts: ReactNode[] }) {
  return parts.map((p, i) => (
    <span key={i}>
      {i > 0 ? <span className="sep">·</span> : null}
      {p}
    </span>
  ))
}

/** Where a running call is now: queued, waiting for its next try or for an answer, how long so far, and what the last failure was. */
export function Now({ call }: { call: CallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const now = useLiveNow()
  const next = timeOf(call.next_attempt_at)
  const f = call.last_failure
  const why = f && failureWord(f)
  const parts = [
    call.phase === 'attempting' ? t('tl.attemptN', { n: call.attempts }) : null,
    call.phase === 'attempting' && call.account !== null ? <MidName key="account" name={call.account} /> : null,
    call.phase === null ? null : <strong key="phase">{t(`now.${call.phase}`)}</strong>,
    call.stage === null ? null : t(`tl.stage.${call.stage}`),
    call.phase_ms === null ? null : t('now.elapsed', { dur: spanText(call.phase_ms, i18n.language) }),
    next === null ? null : next > now ? t('now.nextIn', { left: fmtCountdown(next - now) }) : t('now.soon'),
  ].filter((x) => x !== null)
  return (
    <div className="calls-now">
      <span className="calls-now__label">
        <span className={`calls-now__dot calls-now__dot--${call.phase ?? 'none'}`} aria-hidden="true" />
        {t('now.label')}
      </span>
      <span>
        <Joined parts={parts} />
      </span>
      {f ? (
        <span className="calls-now__last">
          {t('now.last')}
          {f.account ? <MidName name={f.account} /> : null}
          {f.status === null ? null : <span className="mono">{f.status}</span>}
          {why ? <Hint text={t(`hint.${why}`)}>{t(`category.${why}`)}</Hint> : null}
        </span>
      ) : null}
    </div>
  )
}
