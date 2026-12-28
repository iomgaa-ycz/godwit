import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { CallRow } from '../../data'
import { fmtBrief, fmtInt, fmtLatency, fmtWaitParts } from '../../lib/format'
import { openRescueDrawer } from '../blocks/rescueHost'
import { Button } from '../ui/button'
import { Peek } from '../ui/peek'

type Fact = 'switches' | 'retries' | 'queued' | 'waited'
type Counted = Pick<CallRow, 'attempts' | 'switches' | 'queued_ms' | 'waited_ms'> & Partial<Pick<CallRow, 'id' | 'process_start' | 'model' | 'project'>>

/** How many of the facts are written out; the rest are counted. */
const SHOWN = 2

/** What the gateway did for a call, the most telling first: what it tried again with, the longer of its waits, then what is left. Nothing for a call answered at its first try without a wait. */
function factsOf(c: Counted): { fact: Fact; n: number }[] {
  const tries = [{ fact: 'switches' as const, n: c.switches }, { fact: 'retries' as const, n: c.attempts - 1 - c.switches }].filter((x) => x.n > 0)
  const waits = [{ fact: 'waited' as const, n: c.waited_ms }, { fact: 'queued' as const, n: c.queued_ms }].filter((x) => x.n > 0).sort((a, b) => b.n - a.n)
  return [tries[0], waits[0], tries[1], waits[1]].filter((x) => x !== undefined)
}

/**
 * The way a call went as two small tags at most: "换号×3", "等上游 16m", "+1".
 * Pointing at them, or a press, gives every figure exact and says what the
 * waits were for. `none` stands for a call that went straight through.
 */
export function ProcessTags({ call, none = null }: { call: Counted; none?: ReactNode }) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const facts = factsOf(call)
  if (facts.length === 0) return none
  const isWait = (fact: Fact) => fact === 'queued' || fact === 'waited'
  const exact = (ms: number) => (ms < 1000 ? fmtLatency(ms) : fmtWaitParts(ms, lang, { tenths: true }))
  const times = (n: number) => t('process.times', { n: fmtInt(n, lang) })
  const had = (fact: Fact) => facts.find((x) => x.fact === fact)?.n
  const lines = [
    { key: 'attempts', value: times(call.attempts) },
    ...(['switches', 'retries', 'queued', 'waited'] as const).flatMap((fact) => {
      const n = had(fact)
      return n === undefined ? [] : [{ key: fact, value: isWait(fact) ? exact(n) : times(n) }]
    }),
  ]
  return (
    <Peek
      content={
        <div className="ulines">
          <dl className="ulines__list">
            {lines.map(({ key, value }) => (
              <div key={key} className="ulines__row">
                <dt>{t(`process.of.${key}`)}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
          {(['queued', 'waited'] as const).map((fact) =>
            had(fact) === undefined ? null : (
              <p key={fact} className="ulines__note">
                {t(`process.note.${fact}`)}
              </p>
            ),
          )}
          {call.id && call.process_start ? (
            <div style={{ marginTop: 8 }}>
              <Button
                variant="secondary"
                size="xs"
                onClick={(e) =>
                  openRescueDrawer({
                    id: call.id as string,
                    processStart: call.process_start as string,
                    model: call.model ?? undefined,
                    project: call.project,
                    sourceEl: e.currentTarget,
                  })
                }
              >
                {t('process.rescuePreview')}
              </Button>
            </div>
          ) : null}
        </div>
      }
    >
      <button type="button" className="peek proc">
        {facts.slice(0, SHOWN).map(({ fact, n }) => (
          <span key={fact} className="proc__tag">
            {isWait(fact) ? t(`process.tag.${fact}`, { dur: fmtBrief(n) }) : t(`process.tag.${fact}`, { count: n, n: fmtInt(n, lang) })}
          </span>
        ))}
        {facts.length > SHOWN ? <span className="proc__more">+{facts.length - SHOWN}</span> : null}
      </button>
    </Peek>
  )
}
