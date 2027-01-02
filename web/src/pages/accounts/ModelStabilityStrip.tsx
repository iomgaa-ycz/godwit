import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { fmtInt } from '../../lib/format'
import type { CallsWindow, PoolEvent, WireAccount, WireCallsStats } from '../../data'
import { bucketOf, modelKey } from '../../data/views/accounts'
import { spansOn } from '../../data/views/events'
import { subtractRefusedBuckets } from '../../data/views/stats'
import { hoursOf, SHADES, type Hour } from '../../data/views/strip'
import { Tooltip } from '../../components/ui/tooltip'
import { NS } from './i18n'

const HOURS = 24
const CHANNEL_RANK: Record<string, number> = { cooldown: 1, breaker: 2, credential: 3 }

export interface ModelCoverage {
  id: string
  key: string
  display: string
  accounts: WireAccount[]
  callable: number
  normal: number
}

function shadeOf(calls: number): 0 | 1 | 2 | 3 {
  if (calls <= 0) return 0
  if (calls >= SHADES[2]) return 3
  if (calls >= SHADES[1]) return 2
  return 1
}

function lookOf(h: Hour): string {
  return ['band__hour', `band__hour--${h.state === 'active' ? `on-${h.shade}` : h.state}`, h.lost > 0 ? 'has-lost' : ''].filter(Boolean).join(' ')
}

export function buildModelCoverages(accounts: readonly WireAccount[], order: readonly string[]): ModelCoverage[] {
  const map = new Map<string, ModelCoverage>()
  const preferred = new Map<string, string>()
  for (const name of order) {
    const k = modelKey(name)
    if (!preferred.has(k)) preferred.set(k, name)
  }
  for (const a of accounts) {
    const seen = new Set<string>()
    for (const raw of a.models) {
      const k = modelKey(raw)
      if (seen.has(k)) continue
      seen.add(k)
      let entry = map.get(k)
      if (!entry) {
        entry = { id: `model:${k}`, key: k, display: preferred.get(k) ?? raw, accounts: [], callable: 0, normal: 0 }
        map.set(k, entry)
      }
      entry.accounts.push(a)
      if (a.callable) entry.callable++
      if (bucketOf(a) === 'normal') entry.normal++
    }
  }
  const orderKeys = order.map(modelKey)
  return [...map.values()].sort((a, b) => {
    const ia = orderKeys.indexOf(a.key)
    const ib = orderKeys.indexOf(b.key)
    if (ia !== -1 && ib !== -1) return ia - ib
    if (ia !== -1) return -1
    if (ib !== -1) return 1
    return a.key.localeCompare(b.key)
  })
}

export function computeModelHours(
  accounts: readonly WireAccount[],
  events: readonly PoolEvent[] | undefined,
  window: Pick<CallsWindow, 'from' | 'to' | 'requested_from'>,
  modelStats: Pick<WireCallsStats, 'window' | 'bucket_ms' | 'groups'> | undefined,
  refusedStats: Pick<WireCallsStats, 'groups'> | undefined,
  normKey: string,
  eventsExpected = false,
): Hour[] {
  const target = modelKey(normKey)
  const eventsMissing = eventsExpected && events === undefined
  const perAcct = events ? accounts.map((a) => hoursOf(spansOn(events, a.id, window), window, null, HOURS)) : null
  const group = modelStats?.groups?.find((g) => g.key !== null && modelKey(g.key) === target)
  const refusedGroup = refusedStats?.groups?.find((g) => g.key !== null && modelKey(g.key) === target)
  const acceptedBuckets = group ? subtractRefusedBuckets(group.buckets ?? [], refusedGroup?.buckets) : []
  const callsHours = hoursOf([], window, modelStats ? { ...modelStats, buckets: acceptedBuckets } : null, HOURS)

  return callsHours.map((base, idx) => {
    if (perAcct) {
      const acctStates = perAcct.map((arr) => arr[idx]?.state ?? 'quiet')
      if (acctStates.length > 0 && acctStates.every((s) => s === 'none')) {
        return { ...base, state: 'none', shade: 0 }
      }
      if (acctStates.length > 0 && acctStates.every((s) => s === 'cooldown' || s === 'breaker' || s === 'credential')) {
        let worst: 'cooldown' | 'breaker' | 'credential' = 'cooldown'
        for (const s of acctStates) {
          if ((CHANNEL_RANK[s] ?? 0) > CHANNEL_RANK[worst]) {
            worst = s as 'cooldown' | 'breaker' | 'credential'
          }
        }
        return { ...base, state: worst, shade: 0 }
      }
    }
    if (eventsMissing) {
      return { ...base, state: base.state === 'none' ? 'none' : 'quiet', shade: 0 }
    }
    if (!modelStats) {
      return { ...base, state: base.state === 'none' ? 'none' : 'quiet', shade: 0 }
    }
    if (base.state === 'none') {
      return { ...base, state: 'none', shade: 0 }
    }
    const calls = base.calls ?? 0
    return {
      ...base,
      state: calls > 0 ? 'active' : 'idle',
      shade: shadeOf(calls),
    }
  })
}

