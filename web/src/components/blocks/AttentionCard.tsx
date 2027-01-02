import { ChevronDown, ChevronUp } from 'lucide-react'
import { Fragment, useState, type ReactNode, type Ref } from 'react'
import { useTranslation } from 'react-i18next'
import type { WireAccount, WirePreset } from '../../data'
import { extraOpsOf, meteringOf, primaryOf } from '../../data/views/accounts'
import { STATE_META } from '../data/meta'
import { AccountActionButton } from '../data/AccountAction'
import { AccountName, PresetName } from '../data/names'
import { StateLabel } from '../data/StateLabel'
import { Phrases } from '../events/parts'
import { Badge } from '../ui/badge'
import { Button } from '../ui/button'
import { Tooltip } from '../ui/tooltip'
import { CellError } from './DataState'

export interface AttentionRow {
  key: string
  body: ReactNode
  sub?: ReactNode
  action?: ReactNode
  dismiss?: { label: string; tip: string; onPress: () => void }
}

export interface AttentionFailure {
  key: string
  what: ReactNode
  query: { isError: boolean; error: unknown; refetch?: () => unknown }
}

const SHOWN = 3

export function AttentionCard({
  rows,
  title,
  failures = [],
  variant = 'card',
  headed = true,
  folds = true,
  listRef,
}: {
  rows: AttentionRow[]
  title?: ReactNode
  failures?: AttentionFailure[]
  variant?: 'card' | 'editorial'
  headed?: boolean
  folds?: boolean
  listRef?: Ref<HTMLUListElement>
}) {
  const { t } = useTranslation()
  const [all, setAll] = useState(false)
  if (!rows.length && !failures.length) return null
  const more = folds ? rows.length - SHOWN : 0
  const className =
    variant === 'editorial'
      ? 'attn attn--editorial'
      : rows.length + failures.length === 1
        ? 'attn attn--one'
        : 'attn'
  const fold =
    more > 0 ? (
      <Button variant="tertiary" size="xs" aria-expanded={all} onClick={() => setAll(!all)}>
        {all ? <ChevronUp size={14} strokeWidth={2} aria-hidden="true" /> : <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />}
        {all ? t('attention.less') : t('attention.more', { n: more, count: more })}
      </Button>
    ) : null
  return (
    <section className={className} aria-label={t('attention.title')}>
      {headed ? (
        <header className="attn__head">
          <h2 className="attn__title">{title ?? t('attention.title')}</h2>
          {rows.length ? <Badge tone="red">{rows.length}</Badge> : null}
          {fold}
        </header>
      ) : null}
      <ul ref={listRef} className="attn__list">
        {(all || !folds ? rows : rows.slice(0, SHOWN)).map((r) => (
          <li key={r.key} className="attn__row">
            <div className="attn__text">
              <div className="attn__body">{r.body}</div>
              {r.sub ? <div className="attn__sub">{r.sub}</div> : null}
            </div>
            {r.action || r.dismiss ? (
              <div className="attn__action">
                {r.action}
                {r.dismiss ? (
                  <Tooltip content={r.dismiss.tip}>
                    <Button variant="tertiary" size="sm" className="attn__dismiss" aria-label={r.dismiss.label} onClick={r.dismiss.onPress}>
                      {t('attention.dismiss')}
                    </Button>
                  </Tooltip>
                ) : null}
              </div>
            ) : null}
          </li>
        ))}
        {failures.map((f) => (
          <li key={`unread-${f.key}`} className="attn__row">
            <div className="attn__text">
              <div className="attn__body">
                {f.what}: <CellError query={f.query} />
              </div>
            </div>
          </li>
        ))}
      </ul>
      {headed ? null : fold}
    </section>
  )
}

const rank = (a: WireAccount): number => (Object.hasOwn(STATE_META, a.state) ? STATE_META[a.state].rank : 99)

export function accountRows(accounts: readonly WireAccount[], presets: ReadonlyMap<string, WirePreset>): AttentionRow[] {
  return accounts
    .filter((a) => a.needs_person)
    .sort((a, b) => rank(a) - rank(b) || a.id.localeCompare(b.id))
    .map((a) => {
      const preset = a.preset === null ? undefined : presets.get(a.preset)
      const entry = primaryOf(a, preset)
      const extra = extraOpsOf(a, preset)
      return {
        key: a.id,
        body: (
          <Phrases
            parts={[
              <AccountName key="id" id={a.id} />,
              ...(a.preset === null ? [] : [<PresetName key="preset" id={a.preset} read={preset} />]),
              <Fragment key="state">
                <StateLabel state={a.state} reason={a.state_reason} until={a.recovers_at} />
                {(meteringOf(a, presets) === 'none' ? [] : (a.quota?.balances ?? [])).map((b, i) => (
                  <Fragment key={`${b.currency}#${i}`}>
                    {' '}
                    <span className="attn__sum">
                      {b.currency} {b.total}
                    </span>
                  </Fragment>
                ))}
              </Fragment>,
            ]}
          />
        ),
        action: entry ? (
          <span className="acct-action">
            <AccountActionButton account={a} entry={entry} />
            <AccountActionButton account={a} entry={extra ? { ops: extra } : null} variant="secondary" />
          </span>
        ) : undefined,
      }
    })
}
