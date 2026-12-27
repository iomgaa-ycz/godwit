import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { blockKey, failedRoute, isHeld, retryHold } from '../../data'
import { asFailure } from '../../data/errors'
import { Button } from '../ui/button'
import { EmptyLine } from './EmptyLine'

type Failed = { isError: boolean; error: unknown; refetch?: () => unknown }

/**
 * The words of a failed read and the retry it may offer: a ban's retry lifts
 * the hold, a read that will not change on its own (the ledger off or failed,
 * a gateway that ran out of retries) reads again. A 400 is the console's own
 * fault; a development build also names the route and the code.
 */
function failureView(query: Failed, t: TFunction): { text: string; again: (() => void) | null; dev: string | null } {
  const key = blockKey(query.error)
  const held = isHeld(query.error) || key.startsWith('session.fault.')
  const retry = held || key === 'block.gateway' || key === 'block.ledger_unavailable' || key === 'block.ledger_failed'
  const f = asFailure(query.error)
  return {
    text: t(key, { defaultValue: t('data.failed') }),
    again: retry && (query.refetch || held) ? () => (held ? void retryHold() : void query.refetch?.()) : null,
    dev: import.meta.env.DEV && key === 'block.bad_request' ? `${failedRoute(query.error) ?? '?'} · ${f?.code ?? ''} · ${f?.status ?? ''}` : null,
  }
}

/**
 * What a block shows until its query answers: reading, or failed. A failure is worded from its code alone;
 * where a retry can help, the block offers one. `framed` puts the line in the panel the block will be, for a
 * block that brings its own, so the page does not jump when the answer comes. The words of a read come a moment
 * late, those of a failure at once.
 */
export function DataState({ query, framed }: { query: Failed; framed?: boolean }) {
  const { t } = useTranslation()
  const { text, again, dev } = query.isError ? failureView(query, t) : { text: t('data.loading'), again: null, dev: null }
  return (
    <EmptyLine
      framed={framed}
      late={!query.isError}
      action={
        again ? (
          <Button variant="secondary" size="xs" onClick={again}>
            {t('data.retry')}
          </Button>
        ) : undefined
      }
    >
      {text}
      {dev ? <span className="mono"> {dev}</span> : null}
    </EmptyLine>
  )
}

/**
 * A block that still shows an earlier answer: the words of a later read that failed, with the retry where one
 * helps. Nothing before any answer came (the block's own `DataState` says that) or while the last read answered.
 */
export function StaleNote({ query }: { query: Failed & { data?: unknown } }) {
  return query.data !== undefined && query.isError ? <DataState query={query} /> : null
}

/** The same in a table cell: the reason from the code, and the retry where one helps. */
export function CellError({ query }: { query: Failed }) {
  const { t } = useTranslation()
  const { text, again, dev } = failureView(query, t)
  return (
    <span className="set-cell-err">
      {text}
      {dev ? <span className="mono"> {dev}</span> : null}
      {again ? (
        <Button variant="secondary" size="xs" onClick={again}>
          {t('data.retry')}
        </Button>
      ) : null}
    </span>
  )
}
