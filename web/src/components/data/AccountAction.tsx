import { ExternalLink } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { accountEditLink } from '../../lib/links'
import { useStore } from '../../lib/store'
import { useQueryClient, type QueryKey } from '@tanstack/react-query'
import { checkKeys, clearCooldown, restoreQuota, useWrite, type WireAccount } from '../../data'
import { capsHasPermission } from '../../data/contract'
import { accountKey } from '../../data/views/writes'
import { failureCode } from '../../data/errors'
import type { Manual, Ops } from '../../data/views/accounts'
import { AppLinkTo } from '../ui/app-link'
import { Button, buttonClass, type ButtonSize, type ButtonVariant } from '../ui/button'
import { useCapabilityState, useHasPermission } from '../../runtime'
import { CodexLoginDialog } from './CodexLogin'
import { NS_DATA } from './i18n'
import { closeCodexLogin, loginStore, openCodexLogin } from './loginHost'
import { MeterCell } from './QuotaMeter'

/**
 * The login dialog lives in the shell, not in the form that opened it: a
 * finished login makes the account appear and the form leaves. A session that
 * ends takes any open dialog, and the proxy typed in it, along; so does the
 * form that opened it going away before the login began.
 */
export { closeCodexLogin, openCodexLogin }

/** Mounted once in AppShell. */
export function CodexLoginHost() {
  const init = useStore(loginStore)
  const caps = useCapabilityState()
  const revoked = caps !== null && !capsHasPermission(caps, 'accounts.manage')
  useEffect(() => {
    if (revoked && init) closeCodexLogin()
  }, [revoked, init])
  if (revoked) return null
  return init ? <CodexLoginDialog key={init.body.account} init={init} onClose={closeCodexLogin} /> : null
}

type Entry = { manual: Manual } | { ops: Ops }

const acctOf = (id: string): string => id
const clearFn = (id: string) => clearCooldown(id)
const restoreFn = (id: string) => restoreQuota(id)

/**
 * The read-only check of a write nobody confirmed. It ends the unknown only
 * when it read something; a check that could not read leaves the question
 * open and says so. Starting a write drops a check still on its way.
 */
export function useReadCheck(): { phase: 'idle' | 'checking' | 'failed'; run: (keys: QueryKey[], done: () => void) => void; drop: () => void } {
  const client = useQueryClient()
  const [phase, setPhase] = useState<'idle' | 'checking' | 'failed'>('idle')
  const round = useRef(0)
  return {
    phase,
    run: (keys, done) => {
      const mine = ++round.current
      setPhase('checking')
      void checkKeys(client, keys).then((ok) => {
        if (round.current !== mine) return
        setPhase(ok ? 'idle' : 'failed')
        if (ok) done()
      })
    },
    drop: () => {
      round.current++
      setPhase('idle')
    },
  }
}

/**
 * The one button of an account's action: a manual entry (edit, top up, sign in
 * again, or the configuration note) or an operator action (clear the cooldown,
 * restore the quota). The word about what an operator action did stays after
 * the action stops being offered (a cleared cooldown is no longer a cooling
 * account); `entry` may then be null.
 * An outcome nobody confirmed comes with a read-only check, never a second write.
 */
export function AccountActionButton({ account, entry, variant = 'secondary', size = 'sm' }: { account: Pick<WireAccount, 'id' | 'auto_models'>; entry: Entry | null; variant?: ButtonVariant; size?: ButtonSize }) {
  const { t } = useTranslation()
  const { t: tw } = useTranslation(NS_DATA)
  const canManage = useHasPermission('accounts.manage')
  const check = useReadCheck()
  const [clear, clearState, clearReset] = useWrite('clear', acctOf, clearFn)
  const [restore, restoreState, restoreReset] = useWrite('restore', acctOf, restoreFn)
  const [last, setLast] = useState<Ops | null>(null)
  const state = last === 'restore_quota' ? restoreState : clearState
  const result = last === null ? null : state.result
  let message: string | null = null
  if (last !== null && state.failure) message = state.cls === 'U' ? t('action.unknown') : t(`action.err.${failureCode(state.failure)}`, { defaultValue: t('action.failed', { code: failureCode(state.failure) }) })
  else if (result && 'cleared' in result) {
    message = !result.cleared.account_cooldown && result.cleared.model_cooldowns === 0 ? t('action.clearNothing') : t('action.cleared')
    if (result.remaining.credential_locked) message += `${t('action.sep')}${t('action.stillLocked')}`
    if (result.remaining.breaker !== 'closed') message += `${t('action.sep')}${t('action.stillBreaker')}`
  } else if (result && 'result' in result) message = t(`action.restore.${result.result}`)
  const verify = () =>
    check.run([accountKey(account.id), ['accounts'], ['status']], () => {
      clearReset()
      restoreReset()
      setLast(null)
    })
  const outcome =
    message || (result && 'result' in result && result.quota) ? (
      <span className="acct-action__err" role="status">
        {message}
        {result && 'result' in result && result.quota ? <MeterCell account={{ state: 'normal', quota: result.quota }} /> : null}
        {state.failure && state.cls === 'U' ? (
          <>
            {check.phase === 'failed' ? ` ${tw('check.failed')}` : null}
            <Button variant="secondary" size="xs" disabled={check.phase === 'checking'} onClick={verify}>
              {t('action.check')}
            </Button>
          </>
        ) : null}
      </span>
    ) : null
  if (entry === null) return outcome
  if ('manual' in entry) {
    const m = entry.manual
    if (m.kind === 'top_up') {
      return (
        <a className={buttonClass(variant, size)} href={m.url} target="_blank" rel="noopener noreferrer">
          {t('action.top_up')}
          <ExternalLink size={14} strokeWidth={2} aria-hidden="true" />
        </a>
      )
    }
    if (m.kind === 'relogin') {
      if (!canManage) return null
      return (
        <Button variant={variant} size={size} onClick={() => openCodexLogin({ body: { account: account.id }, patch: null, mode: 'relogin', autoModels: account.auto_models })}>
          {t('action.relogin')}
        </Button>
      )
    }
    if (!canManage) return null
    return (
      <AppLinkTo link={accountEditLink(account.id)} className={buttonClass(variant, size)}>
        {t('action.edit')}
      </AppLinkTo>
    )
  }
  if (!canManage) return outcome
  const run = entry.ops === 'clear_cooldown' ? clear : restore
  return (
    <span className="acct-action">
      <Button
        variant={variant}
        size={size}
        disabled={state.pending || check.phase === 'checking'}
        onClick={() => {
          check.drop()
          setLast(entry.ops)
          void run(account.id)
        }}
      >
        {t(`action.${entry.ops}`)}
      </Button>
      {outcome}
    </span>
  )
}
