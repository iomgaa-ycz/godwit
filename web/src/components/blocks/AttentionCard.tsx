import { ChevronDown, ChevronUp } from 'lucide-react'
import { Fragment, useState, type ReactNode } from 'react'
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
  /** One sentence: what is wrong and what to do ("acct-13 凭据锁定，要重新登录"). */
  body: ReactNode
  /** One line under it in L2 (who is affected). */
  sub?: ReactNode
  /** The button that fixes it. */
  action?: ReactNode
  /** Only for what is past and was seen: a state that still holds stays until it is put right. `label` names the row after the button's own word, `tip` says when it comes back. */
  dismiss?: { label: string; tip: string; onPress: () => void }
}

/** A source of the card that could not be read: what it is, and the failed query to say why and to retry. */
export interface AttentionFailure {
  key: string
  what: ReactNode
  query: { isError: boolean; error: unknown; refetch?: () => unknown }
}

/** The card shows this many rows before "显示其余 N 项"; the rows come most urgent first. */
const SHOWN = 3

/**
 * "要你处理": only rendered when there is
 * something a person must do, or a source could not be read (so "nothing
 * here" is never a guess); with neither it renders nothing, not an empty
 * box. One row is one line with its title; more are cells side by side, each
 * a sentence with the fixing button right after it, or under it where the
 * cell has no room for both. A source that failed to read gets a cell of its
 * own with the reason and a retry, never folded away; only real rows are
 * counted.
 */
export function AttentionCard({
  rows,
  title,
  failures = [],
  variant = 'card',
}: {
  rows: AttentionRow[]
  title?: ReactNode
  failures?: AttentionFailure[]
  variant?: 'card' | 'editorial'
}) {
  const { t } = useTranslation()
  const [all, setAll] = useState(false)
  if (!rows.length && !failures.length) return null
  const more = rows.length - SHOWN
  const className =
    variant === 'editorial'
      ? 'attn attn--editorial'
      : rows.length + failures.length === 1
        ? 'attn attn--one'
        : 'attn'
  return (
    <section className={className} aria-label={t('attention.title')}>
      <header className="attn__head">
        <h2 className="attn__title">{title ?? t('attention.title')}</h2>
        {rows.length ? <Badge tone="red">{rows.length}</Badge> : null}
        {more > 0 ? (
          <Button variant="tertiary" size="xs" aria-expanded={all} onClick={() => setAll(!all)}>
            {all ? <ChevronUp size={14} strokeWidth={2} aria-hidden="true" /> : <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />}
            {all ? t('attention.less') : t('attention.more', { n: more, count: more })}
          </Button>
        ) : null}
      </header>
      <ul className="attn__list">
        {(all ? rows : rows.slice(0, SHOWN)).map((r) => (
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
    </section>
  )
}

const rank = (a: WireAccount): number => (Object.hasOwn(STATE_META, a.state) ? STATE_META[a.state].rank : 99)

/** The account rows of the card, from the accounts answer: one for each account that needs a person. */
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
