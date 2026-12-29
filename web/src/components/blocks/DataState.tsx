import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { blockKey, failedRoute, isHeld, retryHold } from '../../data'
import { asFailure } from '../../data/errors'
import { Button } from '../ui/button'
import { EmptyLine } from './EmptyLine'

type Failed = { isError: boolean; error: unknown; refetch?: () => unknown }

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

export function StaleNote({ query }: { query: Failed & { data?: unknown } }) {
  return query.data !== undefined && query.isError ? <DataState query={query} /> : null
}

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
