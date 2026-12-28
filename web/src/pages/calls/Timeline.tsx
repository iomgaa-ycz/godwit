import { Check, ChevronRight, Minus, X } from 'lucide-react'
import { useId, useMemo, useState, type CSSProperties, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { MidName } from '../../components/data/names'
import { outcomeKey, whyOf } from '../../components/data/Outcome'
import { useWidth } from '../../components/data/useWidth'
import { AppLinkTo } from '../../components/ui/app-link'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { Hint } from '../../components/ui/hint'
import { Panel } from '../../components/ui/panel'
import { rowPress } from '../../components/ui/row-press'
import type { CallDetail } from '../../data'
import { failureWord, isQueueWait, omittedOf } from '../../data/views/call'
import { accountLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { Cost, LOOKS } from './Cost'
import { NS } from './i18n'
import { barsIn, BESIDE, between, labelsIn, sideOf, textWidth, type Box } from './lane'
import { Joined, Now } from './Now'
import { stretchesOf, type Stretch } from './phases'
import { axisOf, axisTicks, endOf, numbersOf, stepsOf, timeOf, type AttemptStep, type Axis, type SkipStep, type Step, type WaitStep } from './steps'
import { OneTry, Tries } from './Tries'
import { clockOf, spanText, useLength } from './words'

/** The dot a row has on the rail, in the colour of its bar. */
const NODES = {
  skip: 'calls-tl__node calls-tl__node--skip',
  wait: 'calls-tl__node calls-tl__node--wait',
  queue: 'calls-tl__node calls-tl__node--queue',
  failed: 'calls-tl__node calls-tl__node--failed',
  final: 'calls-tl__node calls-tl__node--final',
  answered: 'calls-tl__node calls-tl__node--answered',
  live: 'calls-tl__node calls-tl__node--live',
  stopped: 'calls-tl__node calls-tl__node--stopped',
  good: 'calls-tl__node calls-tl__node--end calls-tl__node--good',
  bad: 'calls-tl__node calls-tl__node--end calls-tl__node--bad',
  plain: 'calls-tl__node calls-tl__node--end calls-tl__node--plain',
} as const
type NodeKind = keyof typeof NODES
const ENDS = { good: Check, bad: X, plain: Minus } as const

/** What a row draws on: the axis, the width of the lane in pixels, the marks of round times behind it. */
interface Lane {
  axis: Axis
  width: number
  grid: ReactNode
}

const boxesOf = (lane: Lane, spans: readonly { from: number; to: number }[]): Box[] => barsIn(spans.map((s) => ({ from: lane.axis.at(s.from), to: lane.axis.at(s.to) })), lane.width)

/**
 * The call's path as a waterfall on one time axis, under the bar of what its
 * time went into, whose key names the colours of both. A row per attempt says
 * what came of it and what the gateway did next; the waits, the queues and the
 * accounts passed over stand between them on one rail, and it ends with what
 * the caller was given. A row opens to what the record kept of the attempt.
 * Long waits are folded, so that a short attempt stays a bar; the reader can
 * switch to true scale.
 */
export function Timeline({ call }: { call: CallDetail }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const steps = useMemo(() => (call.detail_available ? stepsOf(call) : []), [call])
  const from = timeOf(call.started_at) ?? 0
  const to = endOf(call)
  // As measured: from its two times, each cut to the millisecond, it can come out one more.
  const whole = spanText(call.duration_ms, lang)
  const marks = steps.filter((s) => s.kind !== 'skip' && s.span !== null).length
  const [real, setReal] = useState(false)
  // One stretch alone has no short one beside it to be folded for.
  const bent = useMemo(() => axisOf(from, to, steps, marks < 2), [from, to, steps, marks])
  const axis = useMemo(() => (real ? axisOf(from, to, steps, true) : bent), [real, bent, from, to, steps])
  const [measured, width] = useWidth<HTMLSpanElement>(560)
  const [open, setOpen] = useState<ReadonlySet<string>>(() => {
    const attempts = steps.filter((s) => s.kind === 'attempt')
    return new Set(attempts.length === 1 ? [attempts[0].key] : [])
  })
  const toggle = (key: string) => {
    const next = new Set(open)
    if (!next.delete(key)) next.add(key)
    setOpen(next)
  }

  const drawn = to - from >= 50 && marks > 0
  const last = call.ended_at === null ? t('tl.now') : whole
  const ticks = drawn && !axis.cuts ? labelsIn(axisTicks(to - from).map((v) => ({ key: v, at: axis.at(from + v) * width, text: spanText(v, lang) })), last, width) : []
  const omitted = omittedOf(call)
  const kept = call.detail_available && call.attempt_path !== null
  const lane: Lane = { axis, width, grid: ticks.map((v) => <span key={v.key} className="calls-tl__line" style={{ left: v.at }} />) }

  return (
    <Panel flush className="calls-tl-panel">
      {call.ended_at === null ? <Now call={call} /> : null}
      <Cost call={call} steps={steps} from={from} to={to}>
        {drawn && bent.cuts ? (
          <Button variant="secondary" size="xs" onClick={() => setReal(!real)}>
            {t(real ? 'tl.fold' : 'tl.real')}
          </Button>
        ) : null}
      </Cost>
      {steps.length > 0 || call.ended_at !== null ? (
        <div className={drawn ? 'calls-tlw' : 'calls-tlw is-bare'}>
          <div className="calls-tl__head" aria-hidden="true">
            <span className="calls-tl__name">{t('tl.step')}</span>
            <span className="calls-tl__axis" ref={measured}>
              <span className="calls-tl__tick is-first">0</span>
              {ticks.map((v) => (
                <span key={v.key} className="calls-tl__tick" style={{ left: v.at }}>
                  {v.text}
                </span>
              ))}
              <span className="calls-tl__tick is-end">{last}</span>
            </span>
            <span className="calls-tl__dur">{t('tl.length')}</span>
            <span>{t('tl.result')}</span>
          </div>
          <ol className="calls-tl" aria-label={t('tl.label')}>
            {steps.map((s, i) =>
              s.kind === 'attempt' ? (
                <AttemptRow key={s.key} step={s} after={steps[i + 1]} call={call} lane={lane} start={from} open={open.has(s.key)} onToggle={() => toggle(s.key)} />
              ) : s.kind === 'wait' ? (
                <WaitRow key={s.key} step={s} after={steps.slice(i + 1).find((x) => x.kind === 'attempt' || (x.kind === 'wait' && !isQueueWait(x.item.stage)))} lane={lane} start={from} />
              ) : (
                <SkipRow key={s.key} step={s} grid={lane.grid} start={from} />
              ),
            )}
            {call.ended_at === null ? null : <EndRow call={call} drawn={drawn} at={clockOf(to, from, lang)} whole={whole} />}
          </ol>
        </div>
      ) : null}
      {omitted || !kept ? (
        <div className="calls-tl__notes">
          {kept ? null : <p>{t('noDetail')}</p>}
          {omitted ? <p>{t('omitted', { attempts: omitted.attempts, waits: omitted.waits, skips: omitted.skips })}</p> : null}
        </div>
      ) : null}
    </Panel>
  )
}

/** The cells every row has: its dot on the rail, the step, its place on the axis, its length, what came of it over what the gateway did next, the opener. */
function Cells({ node, what, sub, track, length, why, got, next, opener }: { node: NodeKind; what: ReactNode; sub?: ReactNode; track?: ReactNode; length?: ReactNode; why?: string; got?: ReactNode; next?: ReactNode[]; opener?: ReactNode }) {
  const Icon = node === 'good' || node === 'bad' || node === 'plain' ? ENDS[node] : null
  return (
    <>
      <span className="calls-tl__rail" aria-hidden="true">
        <span className={NODES[node]}>{Icon ? <Icon size={10} strokeWidth={3.5} /> : null}</span>
      </span>
      <span className="calls-tl__step">
        <span className="calls-tl__what">{what}</span>
        {sub ? <span className="calls-tl__sub">{sub}</span> : null}
      </span>
      <span className="calls-tl__track">{track}</span>
      <span className="calls-tl__dur" title={why}>
        {length}
      </span>
      <span className="calls-tl__result">
        {got ? <span className="calls-tl__got">{got}</span> : null}
        {next && next.length > 0 ? (
          <span className="calls-tl__next">
            <span aria-hidden="true">→</span>
            <span className="calls-tl__go">
              <Joined parts={next} />
            </span>
          </span>
        ) : null}
      </span>
      <span className="calls-tl__chev">{opener}</span>
    </>
  )
}

/** An attempt on the axis: one colour, or two where its first token came. Its end fades where the record does not give it, or where it is still going. */
function Bar({ box, stretches, live = false }: { box: Box; stretches: readonly Stretch[]; live?: boolean }) {
  return (
    <span className={live || stretches.at(-1)?.exact === false ? 'tbar is-open-ended' : 'tbar'} style={box}>
      {stretches.map((s) => (
        <span key={s.phase} className={LOOKS[s.final ? 'final' : s.phase]} style={{ flexGrow: Math.max(1, s.to - s.from) }} />
      ))}
    </span>
  )
}

/** Words beside a mark, on the side that has room for them. They say again what the row says, for the eye. */
function Beside({ mark, lane, text }: { mark: Box; lane: Lane; text: string }) {
  const side = sideOf(mark, text, lane.width)
  if (side === null) return null
  return (
    <span className="tnote" style={side === 'after' ? { left: mark.left + mark.width + BESIDE } : { right: lane.width - mark.left + BESIDE }} aria-hidden="true">
      {text}
    </span>
  )
}

/** What a dashed line may say of itself; `folded` with the dots that stand for the time cut out of the axis. */
interface Capsule {
  text: string
  folded?: boolean
}
/** The first capsule that fits on the line with its own padding, its dots, and dashes on both sides. */
const capsuleOn = (box: Box, capsules: readonly Capsule[]): Capsule | undefined => capsules.find((c) => textWidth(c.text) + (c.folded ? 58 : 30) <= box.width)

/** A wait on the axis: dashes from its start to its end, and on them how long it was, as fully as fits. */
function Gap({ box, capsules }: { box: Box; capsules: readonly Capsule[] }) {
  const on = capsuleOn(box, capsules)
  return (
    <span className="tgap" style={box} aria-hidden="true">
      {on ? <span className={on.folded ? 'tgap__pill is-folded' : 'tgap__pill'}>{on.text}</span> : null}
    </span>
  )
}

/** A bar narrower than this has its length written beside it. */
const SHORT = 48

/** What the lane of an attempt row shows: its bars, the waits between them, and in words what cannot be read off the axis. */
function AttemptTrack({ step, lane }: { step: AttemptStep; lane: Lane }) {
  const { t, i18n } = useTranslation(NS)
  const lengthOf = useLength()
  const groups = stretchesOf(step)
  if (groups.length === 0) return lane.grid
  const boxes = boxesOf(lane, groups.map((g) => ({ from: g[0].from, to: g[g.length - 1].to })))
  const [first, last] = [boxes[0], boxes[boxes.length - 1]]
  const all = { left: first.left, width: last.left + last.width - first.left }
  const [token, writing] = groups[0].map((s) => spanText(s.to - s.from, i18n.language))
  return (
    <>
      {lane.grid}
      {step.waits.map((w) => {
        const i = groups.findLastIndex((g) => g[0].from <= w.from)
        const box = boxes[i] && boxes[i + 1] ? between(boxes[i], boxes[i + 1]) : null
        const length = lengthOf(w)
        return box ? <Gap key={w.from} box={box} capsules={[{ text: length, folded: lane.axis.cut(w) }, { text: length }]} /> : null
      })}
      {boxes.map((box, i) => (
        <Bar key={i} box={box} stretches={groups[i]} live={step.live} />
      ))}
      {writing ? (
        <span className="tunder" style={{ '--at': `${first.left}px` } as CSSProperties}>
          <span>{t('tl.split', { first: token, writing })}</span>
        </span>
      ) : all.width < SHORT && step.span ? (
        <Beside mark={all} lane={lane} text={lengthOf(step.span)} />
      ) : null}
    </>
  )
}

function AttemptRow({ step, after, call, lane, start, open, onToggle }: { step: AttemptStep; after: Step | undefined; call: CallDetail; lane: Lane; start: number; open: boolean; onToggle: () => void }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const lengthOf = useLength()
  const detail = useId()
  const { item, span, failed, last } = step
  const numbers = numbersOf(step)
  const name = numbers ? (numbers[0] === numbers[1] ? t('tl.attemptN', { n: numbers[0] }) : t('tl.attemptRange', { a: numbers[0], b: numbers[1] })) : step.count > 1 ? t('tl.runOf', { n: step.count }) : t('tl.attempt')
  const expandable = step.tries.length > 0 && !step.live
  const [account, ...others] = step.accounts
  const end = step.tries.at(-1)?.record
  const why = failureWord(item)
  const answered = !failed && !step.live && (end?.end ?? (item.next === 'answered' ? 'success' : null)) === 'success'
  // The last attempt of a call ends it by its record; where a wait came after it, the gateway went on.
  const go = item.next === 'ended' && after?.kind === 'wait' ? 'new_round' : item.next
  const next = [
    item.effect?.breaker ? t(`tl.breaker.${item.effect.breaker}`) : null,
    item.effect?.cooldown ? <Cooled key="cooled" cooldown={item.effect.cooldown} start={start} /> : null,
    go === null ? null : go === 'answered' ? (call.status === null ? null : t('tl.go.answered', { status: call.status })) : t(`tl.go.${go === 'next_candidate' && after?.kind === 'attempt' && after.accounts[0] === step.accounts.at(-1) ? 'next_model' : go}`),
  ].filter((x) => x !== null)
  const press = rowPress((e) => {
    if (!(e.target as HTMLElement).closest('.calls-tl__detail')) onToggle()
  })
  return (
    <li className={['calls-tl__row', expandable ? 'is-expandable' : '', open && expandable ? 'is-open' : ''].filter(Boolean).join(' ')} {...(expandable ? press : {})}>
      <Cells
        node={step.live ? 'live' : failed ? (last ? 'final' : 'failed') : answered ? 'answered' : 'stopped'}
        what={
          <>
            <span>{name}</span>
            {account ? (
              <>
                <span className="sep">·</span>
                <span className="calls-tl__acct" title={step.accounts.join(', ')}>
                  <AppLinkTo link={accountLink(account)} className="id-link">
                    <MidName name={account} />
                  </AppLinkTo>
                  {others.length > 0 ? <span className="calls-tl__more">{t('tl.others', { count: others.length, n: others.length, all: step.accounts.length })}</span> : null}
                </span>
              </>
            ) : null}
          </>
        }
        sub={
          <>
            {span ? <span className="mono">{clockOf(span.from, start, lang)}</span> : t('tl.noStart')}
            {item.model !== null && item.model !== call.model ? (
              <>
                <span className="sep">·</span>
                <span className={monoClass(item.model)}>{item.model}</span>
              </>
            ) : null}
          </>
        }
        track={<AttemptTrack step={step} lane={lane} />}
        length={lengthOf(span)}
        why={span && !span.exact ? t('tl.atMostWhy') : undefined}
        got={
          step.live ? (
            <Badge>{t('tl.answering')}</Badge>
          ) : failed ? (
            <>
              <Badge tone={last ? 'red' : 'amber'}>
                {item.status}
                {why ? <Hint text={t(`hint.${why}`)}>{t(`category.${why}`)}</Hint> : t('tl.failed')}
              </Badge>
              {last ? <span className="calls-tl__last">{t('part.final')}</span> : null}
            </>
          ) : (
            <>
              <Badge tone={answered ? 'green' : 'gray'}>
                {item.status}
                {answered ? t('tl.end.success') : end?.end ? t(`tl.end.${end.end}`) : t('tl.attempt')}
              </Badge>
              {end?.stop_reason ? t(`stop.${end.stop_reason}`, { defaultValue: end.stop_reason }) : null}
            </>
          )
        }
        next={next}
        opener={
          expandable ? (
            <button type="button" className="calls-tl__toggle" aria-expanded={open} aria-controls={detail} aria-label={t('tl.open', { step: name })} onClick={onToggle}>
              <ChevronRight size={14} strokeWidth={2} aria-hidden="true" />
            </button>
          ) : null
        }
      />
      {open && expandable ? (
        <div className="calls-tl__detail" id={detail}>
          {step.tries.length === 1 ? <OneTry {...step.tries[0]} /> : <Tries step={step} />}
        </div>
      ) : null}
    </li>
  )
}

type Cooldown = NonNullable<NonNullable<AttemptStep['item']['effect']>['cooldown']>

/** What the attempt's failure did to the account, with the time it is over. */
function Cooled({ cooldown, start }: { cooldown: Cooldown; start: number }) {
  const { t, i18n } = useTranslation(NS)
  const until = timeOf(cooldown.until)
  if (cooldown.scope !== 'until_credential_change' && until === null) return t('tl.cooled.open')
  return <Trans t={t} i18nKey={`tl.cooled.${cooldown.scope}`} values={{ at: until === null ? '' : clockOf(until, start, i18n.language) }} components={{ c: <span className="mono" /> }} />
}

/** A wait: in line for a place, a solid bar and what the place was; for a cooldown or between two rounds, a dashed line and what came of it. `after` is the attempt it led to, or a further wait before any. */
function WaitRow({ step, after, lane, start }: { step: WaitStep; after: Step | undefined; lane: Lane; start: number }) {
  const { t, i18n } = useTranslation(NS)
  const length = useLength()(step.span)
  const { item, span } = step
  const queue = isQueueWait(item.stage)
  const box = span ? boxesOf(lane, [span])[0] : null
  const round = after?.kind === 'attempt' ? after.tries[0]?.record.round : undefined
  const folded = span !== null && lane.axis.cut(span)
  const capsules: Capsule[] = [{ text: folded ? t('tl.folded', { dur: length }) : length, folded }, { text: length, folded }, { text: length }]
  const account = item.account === null ? null : <MidName name={item.account} />
  return (
    <li className="calls-tl__row calls-tl__pause">
      <Cells
        node={queue ? 'queue' : 'wait'}
        what={
          <span>
            {queue ? t('part.queue') : <Hint text={t(`tl.waitWhy.${item.stage}`)}>{t(`tl.waitFor.${item.stage}`)}</Hint>}
            {step.live ? ` · ${t('tl.waitOpen')}` : ''}
          </span>
        }
        sub={span ? <span className="mono">{clockOf(span.from, start, i18n.language)}</span> : null}
        track={
          <>
            {lane.grid}
            {box && span && queue ? <Bar box={box} stretches={[{ ...span, phase: 'queue' }]} live={step.live} /> : null}
            {box && !queue ? <Gap box={box} capsules={capsules} /> : null}
            {box && (queue ? box.width < SHORT : !capsuleOn(box, capsules)) ? <Beside mark={box} lane={lane} text={length} /> : null}
          </>
        }
        length={length}
        got={
          queue ? (
            <>
              <Badge tone="blue">{t(`tl.at.${item.stage}`)}</Badge>
              {account}
            </>
          ) : item.stage === 'quota_restore' ? (
            account
          ) : null
        }
        next={item.stage === 'continuation' ? [t('tl.go.continued')] : item.stage === 'round' && round !== undefined ? [t('tl.go.round', { n: round })] : undefined}
      />
    </li>
  )
}

function SkipRow({ step, grid, start }: { step: SkipStep; grid: ReactNode; start: number }) {
  const { t, i18n } = useTranslation(NS)
  const { item } = step
  const until = timeOf(item.until)
  const n = item.accounts.length || item.count
  return (
    <li className="calls-tl__row calls-tl__pause">
      <Cells
        node="skip"
        what={t('tl.skipN', { count: n, n })}
        sub={item.accounts.length > 0 ? <span className="mono calls-tl__names">{item.accounts.join(', ')}</span> : null}
        track={grid}
        got={
          <>
            <Badge>{t(`tl.skipWhy.${item.reason}`)}</Badge>
            {until === null ? null : (
              <span>
                <Trans t={t} i18nKey="tl.until" values={{ at: clockOf(until, start, i18n.language) }} components={{ c: <span className="mono" /> }} />
              </span>
            )}
          </>
        }
      />
    </li>
  )
}

/** The hand-back to the caller: at the end of the axis the status it was given and how the call ended, or beside the row's name where there is no axis. */
function EndRow({ call, drawn, at, whole }: { call: CallDetail; drawn: boolean; at: string; whole: string }) {
  const { t } = useTranslation(NS)
  const key = outcomeKey(call)
  const lost = key === 'not_recovered'
  const kind = lost ? 'bad' : key === 'first_try' || key === 'recovered' ? 'good' : 'plain'
  const reason = lost ? whyOf(call) : null
  const word = reason ? t(`reasonShort.${reason}`) : key === 'other' && call.outcome ? t(`outcome.${call.outcome}`) : t(`result.${key}`)
  const Icon = ENDS[kind]
  const badge = (
    <Badge tone={kind === 'good' ? 'green' : kind === 'bad' ? 'red' : 'gray'} size="md" icon={<Icon size={12} strokeWidth={2.5} aria-hidden="true" />}>
      {call.status}
      <span>{word}</span>
    </Badge>
  )
  const stop = call.stop !== null && call.stop !== 'answered' ? t(`stop.${call.stop}`) : null
  return (
    <li className={lost ? 'calls-tl__row calls-tl__end calls-tl__end--bad' : 'calls-tl__row calls-tl__end'}>
      <Cells
        node={kind}
        what={t('tl.handover')}
        sub={<span className="mono">{at}</span>}
        track={drawn ? <span className="calls-tl__out">{badge}</span> : null}
        length={whole}
        got={drawn ? (lost ? <span className="calls-tl__last">{t('result.not_recovered')}</span> : stop) : badge}
      />
    </li>
  )
}
