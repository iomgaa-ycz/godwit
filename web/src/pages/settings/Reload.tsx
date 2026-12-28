import { CircleX, RefreshCw } from 'lucide-react'
import type { TFunction } from 'i18next'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { Button } from '../../components/ui/button'
import { Disclosure } from '../../components/ui/disclosure'
import { Note } from '../../components/ui/note'
import { reloadConfig, useStatus, useWrite } from '../../data'
import { formatInstant } from '../../data/views/settings'
import { reasonWords, reloadFailure, reloadView, type ReloadItem, type ReloadView } from '../../data/views/reload'
import { useHasPermission } from '../../runtime'
import { NS } from './i18n'
import { Card } from './parts'

const noAccount = () => ''
const RESULTS = ['applied', 'invalid', 'refused', 'skipped', 'failed'] as const
/** Sources without a problem that are listed as they are; more of them fold. */
const QUIET_ROWS = 3

function Reason({ item }: { item: ReloadItem }) {
  const { t } = useTranslation(NS)
  const words = item.reason ?? reasonWords(null)
  if (!words) return null
  const line = words.line === null ? '' : ` (${t('reload.line', { n: words.line })})`
  return <span className="set-reload__reason">{(words.key ? t(`reload.reason.${words.key}`) : t('reload.unknownReason', { phrase: words.phrase })) + line}</span>
}

function Sources({ items }: { items: ReloadItem[] }) {
  const { t } = useTranslation(NS)
  return (
    <ul className="set-reload__list">
      {items.map((item) => (
        <li key={item.source} className={item.problem ? 'is-bad' : undefined}>
          <span className="mono set-reload__source">{item.source}</span>
          <span className="set-reload__result">{t(`reload.result.${item.result}`)}</span>
          <Reason item={item} />
        </li>
      ))}
    </ul>
  )
}

/** What the sources said, never as success unless every source applied and the watcher kept quiet. */
function verdictOf(view: ReloadView, t: TFunction): string {
  const counts = RESULTS.filter((r) => view.counts[r] > 0)
    .map((r) => `${t(`reload.result.${r}`)} ${view.counts[r]}`)
    .join(t('reload.sep'))
  const said = view.verdict === 'unchanged' ? t('reload.unchanged') : view.verdict === 'applied' ? t('reload.applied', { count: view.items.length }) : counts ? t('reload.attention', { counts }) : null
  return [said, view.watchErrors.length > 0 ? t('reload.watch', { count: view.watchErrors.length }) : null].filter(Boolean).join(t('reload.sep'))
}

/** The sources one by one: those with a problem first and open, the others folded once there are more than a few. */
function Outcome({ view }: { view: ReloadView }) {
  const { t } = useTranslation(NS)
  const bad = view.items.filter((i) => i.problem)
  const quiet = view.items.filter((i) => !i.problem)
  return (
    <>
      {bad.length > 0 ? <Sources items={bad} /> : null}
      {quiet.length > QUIET_ROWS ? (
        <Disclosure summary={t(bad.length > 0 ? 'reload.rest' : 'reload.all', { n: quiet.length })}>
          <Sources items={quiet} />
        </Disclosure>
      ) : quiet.length > 0 ? (
        <Sources items={quiet} />
      ) : null}
      {view.watchErrors.length > 0 ? (
        <div className="set-reload__watch">
          <span className="set-reload__label">{t('reload.watchTitle')}</span>
          <ul className="set-reload__list">
            {view.watchErrors.map((e, i) => (
              <li key={`${i}:${e}`} className="is-bad">
                <span className="mono set-reload__source">{e}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </>
  )
}

/**
 * The reload: how the last one ended and the button that asks for another, on
 * one line; under it only what needs reading. It tells of the request just
 * made, else of the latest one the gateway kept (`status.last_reload`).
 */
export function ReloadCard() {
  const { t, i18n } = useTranslation(NS)
  const canReload = useHasPermission('gateway.reload')
  const status = useStatus()
  const [run, state] = useWrite('reload', noAccount, reloadConfig)
  const last = status.data?.last_reload ?? null
  const answer = state.result
  const shown = answer ?? last
  const view = shown ? reloadView(shown) : null
  const failure = state.error === null ? null : reloadFailure(state.failure)
  const bad = view !== null && (view.watchErrors.length > 0 || view.items.some((i) => i.problem))
  const when = answer ? t('reload.just') : last ? t('reload.last', { time: formatInstant(last.at, i18n.language) }) : ''
  const blocks: ReactNode[] = [
    failure?.kind === 'unknown' ? (
      <Note
        key="failure"
        tone="warning"
        action={
          <Button variant="secondary" size="xs" onClick={() => void status.refetch()}>
            {t('reload.check')}
          </Button>
        }
      >
        <strong>{t('reload.unknownResult')}</strong> {t(`reload.cause.${failure.cause}`)}
      </Note>
    ) : failure ? (
      <Note key="failure" tone="error">
        {t('reload.refused')}
      </Note>
    ) : null,
    !answer && status.data && status.isError ? <StaleNote key="stale" query={status} /> : null,
    view && (view.items.length > 0 || view.watchErrors.length > 0) ? <Outcome key="outcome" view={view} /> : null,
    !shown && !status.data ? <DataState key="state" query={status} /> : null,
  ].filter(Boolean)
  return (
    <Card
      id="set-reload"
      title={t('reload.title')}
      sub={
        view ? (
          <span className={bad ? 'panel__sub set-reload__lead is-bad' : 'panel__sub set-reload__lead'}>
            {bad ? <CircleX size={14} strokeWidth={2} aria-hidden="true" /> : null}
            <span>{`${when}${t('reload.after')}${verdictOf(view, t)}`}</span>
          </span>
        ) : status.data ? (
          <span className="panel__sub">{t('reload.never')}</span>
        ) : null
      }
      actions={
        canReload ? (
          <Button variant="secondary" size="sm" onClick={() => void run()} disabled={state.pending}>
            <RefreshCw size={14} strokeWidth={2} aria-hidden="true" className={state.pending ? 'spin' : undefined} />
            {state.pending ? t('reload.busy') : t('reload.button')}
          </Button>
        ) : undefined
      }
    >
      {blocks.length > 0 ? <div className="panel__body set-reload">{blocks}</div> : null}
    </Card>
  )
}
