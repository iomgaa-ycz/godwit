import { useTranslation } from 'react-i18next'
import type { CallRow } from '../../data'

export type OutcomeKey = 'first_try' | 'recovered' | 'undetermined' | 'not_recovered' | 'refused' | 'other' | 'running'

/** A call's outcome as one key: the five segments, `refused` for the one ending that has a count of its own, `running` while it runs. */
export function outcomeKey(c: Pick<CallRow, 'segment' | 'outcome'>): OutcomeKey {
  if (c.segment === null) return 'running'
  if (c.segment === 'other' && c.outcome === 'refused') return 'refused'
  return c.segment
}

const DOT: Record<OutcomeKey, string> = { first_try: 'first', recovered: 'absorbed', undetermined: 'neutral', not_recovered: 'bad', refused: 'other', other: 'other', running: 'running' }

const WHY_OF_OUTCOME = new Set(['request_rejected', 'result_invalid', 'deadline_exceeded', 'stalled', 'internal_error', 'canceled'])
const WHY_OF_STOP: Record<string, string> = { failure_limit: 'retry_exhausted', retry_budget: 'retry_exhausted', round_limit: 'retry_exhausted', admission_full: 'no_sources', adapter_full: 'no_sources', no_candidates: 'no_sources', wait_too_long: 'no_sources', deadline: 'deadline_exceeded', stalled: 'stalled' }

/** Why a call was not recovered, from the record's own words: its reason first, then its outcome, then the stop it names. */
export function whyOf(c: Pick<CallRow, 'outcome' | 'reason' | 'stop'>): string | null {
  if (c.reason) return c.reason
  if (c.outcome && WHY_OF_OUTCOME.has(c.outcome)) return c.outcome
  return (c.stop && WHY_OF_STOP[c.stop]) || null
}

/** A call's outcome as one dot and one word. A call that was not recovered says why in plain words after the word; an undetermined one says what that means. */
export function OutcomeWord({ call }: { call: Pick<CallRow, 'segment' | 'outcome' | 'reason' | 'stop'> }) {
  const { t } = useTranslation()
  const key = outcomeKey(call)
  const reason = key === 'not_recovered' ? whyOf(call) : null
  const why = reason ? t(`reasonShort.${reason}`) : null
  return (
    <span className={`outcome outcome--${key}`} title={key === 'undetermined' ? t('hint.undetermined') : undefined}>
      <span className={`odot odot--${DOT[key]}`} aria-hidden="true" />
      {t(`result.${key}`)}
      {why ? <span className="outcome__why"> · {why}</span> : null}
    </span>
  )
}
