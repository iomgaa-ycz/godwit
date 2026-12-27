import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { MidName } from '../../components/data/names'
import { UsagePair } from '../../components/data/Usage'
import { usageView } from '../../lib/usage'
import { NS } from './i18n'
import type { AttemptStep, Try } from './steps'
import { clockMs, spanText, useLength } from './words'

/** An error text as recorded; JSON is set out over lines. */
function ErrorText({ text }: { text: string }) {
  let shown = text
  try {
    shown = JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    /* not JSON, or cut short by the record: shown as it is */
  }
  return <pre className="calls-pre">{shown}</pre>
}

/** What the record kept of one attempt: where its time went, who answered, what it used and the error it got. */
export function OneTry({ record: r, span }: Try) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const used = usageView(r.usage)
  const times = [
    r.admission_wait_ms > 0 ? t('tl.admissionWait', { dur: spanText(r.admission_wait_ms, lang) }) : null,
    // What was sent whole, an error among it, had no first token.
    r.first_event_ms === null ? null : t(r.generation_ms > 0 ? 'tl.firstEvent' : 'tl.answerIn', { dur: spanText(r.first_event_ms, lang) }),
    r.generation_ms > 0 ? t('tl.generation', { dur: spanText(r.generation_ms, lang) }) : null,
  ].filter((x) => x !== null)
  const marks = [...r.marks, ...(r.probe ? ['probe'] : []), ...(r.sent ? [] : ['unsent'])].map((m) => t(`tl.mark.${m}`))
  const facts: { label: string; value: ReactNode; mono?: boolean }[] = [
    ...(span ? [{ label: t('tl.d.start'), value: clockMs(span.from), mono: true }] : []),
    ...(times.length > 0 ? [{ label: t('tl.d.times'), value: times.join(' · ') }] : []),
    ...(used.total || used.others.length > 0 ? [{ label: t('tl.d.usage'), value: <UsagePair usage={r.usage} /> }] : []),
    ...(r.upstream_model ? [{ label: t('tl.d.upstream'), value: r.upstream_model, mono: true }] : []),
    ...(r.adapter ? [{ label: t('tl.d.adapter'), value: r.adapter, mono: true }] : []),
    ...(r.request_id ? [{ label: t('tl.d.request'), value: r.request_id, mono: true }] : []),
    ...(marks.length > 0 ? [{ label: t('tl.d.marks'), value: marks.join(' · ') }] : []),
    ...(r.judge ? [{ label: t('tl.d.judge'), value: r.judge, mono: true }] : []),
  ]
  return (
    <>
      <dl className="calls-kv">
        {facts.map((f) => (
          <div key={f.label}>
            <dt>{f.label}</dt>
            <dd className={f.mono ? 'mono' : undefined}>{f.value}</dd>
          </div>
        ))}
      </dl>
      {r.error ? (
        <div className="calls-err">
          <span className="group-label">{t('tl.d.error')}</span>
          <ErrorText text={r.error} />
        </div>
      ) : null}
    </>
  )
}

/** The attempts of a merged row one by one, with the wait after each; they failed alike, so one error text stands for all. */
export function Tries({ step }: { step: AttemptStep }) {
  const { t, i18n } = useTranslation(NS)
  const lengthOf = useLength()
  const error = step.tries.at(-1)?.record.error
  return (
    <>
      <ol className="calls-each">
        {step.tries.map(({ record: r, span }, i) => {
          const until = step.tries[i + 1]?.span?.from ?? Infinity
          const pause = span ? step.waits.find((w) => w.from >= span.from && w.from < until) : undefined
          return (
            <li key={r.seq}>
              <span>{t('tl.attemptN', { n: r.seq })}</span>
              {r.account ? <MidName name={r.account} /> : <span />}
              <span className="mono">{span ? clockMs(span.from) : ''}</span>
              <span className="tnum" title={span && !span.exact ? t('tl.atMostWhy') : undefined}>
                {lengthOf(span)}
              </span>
              <span className="tnum">{pause ? t('tl.d.pause', { dur: spanText(pause.to - pause.from, i18n.language) }) : ''}</span>
              <span className="mono calls-each__id">{r.request_id}</span>
            </li>
          )
        })}
      </ol>
      {error ? (
        <div className="calls-err">
          <span className="group-label">{t('tl.d.lastError')}</span>
          <ErrorText text={error} />
        </div>
      ) : null}
    </>
  )
}
