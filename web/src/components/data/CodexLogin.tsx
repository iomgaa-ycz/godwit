import { useQueryClient } from '@tanstack/react-query'
import { ExternalLink } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { retrySession } from '../../app/session'
import { badAnswer, type CodexLoginStarted, type CodexLoginStatus, type CodexStartBody, type OpenObject } from '../../data/contract'
import { asFailure, BAN_CODES, failureCode } from '../../data/errors'
import { activeHold } from '../../data/poll'
import { refreshKeys } from '../../data/refresh'
import { sessionSnapshot } from '../../data/session'
import { FIRST, follow, isTerminal, needsCheck, planRelogin, readFailure, reloginEnd, remainingPatch, startErrorKey, type Followed } from '../../data/views/login'
import { locateInvalid } from '../../data/views/formWords'
import { accountKey, planLogin, planStart, planWrite, POOL } from '../../data/views/writes'
import { cancelCodexLogin, codexLoginStatus, readAccount, retryHold, startCodexLogin, startCodexRelogin, updateAccount, useHold, useSession } from '../../data'
import { safeUrl } from '../../data/views/accounts'
import { fmtClock } from '../../lib/format'
import { Button, buttonClass } from '../ui/button'
import { CopyButton } from '../ui/copy-button'
import { Dialog } from '../ui/dialog'
import { Sheet } from '../ui/sheet'
import { Field, Input, useFieldId } from '../ui/field'
import { useStore } from '../../lib/store'
import { formLeft, loginOpener, markLoginStarted } from './loginHost'

export interface LoginInit {
  body: CodexStartBody
  patch: OpenObject | null
  mode?: 'relogin'
  autoModels?: boolean
  onDone?: (account: string) => void
}

const POLL_MS = 1500
const LISTS = [['accounts'], ...POOL]

type PatchState = 'idle' | 'sending' | 'checking' | 'failed' | 'unknown' | 'missing' | 'done'
type FileCheck = 'idle' | 'checking' | 'found' | 'none' | 'unknown'

interface Loop {
  stopped: boolean
  soon(): void
}

