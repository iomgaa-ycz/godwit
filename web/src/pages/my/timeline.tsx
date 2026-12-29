import { Fragment, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { OutcomeWord } from '../../components/data/Outcome'
import { Badge } from '../../components/ui/badge'
import { Hint } from '../../components/ui/hint'
import { Panel } from '../../components/ui/panel'
import type { MyCallDetail } from '../../data'
import { failureWord } from '../../data/views/call'
import { fmtClock, fmtInt, fmtWaitParts, fmtWhole } from '../../lib/format'
import { NS } from './i18n'
import { Account, Model } from './parts'

type Attempt = NonNullable<MyCallDetail['attempt_records']>[number]
type Wait = NonNullable<MyCallDetail['waits']>[number]
type Step = { at: number; seq: number } & ({ kind: 'attempt'; item: Attempt } | { kind: 'wait'; item: Wait })

const when = (iso: string | null): number => (iso === null ? Number.POSITIVE_INFINITY : Date.parse(iso))

/** The attempts and the waits of a call in the order they began; a wait that began with an attempt led to it. */
export function stepsOf(call: Pick<MyCallDetail, 'attempt_records' | 'waits'>): Step[] {
  return [
    ...(call.waits ?? []).map((item) => ({ kind: 'wait' as const, item, at: when(item.start), seq: item.seq === 0 ? Number.POSITIVE_INFINITY : item.seq })),
    ...(call.attempt_records ?? []).map((item) => ({ kind: 'attempt' as const, item, at: when(item.start), seq: item.seq })),
  ].sort((a, b) => (a.at === b.at || !Number.isFinite(a.at) || !Number.isFinite(b.at) ? a.seq - b.seq || 0 : a.at - b.at))
}

/** The steps of one call: every attempt and every wait the gateway keeps for the user, and what the caller was given. */
export function Timeline({ call }: { call: MyCallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const steps = stepsOf(call)
  const omitted = { attempts: call.omitted_attempts ?? 0, waits: call.omitted_waits ?? 0 }
  if (!call.detail_available) return <EmptyLine framed>{t('tl.noDetail')}</EmptyLine>
  return (
    <Panel flush>
      <ol className="my-tl" aria-label={t('tl.label')}>
        {steps.map((s) => (s.kind === 'attempt' ? <AttemptRow key={`a${s.item.seq}`} item={s.item} call={call} /> : <WaitRow key={`w${s.item.seq} ${s.item.stage} ${s.item.start}`} item={s.item} />))}
        {steps.length === 0 ? (
          <li className="my-tl__row">
            <span className="my-tl__what">{t('tl.none')}</span>
          </li>
        ) : null}
        {call.ended_at === null ? null : (
          <Row at={call.ended_at} what={t('tl.handover')} length={fmtWaitParts(call.duration_ms, lang)}>
            {call.status === null ? null : <span className="mono">{call.status}</span>}
            <OutcomeWord call={call} />
          </Row>
        )}
      </ol>
      {omitted.attempts + omitted.waits > 0 ? <p className="my-tl__foot tnum">{t('tl.omitted', { attempts: fmtInt(omitted.attempts, lang), waits: fmtInt(omitted.waits, lang) })}</p> : null}
    </Panel>
  )
}

function Row({ at, what, sub, length, children }: { at: string | null; what: ReactNode; sub?: ReactNode; length: ReactNode; children: ReactNode }) {
  const { t } = useTranslation(NS)
  return (
    <li className="my-tl__row">
      <span className="my-tl__at tnum">{at === null ? t('tl.noStart') : fmtClock(Date.parse(at), true)}</span>
      <span className="my-tl__what">
        <span>{what}</span>
        {sub ? <span className="my-tl__sub">{sub}</span> : null}
      </span>
      <span className="my-tl__got">{children}</span>
      <span className="my-tl__len tnum">{length}</span>
    </li>
  )
}

/** The end of a cooldown, with its day when that is not the day of the attempt. */
const untilWord = (until: string, start: string | null): string => (start !== null && new Date(until).toDateString() === new Date(start).toDateString() ? fmtClock(Date.parse(until), true) : fmtWhole(until))

const dotted = (parts: ReactNode[]) =>
  parts.map((p, i) => (
    <Fragment key={i}>
      {i > 0 ? <span aria-hidden="true">·</span> : null}
      <span>{p}</span>
    </Fragment>
  ))

function AttemptRow({ item, call }: { item: Attempt; call: MyCallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const dur = (ms: number) => fmtWaitParts(ms, i18n.language, { tenths: true })
  const failed = item.category !== null || item.marks.length > 0 || item.end === 'failure'
  const why = failureWord({ category: item.category, marks: item.marks })
  const word = failed ? (why ? <Hint text={t(`hint.${why}`)}>{t(`category.${why}`)}</Hint> : t('tl.end.failure')) : item.end === null ? t('tl.live') : t(`tl.end.${item.end}`)
  const times = [
    ...(item.admission_wait_ms > 0 ? [t('tl.queue', { dur: dur(item.admission_wait_ms) })] : []),
    ...(item.first_event_ms !== null ? [t('tl.first', { dur: dur(item.first_event_ms) })] : []),
    ...(item.generation_ms > 0 ? [t('tl.generation', { dur: dur(item.generation_ms) })] : []),
  ]
  const { cooled } = item
  const after = [
    ...(item.judge !== null ? [<Trans key="judge" t={t} i18nKey="tl.judge" values={{ judge: item.judge }} components={{ c: <span className="mono" /> }} />] : []),
    ...(item.breaker ? [t(`tl.breaker.${item.breaker}`)] : []),
    ...(cooled ? [cooled.scope === 'until_credential_change' ? t('tl.cooled.until_credential_change') : cooled.until === null ? t('tl.cooled.open') : t(`tl.cooled.${cooled.scope}`, { at: untilWord(cooled.until, item.start) })] : []),
    ...(item.next && item.next !== 'answered' ? [t(`tl.next.${item.next}`)] : []),
  ]
  const spent = item.admission_wait_ms + (item.first_event_ms ?? 0) + item.generation_ms
  return (
    <Row
      at={item.start}
      what={
        <span className="my-tl__name">
          {t('tl.attempt', { n: item.seq })}
          <span aria-hidden="true">·</span>
          <Account id={item.account} />
        </span>
      }
      sub={dotted([...(item.model !== null && item.model !== call.model ? [<Model key="model" name={item.model} />] : []), ...times])}
      length={spent > 0 ? dur(spent) : null}
    >
      <Badge tone={failed ? (item.next === 'ended' ? 'red' : 'amber') : 'gray'}>
        {item.status}
        <span>{word}</span>
      </Badge>
      {after.length > 0 ? <span className="my-tl__sub">{dotted(after)}</span> : null}
    </Row>
  )
}

function WaitRow({ item }: { item: Wait }) {
  const { t, i18n } = useTranslation(NS)
  return (
    <Row at={item.start} what={t(`tl.stage.${item.stage}`)} length={item.duration_ms === null ? t('tl.ongoing') : fmtWaitParts(item.duration_ms, i18n.language, { tenths: true })}>
      <Account id={item.account} />
    </Row>
  )
}
