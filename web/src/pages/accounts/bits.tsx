import { Plus } from 'lucide-react'
import { Trans, useTranslation } from 'react-i18next'
import { AppLinkTo } from '../../components/ui/app-link'
import { buttonClass } from '../../components/ui/button'
import { plainLink } from '../../lib/links'
import { StateLabel } from '../../components/data/StateLabel'
import { CopyButton } from '../../components/ui/copy-button'
import { fmtClock, fmtCountdown } from '../../lib/format'
import { monoClass } from '../../lib/mono'
import { useLiveNow, type WireAccount } from '../../data'
import { stateWords } from '../../data/views/accounts'
import { accountsSnippet } from '../../data/views/rules'
import { Joined } from '../../components/ui/joined'
import { NS } from './i18n'
import type { ReactNode } from 'react'
import { Chip } from '../../components/ui/badge'

export function hostOf(url: string | null | undefined): string {
  if (!url) return ''
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

/** Countdowns for the short rests; a clock time for a used-up quota. */
const COUNTDOWN: ReadonlySet<string> = new Set(['cooling', 'half_open', 'breaker_open'])

/**
 * When an account comes back, as words: "13:12 后恢复" (live countdown) or
 * "10:02 恢复". A missing time says so for the states that recover by
 * themselves; a lock has no time. Null when there is nothing to say.
 */
export function useStateTime(a: Pick<WireAccount, 'state' | 'recovers_at'>): string | null {
  const { t } = useTranslation(NS)
  const now = useLiveNow()
  const resting = COUNTDOWN.has(a.state) || a.state === 'quota_exhausted'
  if (!resting) return null
  if (a.recovers_at === null) return t('list.unknownTime')
  const at = Date.parse(a.recovers_at)
  if (!Number.isFinite(at)) return t('list.unknownTime')
  return COUNTDOWN.has(a.state) ? t('common.recoversIn', { left: fmtCountdown(at - now) }) : t('common.recoversAt', { time: fmtClock(at) })
}

/**
 * The state word with when it ends ("额度耗尽 10:02 恢复"). A cooling that a
 * rate limit caused reads like its event: "被限流，冷却到 09:23".
 */
export function StateWithTime({ account, compact, align }: { account: Pick<WireAccount, 'state' | 'recovers_at' | 'state_reason'>; compact?: boolean; align?: boolean }) {
  const when = useStateTime(account)
  const words = stateWords(account)
  if (words.rateLimited) return <StateLabel state={account.state} reason={account.state_reason} until={account.recovers_at} compact={compact} align={align} />
  return <StateLabel state={account.state} reason={account.state_reason} suffix={when ?? undefined} compact={compact} align={align} />
}

/** The next free acct-NN. */
export function nextAccountId(ids: string[]): string {
  let n = 0
  for (const id of ids) {
    const m = /^acct-(\d+)$/.exec(id)
    if (m) n = Math.max(n, Number(m[1]))
  }
  return `acct-${String(n + 1).padStart(2, '0')}`
}

/** Whose account lists name an account. */
export function ListsNote({ lists }: { lists: readonly string[] }) {
  const { t } = useTranslation(NS)
  return <Trans t={t} i18nKey="pool.listsTip" components={{ m: <Joined items={lists.map((p) => <span key={p} className={monoClass(p)}>{p}</span>)} /> }} />
}

/** The next step after a new account, and where no project used one: one sentence and the snippet that keeps a project to it, to copy. */
export function ListNextStep({ id }: { id: string }) {
  const { t } = useTranslation(NS)
  const snippet = accountsSnippet([id])
  return (
    <div className="acct-next">
      <p className="acct-next__text">{t('lists.next')}</p>
      <div className="acct-next__code">
        <pre className="mono">{snippet}</pre>
        <CopyButton text={snippet} label={t('lists.copy')} />
      </div>
      <p className="acct-next__text">
        <Trans t={t} i18nKey="lists.merge" components={{ c: <span className="mono" /> }} />
      </p>
    </div>
  )
}

export function AddAccountAction() {
  const { t } = useTranslation(NS)
  return (
    <AppLinkTo link={plainLink('/accounts/new')} className={buttonClass('primary', 'sm')}>
      <Plus size={16} strokeWidth={2} aria-hidden="true" />
      {t('add')}
    </AppLinkTo>
  )
}

/** One source tag; `action` sits at its end. A tag longer than its place ends in an ellipsis and keeps its whole name in the title. */
export function TagChip({ tag, action }: { tag: string; action?: ReactNode }) {
  return (
    <Chip className="acct-tag" title={tag}>
      <span className="acct-tag__text">{tag}</span>
      {action}
    </Chip>
  )
}
