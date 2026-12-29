import { ArrowRight, Plus } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { AreaCurve } from '../../components/data/AreaCurve'
import { ProjectName, When } from '../../components/data/names'
import { OutcomeWord } from '../../components/data/Outcome'
import { UsageTotal, useFormatTokenFigure } from '../../components/data/Usage'
import { AppLinkTo } from '../../components/ui/app-link'
import { Chip } from '../../components/ui/badge'
import { buttonClass } from '../../components/ui/button'
import { Na, PageHeader } from '../../components/ui/page'
import { toMyCallsQuery, toMyStatsQuery, useMyCalls, useMyCallsStats, useMyKeys, useMySources, type MyCallRow, type MyCallsStatsAnswer } from '../../data'
import { fillBuckets } from '../../data/views/stats'
import { fmtInt, fmtShare } from '../../lib/format'
import { myCallLink, myCallsLink, myKeysLink, myProjectsLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { usageView, type Figure } from '../../lib/usage'
import { useCapabilityState, useHasFeature, useHasPermission } from '../../runtime'
import { Connect } from './connect'
import { MAX_ACTIVE_KEYS, useOwnLedger, useOwnLoad } from './data'
import { NS } from './i18n'
import { OwnModels, ownModels } from './models'
import { Account, BlockHead, Model, useLasted } from './parts'
import './my.css'

/** The user's own usage of seven days: the curve, and what went to the personal project against the shared ones. */
function OwnUsage({ ledger, answer, query }: { ledger: boolean; answer: MyCallsStatsAnswer | undefined; query: ReturnType<typeof useMyCallsStats> }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const tokens = useFormatTokenFigure()
  const username = useCapabilityState()?.actor?.username
  const buckets = useMemo(() => (answer ? fillBuckets(answer.window, answer.bucket_ms, answer.buckets) : []), [answer])
  const groups = answer?.groups ?? []
  const isOwn = (key: string) => (username ? key === `~${username}` : key.startsWith('~'))
  const named = groups.filter((g) => g.key !== null && g.key !== 'none')
  const nameless = groups.filter((g) => g.key === null || g.key === 'none').reduce((n, g) => n + g.calls, 0)
  const sides = [named.filter((g) => isOwn(g.key as string)), named.filter((g) => !isOwn(g.key as string))]
  const used = sides.map((side) =>
    side.reduce<Figure & { partial: boolean }>(
      (sum, g) => {
        const total = usageView(g.usage).total
        return total ? { value: sum.value + total.value, estimated: sum.estimated || total.estimated, partial: sum.partial || total.partial } : sum
      },
      { value: 0, estimated: false, partial: false },
    ),
  )
  const byToken = used[0].value + used[1].value > 0
  const values = byToken ? used.map((u) => u.value) : sides.map((side) => side.reduce((n, g) => n + g.calls, 0))
  const all = values[0] + values[1]
  const legend = [
    { key: 'own', look: 'sharebar__seg--0', name: username ? `~${username}` : t('origin.personal') },
    { key: 'shared', look: 'sharebar__seg--2', name: t('usage.shared') },
  ].map((side, i) => ({ ...side, share: all > 0 ? values[i] / all : 0, value: byToken ? tokens(used[i]) : fmtInt(values[i], lang) }))
  return (
    <section className="my-block" aria-label={t('usage.title')}>
      <BlockHead title={t('usage.title')}>
        <AppLinkTo link={myProjectsLink()} className="link">
          {t('usage.all')}
        </AppLinkTo>
      </BlockHead>
      {!ledger ? (
        <p className="my-note">{t('ledgerOff')}</p>
      ) : answer === undefined ? (
        <DataState query={query} />
      ) : answer.total.calls === 0 ? (
        <p className="my-note">{t('recent.none')}</p>
      ) : (
        <>
          <StaleNote query={query} />
          <AreaCurve buckets={buckets} height={150} label={t('usage.curve')} />
          {all > 0 ? (
            <div className="sharebar">
              <div className="sharebar__head">
                <span className="sharebar__title">{t('usage.share')}</span>
              </div>
              <div className="sharebar__track" aria-hidden="true">
                {legend.map((s) => (s.share > 0 ? <span key={s.key} className={`sharebar__seg ${s.look}`} style={{ width: `${s.share * 100}%` }} /> : null))}
              </div>
              <ul className="sharebar__legend">
                {legend.map((s) => (
                  <li key={s.key} className="sharebar__item">
                    <span className={`sharebar__swatch ${s.look}`} aria-hidden="true" />
                    <span className="sharebar__name">{s.name}</span>
                    <span className="sharebar__val tnum">{s.value}</span>
                    <span className="sharebar__pct tnum">{fmtShare(s.share)}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
          {nameless > 0 ? (
            <AppLinkTo link={myCallsLink({ project: 'none', period: '7d' })} className="my-quiet tnum">
              {t('usage.noProject', { count: nameless, n: fmtInt(nameless, lang) })}
            </AppLinkTo>
          ) : null}
        </>
      )}
    </section>
  )
}

function RecentCall({ call }: { call: MyCallRow }) {
  const { t } = useTranslation(NS)
  const lasted = useLasted()
  const tokens = useFormatTokenFigure()
  const used = usageView(call.usage).total
  return (
    <li>
      <AppLinkTo link={myCallLink(call.id, call.process_start)} className="my-call" title={t('recent.open', { id: call.id })}>
        <span className="my-call__when">
          <When t={Date.parse(call.started_at)} />
        </span>
        <span className="my-call__what">
          <Model name={call.model} />
          <span className="my-call__sub">
            <ProjectName project={call.project} link={false} />
            <span aria-hidden="true">·</span>
            <Account id={call.account} />
          </span>
        </span>
        <span className="my-call__outcome">
          <OutcomeWord call={call} />
        </span>
        <span className="my-call__sums tnum">
          <span>{lasted(call)}</span>
          <span className="my-call__sub">{used ? tokens(used) : <Na label={t('usage.none')} />}</span>
        </span>
      </AppLinkTo>
    </li>
  )
}

function Recent({ ledger }: { ledger: boolean }) {
  const { t } = useTranslation(NS)
  const calls = useMyCalls(toMyCallsQuery({ period: '7d', limit: 6 }), { enabled: ledger, every: 15_000 })
  return (
    <section className="my-block" aria-label={t('recent.title')}>
      <BlockHead title={t('recent.title')}>
        {ledger ? (
          <AppLinkTo link={myCallsLink()} className="link">
            {t('recent.all')}
          </AppLinkTo>
        ) : null}
      </BlockHead>
      {!ledger ? (
        <p className="my-note">{t('ledgerOff')}</p>
      ) : calls.data === undefined ? (
        <DataState query={calls} />
      ) : calls.data.rows.length === 0 ? (
        <p className="my-note">{t('recent.none')}</p>
      ) : (
        <>
          <StaleNote query={calls} />
          <ul className="my-calls">
            {calls.data.rows.map((c) => (
              <RecentCall key={`${c.id}@${c.process_start}`} call={c} />
            ))}
          </ul>
        </>
      )}
    </section>
  )
}

/** How many of the user's keys the home page names. */
const SHOWN_KEYS = 5

function OwnKeys() {
  const { t, i18n } = useTranslation(NS)
  const keys = useMyKeys({ include_archived: false })
  const active = (keys.data?.keys ?? []).filter((k) => k.status === 'active')
  const top = [...active.filter((k) => k.parent_id === null), ...active.filter((k) => k.parent_id !== null)].slice(0, SHOWN_KEYS)
  const full = active.length >= MAX_ACTIVE_KEYS
  const canIssue = useHasFeature('team')
  return (
    <section className="my-block" aria-label={t('mykeys.title')}>
      <BlockHead title={t('mykeys.title')}>
        <AppLinkTo link={myKeysLink()} className="link">
          {t('mykeys.all')}
        </AppLinkTo>
      </BlockHead>
      {keys.data === undefined ? (
        <DataState query={keys} />
      ) : (
        <>
          <StaleNote query={keys} />
          <div className="my-quota">
            <span className="my-quota__num tnum">
              {`${fmtInt(active.length, i18n.language)} / ${MAX_ACTIVE_KEYS}`}
            </span>
            <span className="my-note">{t('mykeys.active')}</span>
            {canIssue ? (
              <span className="my-quota__act">
                <BrowserOnly>{t('browserOnly')}</BrowserOnly>
                {full ? null : (
                  <AppLinkTo link={myKeysLink()} state={{ create: true }} className={buttonClass('secondary', 'sm')}>
                    <Plus size={14} strokeWidth={2} aria-hidden="true" />
                    {t('mykeys.create')}
                  </AppLinkTo>
                )}
              </span>
            ) : null}
          </div>
          {canIssue ? null : <p className="my-note">{t('keys.storeOff')}</p>}
          {full ? <p className="my-note">{t('keys.full', { max: MAX_ACTIVE_KEYS })}</p> : null}
          {top.length === 0 ? (
            <p className="my-note">{t('mykeys.none')}</p>
          ) : (
            <ul className="my-keys">
              {top.map((k) => (
                <li key={k.id}>
                  <AppLinkTo link={myKeysLink(k.id)} className="my-key">
                    <span className={['my-key__name', monoClass(k.name)].filter(Boolean).join(' ')}>{k.name}</span>
                    {k.parent_id === null ? null : <Chip mono={false}>{t('mykeys.child')}</Chip>}
                    <ArrowRight className="my-key__go" size={14} strokeWidth={2} aria-hidden="true" />
                  </AppLinkTo>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}

/**
 * `/my` 工作台: what the user may call and how it went for them, how to connect
 * a tool, and what they used. Every figure is the user's own; the accounts are
 * those granted to them, never the pool.
 */
export default function MyHomePage() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const ledger = useOwnLedger()
  const canKeys = useHasPermission('keys.manage_own')
  const sources = useMySources({ every: 15_000 })
  const day = useOwnLoad(ledger)
  const week = useMyCallsStats(toMyStatsQuery({ period: '7d', dimension: 'project' }), { enabled: ledger })
  const list = sources.data?.sources
  const models = useMemo(() => ownModels(list ?? []), [list])
  const callable = models.filter((m) => m.callable > 0).length
  const total = week.data?.total

  return (
    <div className="page my-home">
      <PageHeader title={t('nav.my')} />
      <section className="my-models" aria-label={t('models.title')}>
        <div className="my-head">
          <h2 className="my-head__title">{t('models.title')}</h2>
          <dl className="my-sums">
            <div>
              <dt>{t('models.callable')}</dt>
              <dd className="tnum">{list === undefined ? <Na /> : `${fmtInt(callable, lang)} / ${fmtInt(models.length, lang)}`}</dd>
            </div>
            {ledger ? (
              <>
                <div>
                  <dt>{t('models.requests')}</dt>
                  <dd className="tnum">{total ? fmtInt(total.calls, lang) : <Na />}</dd>
                </div>
                <div>
                  <dt>{t('models.usage')}</dt>
                  <dd className="tnum">{total ? <UsageTotal usage={total.usage} /> : <Na />}</dd>
                </div>
              </>
            ) : null}
          </dl>
        </div>
        <StaleNote query={sources} />
        {ledger && day.query.isError ? <DataState query={day.query} /> : null}
        {list === undefined ? <DataState query={sources} framed /> : models.length === 0 ? <p className="my-note">{t('models.none')}</p> : <OwnModels models={models} load={day.load} ledger={ledger} />}
      </section>
      <div className="my-pair my-pair--connect">
        {canKeys ? <Connect sources={list ?? []} /> : null}
        <OwnUsage ledger={ledger} answer={week.data} query={week} />
      </div>
      <div className="my-pair">
        <Recent ledger={ledger} />
        {canKeys ? <OwnKeys /> : null}
      </div>
    </div>
  )
}