export function CodexLoginDialog({ init, onClose }: { init: LoginInit; onClose: () => void }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const hold = useHold()
  const formGone = useStore(formLeft)
  const { fault } = useSession()
  const proxyId = useFieldId('proxy')
  const [proxy, setProxy] = useState('')
  const [starting, setStarting] = useState(false)
  const [startError, setStartError] = useState<{ key: string; message: string | undefined } | null>(null)
  const [login, setLogin] = useState<CodexLoginStarted | null>(null)
  const [followed, setFollowed] = useState<Followed>(FIRST)
  const [note, setNote] = useState<'cancelUnsure' | null>(null)
  const [gone, setGone] = useState(false)
  const [cancelling, setCancelling] = useState(false)
  const [pending, setPending] = useState<OpenObject | null>(init.patch)
  const [patchState, setPatchState] = useState<PatchState>('idle')
  const [leaving, setLeaving] = useState(false)
  const [fileCheck, setFileCheck] = useState<FileCheck>('idle')
  const accepted = useRef<Followed>(FIRST)
  const goneRef = useRef(false)
  const finished = useRef(false)
  const cancelBusy = useRef(false)
  const startBusy = useRef(false)
  const verifyRound = useRef(0)
  const loop = useRef<Loop | null>(null)
  const alive = useRef(true)
  const account = init.body.account
  const relogin = init.mode === 'relogin'
  useEffect(() => {
    // oxlint-disable-next-line react/set-state-in-effect -- the input is the form's own value and leaves with the form
    if (starting && formGone) setProxy('')
  }, [starting, formGone])

  const markGone = (): void => {
    if (goneRef.current || accepted.current.settled) return
    goneRef.current = true
    setGone(true)
    if (relogin) void verify()
    else void refreshKeys(client, [['accounts']])
  }

  const settle = (state: Followed): void => {
    const plan = relogin ? planRelogin(state.state, state.error, account) : planLogin(state.state, state.error ?? undefined, account)
    if (plan.refresh.length > 0) void refreshKeys(client, plan.refresh)
    if (state.state === 'failed' && (relogin ? reloginEnd(state.error) === 'unsure' : needsCheck(state.error))) void verify()
    if (state.state !== 'done') return
    if (!relogin && init.patch && Object.keys(init.patch).length > 0) void writePatch(init.patch)
    else finish()
  }

  const finish = (): void => {
    if (finished.current || !alive.current) return
    finished.current = true
    init.onDone?.(account)
  }

  const accept = (answer: CodexLoginStatus, cancelled = false): void => {
    if (goneRef.current || !alive.current) return
    if (answer.session !== login?.session || answer.account !== account) return fail(badAnswer(), cancelled)
    const { next, fresh } = follow(accepted.current, answer)
    if (next === accepted.current) return
    accepted.current = next
    setFollowed(next)
    if (fresh) settle(next)
  }

  const fail = (e: unknown, cancelled: boolean): void => {
    if (!alive.current || accepted.current.settled || goneRef.current) return
    const kind = readFailure(e)
    if (kind === 'gone') markGone()
    else if (kind === 'unknown' && cancelled) {
      setNote('cancelUnsure')
      loop.current?.soon()
    }
  }

  async function writePatch(patch: OpenObject): Promise<void> {
    setPatchState('sending')
    try {
      await updateAccount({ account, patch })
      setPending(null)
      setPatchState('done')
      void refreshKeys(client, planWrite('update', account, null).refresh)
      finish()
    } catch (e) {
      const plan = planWrite('update', account, e)
      for (const key of plan.remove) client.removeQueries({ queryKey: key, exact: true })
      if (plan.refresh.length > 0) void refreshKeys(client, plan.refresh)
      const code = failureCode(e)
      if (code === 'account_changed') return checkPatch()
      if (code === 'account_not_found') return setPatchState('missing')
      setPending(patch)
      setPatchState(plan.cls === 'U' || plan.cls === 'V' ? 'unknown' : 'failed')
    }
  }

  const readOwn = async () => {
    const detail = await readAccount(account)
    if (detail.id !== account) throw badAnswer()
    return detail
  }

  async function verify(): Promise<void> {
    const mine = ++verifyRound.current
    setFileCheck('checking')
    try {
      const detail = await readOwn()
      if (!alive.current || mine !== verifyRound.current) return
      client.setQueryData(accountKey(account), detail)
      if (relogin) void refreshKeys(client, LISTS)
      setFileCheck(detail.file === null ? 'unknown' : 'found')
    } catch (e) {
      if (!alive.current || mine !== verifyRound.current) return
      if (failureCode(e) === 'account_not_found') {
        client.removeQueries({ queryKey: accountKey(account), exact: true })
        if (relogin) void refreshKeys(client, LISTS)
        setFileCheck('none')
      } else {
        if (relogin) void refreshKeys(client, LISTS)
        setFileCheck('unknown')
      }
    }
  }

  async function checkPatch(): Promise<void> {
    setPatchState('checking')
    try {
      const rest = remainingPatch(init.patch ?? {}, (await readOwn()).file)
      if (rest === null) setPatchState('unknown')
      else if (Object.keys(rest).length === 0) {
        setPending(null)
        setPatchState('done')
        finish()
      } else {
        setPending(rest)
        setPatchState('failed')
      }
    } catch (e) {
      if (failureCode(e) === 'account_not_found') {
        client.removeQueries({ queryKey: accountKey(account), exact: true })
        setPatchState('missing')
      } else setPatchState('unknown')
    }
  }

  const start = async (): Promise<void> => {
    if (startBusy.current) return
    startBusy.current = true
    setStarting(true)
    setStartError(null)
    setLeaving(false)
    try {
      const body: CodexStartBody = proxy.trim() ? { ...init.body, proxy: proxy.trim() } : init.body
      markLoginStarted(init)
      const started = await (relogin ? startCodexRelogin(account) : startCodexLogin(body))
      if (alive.current) {
        setLogin(started)
        setProxy('')
      }
    } catch (e) {
      markLoginStarted(init, false)
      const plan = planStart(e)
      if (plan.refresh.length > 0) void refreshKeys(client, plan.refresh)
      if (relogin && asFailure(e)?.code === 'account_not_found') client.removeQueries({ queryKey: accountKey(account), exact: true })
      if (!alive.current) return
      setLeaving(false)
      setStartError({ key: startErrorKey(e), message: asFailure(e)?.message })
    } finally {
      startBusy.current = false
      setStarting(false)
    }
  }

  const latest = useRef({ accept, fail })
  useEffect(() => {
    latest.current = { accept, fail }
  })
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])
  useEffect(() => {
    if (!login || followed.settled || gone) return
    const me: Loop & { timer: ReturnType<typeof setTimeout> | null; busy: boolean; again: boolean; abort: AbortController | null } = {
      stopped: false,
      timer: null,
      busy: false,
      again: false,
      abort: null,
      soon: () => {
        me.again = true
        if (!me.busy) arm(0)
      },
    }
    const arm = (ms: number): void => {
      if (me.stopped) return
      if (me.timer) clearTimeout(me.timer)
      me.timer = setTimeout(() => {
        me.timer = null
        void tick()
      }, ms)
    }
    const tick = async (): Promise<void> => {
      let sent = false
      if (!me.stopped && document.visibilityState === 'visible' && sessionSnapshot().phase === 'in' && !activeHold()) {
        sent = true
        me.busy = true
        me.again = false
        const abort = new AbortController()
        me.abort = abort
        try {
          const s = await codexLoginStatus(login.session, { signal: abort.signal })
          if (!me.stopped) {
            setNote(null)
            latest.current.accept(s)
          }
        } catch (e) {
          if (!me.stopped) latest.current.fail(e, false)
        } finally {
          me.busy = false
          me.abort = null
        }
      }
      arm(sent && me.again ? 0 : POLL_MS)
    }
    loop.current = me
    arm(POLL_MS)
    return () => {
      me.stopped = true
      me.abort?.abort()
      if (me.timer) clearTimeout(me.timer)
      if (loop.current === me) loop.current = null
    }
  }, [login, followed.settled, gone])

  const cancel = async (): Promise<void> => {
    if (!login) return onClose()
    if (cancelBusy.current) return
    cancelBusy.current = true
    setCancelling(true)
    try {
      latest.current.accept(await cancelCodexLogin(login.session), true)
    } catch (e) {
      latest.current.fail(e, true)
    } finally {
      cancelBusy.current = false
      setCancelling(false)
    }
  }

  const stuck = fault ?? hold?.code ?? null
  const holdNote = stuck ? (
    <div className="login__hold">
      <p className="login__msg login__msg--bad">
        {t(`session.fault.${stuck}`)}
        <Button variant="secondary" size="xs" onClick={() => void (fault ? retrySession() : retryHold())}>
          {t('session.retry')}
        </Button>
      </p>
      {login && followed.state === 'writing' ? <p className="login__wait">{t(relogin ? 'login.relogin.needsCheck' : 'login.needsCheck')}</p> : null}
    </div>
  ) : null

  const done = followed.state === 'done'
  const ended = isTerminal(followed.state)
  const url = safeUrl(login?.verification_url)
  const writing = login !== null && followed.state === 'writing'
  const busyPatch = patchState === 'sending' || patchState === 'checking'
  const mustStay = busyPatch || (writing && !stuck && !gone)
  const requestClose = (): void => {
    if (mustStay) return
    if (!leaving && (starting || (login !== null && followed.state === 'pending' && !gone))) return setLeaving(true)
    onClose()
  }
  const leaveNote = leaving ? <p className="login__msg login__msg--bad">{t(relogin ? 'login.relogin.leave' : 'login.leave')}</p> : null
  const startWords = startError
    ? startError.key === 'invalid_account'
      ? relogin
        ? t('login.relogin.invalidAccount')
        : t(`form.w.${locateInvalid(startError.message).key}`, { ns: 'accounts', defaultValue: t('login.startErr.invalid_account') })
      : BAN_CODES.has(startError.key)
        ? t(`session.fault.${startError.key}`)
        : t(`login.startErr.${startError.key}`)
    : undefined
  const checkBlock = (label: string) => (
    <>
      {fileCheck === 'idle' || fileCheck === 'checking' ? null : <p className="login__wait">{t(`login.relogin.verify.${fileCheck}`)}</p>}
      <Button variant="secondary" size="xs" disabled={fileCheck === 'checking'} onClick={() => void verify()}>
        {label}
      </Button>
    </>
  )
  const end = followed.state === 'failed' ? reloginEnd(followed.error) : 'unchanged'
  const endWords = (): string => {
    if (followed.state === 'expired') return t('login.expired')
    if (followed.state === 'cancelled') return t('login.cancelled')
    if (end === 'mismatch' || end === 'changed') return t(`login.relogin.${end}`)
    if (followed.error === 'write_uncertain') return t('login.relogin.uncertain')
    return end === 'unchanged' || followed.error === 'internal_error' ? t(`login.error.${followed.error}`) : t('login.failed')
  }
  const reloginEnded = (
    <div className="login">
      <p className="login__msg login__msg--bad">{endWords()}</p>
      {end === 'unchanged' ? <p className="login__wait">{t(followed.error === 'account_refused' ? 'login.relogin.notApplied' : 'login.relogin.unchanged')}</p> : null}
      {end === 'changed' ? checkBlock(t('login.relogin.look')) : null}
      {end === 'unsure' ? (
        <>
          {followed.error === 'write_uncertain' ? null : <p className="login__wait">{t('login.relogin.needsCheck')}</p>}
          {checkBlock(t('action.check'))}
        </>
      ) : null}
    </div>
  )
  const closeButton = (
    <Button variant="primary" disabled={busyPatch} onClick={onClose}>
      {t('login.close')}
    </Button>
  )
  const reloginStep = done ? 3 : login ? 2 : 1
  const actionsNode =
    ended || gone ? (
      closeButton
    ) : writing ? (
      stuck ? (
        closeButton
      ) : null
    ) : (
      <>
        <Button variant="secondary" disabled={cancelling} onClick={() => void (login ? cancel() : requestClose())}>
          {t(startError?.key === 'account_exists' ? 'login.rename' : 'login.cancel')}
        </Button>
        {leaving ? closeButton : null}
        {login ? null : (
          <Button variant="primary" disabled={starting} onClick={() => void start()}>
            {t('login.start')}
          </Button>
        )}
      </>
    )
  const stepBar = relogin ? (
    <ol className="login-steps" aria-label={t('login.relogin.stepsLabel')}>
      <li className={reloginStep > 1 ? 'login-steps__item is-done' : 'login-steps__item is-active'}>
        {t('login.relogin.step1')}
      </li>
      <li className={reloginStep > 2 ? 'login-steps__item is-done' : reloginStep === 2 ? 'login-steps__item is-active' : 'login-steps__item'}>
        {t('login.relogin.step2')}
      </li>
      <li className={reloginStep === 3 ? 'login-steps__item is-done' : 'login-steps__item'}>
        {t('login.relogin.step3')}
      </li>
    </ol>
  ) : null
  const contentBody = !login ? (
        <div className="login">
          {relogin ? (
            <p className="login__step">{t('login.relogin.intro')}</p>
          ) : starting && formGone ? null : (
            <Field label={t('login.proxy')} hint={t('login.proxyHint')} htmlFor={proxyId} error={startWords}>
              <Input id={proxyId} value={proxy} autoComplete="off" spellCheck={false} onChange={(e) => setProxy(e.target.value)} />
            </Field>
          )}
          {relogin && startWords ? <p className="login__msg login__msg--bad">{startWords}</p> : null}
          {starting ? <p className="login__wait">{t('login.starting')}</p> : null}
          {leaveNote}
        </div>
      ) : gone ? (
        <div className="login">
          <p className="login__msg login__msg--bad">{t(relogin ? 'login.relogin.sessionGone' : 'login.sessionGone')}</p>
          {relogin ? checkBlock(t('action.check')) : null}
        </div>
      ) : done && relogin ? (
        <div className="login">
          <p className="login__msg">{t('login.relogin.done')}</p>
          {init.autoModels ? <p className="login__wait">{t('login.relogin.modelsRefetch')}</p> : null}
        </div>
      ) : done ? (
        <div className="login">
          <p className="login__msg">{t('login.done', { account })}</p>
          {holdNote}
          {patchState === 'sending' ? <p className="login__wait">{t('login.patchSending')}</p> : null}
          {patchState === 'checking' ? <p className="login__wait">{t('login.patchChecking')}</p> : null}
          {patchState === 'failed' ? (
            <p className="login__msg login__msg--bad">
              {t('login.patchFailed', { keys: Object.keys(pending ?? {}).join(', ') })}
              <Button variant="secondary" size="xs" onClick={() => void (pending ? writePatch(pending) : checkPatch())}>
                {t('login.patchRetry')}
              </Button>
            </p>
          ) : null}
          {patchState === 'unknown' ? (
            <>
              <p className="login__msg login__msg--bad">
                {t('login.patchUnknown', { keys: Object.keys(pending ?? init.patch ?? {}).join(', ') })}
                <Button variant="secondary" size="xs" onClick={() => void checkPatch()}>
                  {t('action.check')}
                </Button>
              </p>
              <p className="login__wait">{t('login.needsCheck')}</p>
            </>
          ) : null}
          {patchState === 'missing' ? <p className="login__msg login__msg--bad">{t('login.sessionGone')}</p> : null}
          {patchState === 'done' && init.patch ? <p className="login__wait">{t('login.patchChecked')}</p> : null}
        </div>
      ) : ended && relogin ? (
        reloginEnded
      ) : ended ? (
        <div className="login">
          <p className="login__msg login__msg--bad">
            {followed.state === 'failed' ? (followed.error ? t(`login.error.${followed.error}`) : t('login.failed')) : followed.state === 'expired' ? t('login.expired') : t('login.cancelled')}
          </p>
          {followed.state === 'failed' && needsCheck(followed.error) ? (
            <>
              <p className="login__wait">{t('login.needsCheck')}</p>
              {fileCheck === 'idle' || fileCheck === 'checking' ? null : <p className="login__wait">{t(`login.verify.${fileCheck}`)}</p>}
              <Button variant="secondary" size="xs" disabled={fileCheck === 'checking'} onClick={() => void verify()}>
                {t('action.check')}
              </Button>
            </>
          ) : null}
        </div>
      ) : (
        <div className="login">
          <p className="login__step">{t('login.step')}</p>
          <div className="login__code">
            <span className="login__code-value mono">{login.user_code}</span>
            <CopyButton text={login.user_code} label={t('login.copyCode')} showLabel variant="secondary" size="sm" />
            {Number.isFinite(Date.parse(login.expires_at)) ? <span className="login__code-until">{t('login.expiresAt', { time: fmtClock(Date.parse(login.expires_at)) })}</span> : null}
          </div>
          <div className="login__page">
            {url ? (
              <a className={buttonClass('primary', 'sm')} href={url} target="_blank" rel="noopener noreferrer">
                {t('login.open')}
                <ExternalLink size={14} strokeWidth={2} aria-hidden="true" />
              </a>
            ) : null}
            <span className="login__url mono">{login.verification_url}</span>
            <CopyButton text={login.verification_url} label={t('login.copyUrl')} />
          </div>
          {holdNote}
          {leaveNote}
      <p className="login__wait" aria-live="polite">
        {note === 'cancelUnsure' ? t('login.cancelUnsure') : t(writing ? 'login.writing' : 'login.waiting')}
      </p>
    </div>
  )
  const openerRef = useRef<HTMLElement | null>(loginOpener())
  if (relogin) {
    return (
      <Sheet
        open
        showClose={false}
        keepOpenOn={() => true}
        returnFocus={() => (openerRef.current?.isConnected ? openerRef.current : null)}
        className="sheet sheet--floating"
        onOpenChange={(o) => {
          if (!o) requestClose()
        }}
        title={t('login.title', { account })}
        footer={actionsNode}
      >
        {stepBar}
        {contentBody}
      </Sheet>
    )
  }
  return (
    <Dialog
      open
      returnFocus={() => (openerRef.current?.isConnected ? openerRef.current : null)}
      onOpenChange={(o) => {
        if (!o) requestClose()
      }}
      title={t('login.titleNew', { account })}
      actions={actionsNode}
    >
      {contentBody}
    </Dialog>
  )
}