export function ModelStabilityStrip({
  accounts,
  order,
  down,
  events,
  eventsExpected = false,
  window,
  modelStats,
  refusedStats,
  showBand = true,
  onSelectModel,
}: {
  accounts: readonly WireAccount[]
  order: readonly string[]
  down: ReadonlySet<string>
  events: readonly PoolEvent[] | undefined
  eventsExpected?: boolean
  window: Pick<CallsWindow, 'from' | 'to' | 'requested_from'> | undefined
  modelStats: Pick<WireCallsStats, 'window' | 'bucket_ms' | 'groups'> | undefined
  refusedStats?: Pick<WireCallsStats, 'groups'> | undefined
  showBand?: boolean
  onSelectModel: (id: string) => void
}) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const coverages = useMemo(() => buildModelCoverages(accounts, order), [accounts, order])

  if (coverages.length === 0) return null

  const effectiveWindow = window ?? modelStats?.window
  const eventsMissing = eventsExpected && events === undefined

  return (
    <section className="acct-mstrip" aria-label={t('editorial.modelStability')}>
      <div className="acct-mstrip__grid">
        {coverages.map((cov) => {
          const isDown = down.has(cov.id) || cov.callable === 0
          const active = cov.accounts.reduce((s, a) => s + a.admission.active, 0)
          const hasCap = cov.accounts.every((a) => a.limits.max_concurrency > 0)
          const cap = hasCap ? cov.accounts.reduce((s, a) => s + a.limits.max_concurrency, 0) : 0
          const hours =
            showBand && effectiveWindow
              ? computeModelHours(cov.accounts, events, effectiveWindow, modelStats, refusedStats, cov.key, eventsExpected)
              : null

          return (
            <button key={cov.id} type="button" className="acct-mcard" onClick={() => onSelectModel(cov.id)}>
              <div className="acct-mcard__head">
                <span className="acct-mcard__name mono">{cov.display}</span>
                <span className={isDown ? 'acct-mcard__avail tone-bad tnum' : 'acct-mcard__avail tnum'}>
                  {`${fmtInt(cov.normal, lang)} / ${fmtInt(cov.accounts.length, lang)}`}
                </span>
              </div>
              <div className="acct-mcard__meta tnum">
                <span>
                  {t('editorial.inFlightSlots')} {fmtInt(active, lang)} / {hasCap ? fmtInt(cap, lang) : t('list.unlimited')}
                </span>
              </div>
              {showBand ? (
                hours ? (
                  <Tooltip
                    content={
                      eventsMissing
                        ? `${cov.display} · ${t('statusUnavailable')}`
                        : `${cov.display} · ${t('editorial.modelStability')}`
                    }
                  >
                    <span className="band acct-mcard__band" aria-hidden="true">
                      {hours.map((h) => (
                        <span key={h.from} className={lookOf(h)} />
                      ))}
                    </span>
                  </Tooltip>
                ) : (
                  <span className="band acct-mcard__band" aria-hidden="true">
                    {Array.from({ length: HOURS }, (_, idx) => (
                      <span key={idx} className="band__hour band__hour--quiet" />
                    ))}
                  </span>
                )
              ) : null}
            </button>
          )
        })}
      </div>
    </section>
  )
}
