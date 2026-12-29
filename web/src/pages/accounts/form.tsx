import { useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { Check, CircleAlert, Loader2 } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { openCodexLogin } from '../../components/data/AccountAction'
import { leaveCodexLogin } from '../../components/data/loginHost'
import { VendorIcon } from '../../components/data/marks'
import { PresetName } from '../../components/data/names'
import { AppLinkTo } from '../../components/ui/app-link'
import { Button, buttonClass } from '../../components/ui/button'
import { AlertDialog } from '../../components/ui/dialog'
import { ReloadReason } from '../../components/data/ReloadReason'
import { Disclosure } from '../../components/ui/disclosure'
import { Field, Input, Select, useFieldId } from '../../components/ui/field'
import { createAccount, deleteAccount, readAccount, refreshKeys, refreshModels, updateAccount, usePresets, useWrite, accountExists, type WireAccountDetail } from '../../data'
import { asFailure, type Failure } from '../../data/errors'
import { currentEpoch, isPermanent, isSuperseded, sessionSnapshot } from '../../data/session'
import {
  blankText, check, codexPatch, codexStartBody, createBody, editState, formatTags, isLogin, parseTags, NUMBER_FIELDS, updateBody,
  type Entry, type FieldName, type FormText, type NumberField,
} from '../../data/views/form'
import { deleteProblem, reloadReport, saveProblem, testProblem, testView, type Problem, type ReloadReport, type TestView } from '../../data/views/formWords'
import { type ReloadItem } from '../../data/views/reload'
import { accountKey, type WriteKind } from '../../data/views/writes'
import { accountEditLink, accountLink, isReservedAccountId, plainLink, type AppLink } from '../../lib/links'
import { NS } from './i18n'
import { ListNextStep } from './bits'
import { TagEditor } from './TagEditor'
import { entryName, presetLine } from './presets'

const NUMBER_LABEL: Record<NumberField, string> = {
  maxConcurrency: 'form.concurrency',
  queueLimit: 'form.queueLimit',
  queueWait: 'form.queueWait',
  maxRpm: 'form.rpm',
  weight: 'form.weight',
  priority: 'form.priority',
  firstEventWait: 'form.firstEvent',
  eventGapWait: 'form.eventGap',
}
const DEFAULT_EMPTY: ReadonlySet<NumberField> = new Set<NumberField>(['weight', 'priority', 'firstEventWait', 'eventGapWait'])
/** The titled groups the numbers sit in, in the order they are shown, and the group of each number. */
const NUMBER_SETS = ['limits', 'routing', 'watchdog'] as const
const NUMBER_SET: Record<NumberField, (typeof NUMBER_SETS)[number]> = {
  maxConcurrency: 'limits',
  queueLimit: 'limits',
  queueWait: 'limits',
  maxRpm: 'limits',
  weight: 'routing',
  priority: 'routing',
  firstEventWait: 'watchdog',
  eventGapWait: 'watchdog',
}

const SUPERSEDED: Failure = { code: 'superseded', status: 0 }
const NETWORK: Failure = { code: 'network_error', status: 0 }

/** A write by the invalidation matrix, which also keeps the failure it ended with: `run` alone only says it failed. */
function useWriteOf<A extends unknown[], R>(kind: WriteKind, acctOf: (...a: A) => string, fn: (...a: A) => Promise<R>) {
  const seen = useRef<Failure | null>(null)
  const wrapped = useCallback(
    async (...args: A): Promise<R> => {
      seen.current = null
      try {
        return await fn(...args)
      } catch (e) {
        seen.current = isSuperseded(e) ? SUPERSEDED : (asFailure(e) ?? NETWORK)
        throw e
      }
    },
    [fn],
  )
  const [run, state] = useWrite(kind, acctOf, wrapped)
  return { run, state, failure: (): Failure => seen.current ?? NETWORK }
}

const bodyAccount = (b: { account: string }): string => b.account
const idOf = (id: string): string => id

/**
 * Read the account again without sending the write again; says whether the
 * gateway has it. The check belongs to the session and the page it was started
 * in, and to one account in one turn: a sign-out, an ended session or leaving
 * the page ends it, and so does a later check, a new submit or a reset, whose
 * old answer then changes nothing and whose read is called off.
 */
function useCheck() {
  const client = useQueryClient()
  const [shown, setShown] = useState<{ id: string; state: 'reading' | 'exists' | 'absent' | 'unknown' } | null>(null)
  const life = useRef<AbortController | null>(null)
  const turn = useRef(0)
  const read = useRef<AbortController | null>(null)
  const drop = (): void => {
    turn.current++
    read.current?.abort()
    read.current = null
  }
  useEffect(() => {
    const own = new AbortController()
    life.current = own
    return () => {
      own.abort()
      drop()
    }
  }, [])
  const run = async (id: string): Promise<'exists' | 'absent' | 'unknown'> => {
    const page = life.current
    const epoch = currentEpoch()
    drop()
    const mine = turn.current
    const own = new AbortController()
    read.current = own
    const over = (): boolean => page === null || page.signal.aborted || turn.current !== mine || currentEpoch() !== epoch || sessionSnapshot().phase === 'out'
    const end = (): 'unknown' => {
      if (page !== null && !page.signal.aborted && turn.current === mine) setShown(null)
      return 'unknown'
    }
    if (over()) return end()
    setShown({ id, state: 'reading' })
    await refreshKeys(client, [['accounts'], accountKey(id)])
    if (over()) return end()
    const found = await accountExists(id, { epoch, signal: own.signal }).then(
      (yes) => (yes ? ('exists' as const) : ('absent' as const)),
      () => 'unknown' as const,
    )
    if (over()) return end()
    setShown({ id, state: found })
    return found
  }
  const reset = (): void => {
    drop()
    setShown(null)
  }
  return { shown, run, reset }
}

type Saved = { ok: true; created: boolean; report: ReloadReport } | { ok: false; problem: Problem; target: string }
type Server = { field: FieldName | null; words: string }

const ADVANCED_ALWAYS: ReadonlySet<FieldName> = new Set<FieldName>(['id', 'proxy', 'exclude', 'advanced', ...NUMBER_FIELDS.map((n) => n.field)])

export interface AccountFormProps {
  /** A new account: what the first step picked. */
  entry?: Entry
  newId?: string
  takenIds?: readonly string[]
  changeLink?: AppLink
  /** An existing account: the form edits it, filled from its file. */
  detail?: WireAccountDetail
  /** Fill the form again from the file as it is now; false when it could not be read and the form was left as it is. */
  onReload?: () => Promise<boolean>
}

/**
 * The account form: the key (or the Codex device login) and the models in
 * view, everything else under 高级设置; one button, 测试并保存, that saves and
 * then tests the connection. Adding and editing are the same form: once a
 * new account is saved the form is an edit of it, so the next save is an
 * update with only what changed.
 */
export function AccountForm(props: AccountFormProps) {
  const { detail, entry } = props
  // The delete in flight belongs to the account, not to the branch showing it: a file that turns unreadable mid-delete swaps the branch, and the new one must not be able to send it again.
  const deleting = useDelete(detail?.id ?? '')
  const state = detail ? editState(detail) : null
  if (detail && state && !state.editable) return <NotEditable detail={detail} reason={state.reason} del={deleting} />
  const initial = state?.editable ? state.text : entry ? blankText(entry, props.newId ?? '') : null
  if (!initial) return null
  return <FormBody {...props} del={deleting} initial={initial} changed={state?.editable === true && state.changed} />
}

function FormBody({ entry, takenIds, changeLink, detail, onReload, initial, changed, del: deleting }: AccountFormProps & { initial: FormText; changed: boolean; del: Deleting }) {
  const { t } = useTranslation(NS)
  const navigate = useNavigate()
  const fid = useFieldId('acct')
  const login = !detail && entry !== undefined && isLogin(entry) ? entry : null
  const loginNew = login !== null
  // The dialog's proxy is this form's input: it goes with the form unless a login has begun.
  useEffect(() => (loginNew ? leaveCodexLogin : undefined), [loginNew])
  const codexAccount = detail?.adapter === 'codex'
  const custom = entry?.kind === 'custom'
  // The preset's name as an earlier page read it; the form asks for none.
  const presets = usePresets({ enabled: false }).data?.presets

  const [mode, setMode] = useState<'create' | 'update'>(detail ? 'update' : 'create')
  const [text, setText] = useState<FormText>(initial)
  // What the form was filled from, or last saved as: the next patch is the difference.
  const [base, setBase] = useState<FormText>(initial)
  const [credential, setCredential] = useState('')
  const [proxy, setProxy] = useState('')
  const [tagDraft, setTagDraft] = useState('')
  const [touched, setTouched] = useState(false)
  const [proxySet, setProxySet] = useState(detail?.proxy_set ?? false)
  const [lists, setLists] = useState<boolean | null>(detail ? detail.discovery !== null : null)
  const [phase, setPhase] = useState<'idle' | 'saving' | 'testing'>('idle')
  const [saved, setSaved] = useState<Saved | null>(null)
  const [test, setTest] = useState<TestView | null>(null)
  const [server, setServer] = useState<Server | null>(null)
  const [tried, setTried] = useState(false)
  const [advOpen, setAdvOpen] = useState(0)
  const [asked, setAsked] = useState(false)
  const [bound, setBound] = useState<string | null>(detail?.id ?? null)
  const [reloadFailed, setReloadFailed] = useState(false)
  const [reloading, setReloading] = useState(false)
  const alive = useRef(true)
  const [didSave, setDidSave] = useState(false)

  const create = useWriteOf('create', bodyAccount, createAccount)
  const update = useWriteOf('update', bodyAccount, updateAccount)
  const refresh = useWriteOf('refresh', idOf, refreshModels)
  // Once the gateway has confirmed the account, every later step is about that account whatever the box says.
  const id = bound ?? text.id.trim()
  const verify = useCheck()
  // A save, a delete or a reload in flight locks everything that would clash with it: none of the three can start while another runs, so a reload never replaces the form a delete or a save is running in.
  const busy = phase !== 'idle' || deleting.pending || reloading

  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])
  const toAccount = (acct: string): void => {
    if (!alive.current) return
    if (isReservedAccountId(acct)) void navigate({ to: '/accounts/$id/detail', params: { id: acct }, search: {} })
    else void navigate({ to: '/accounts/$id', params: { id: acct }, search: {} })
  }

  const problems = check({ create: mode === 'create', entry: entry ?? null, text, base, credential, taken: takenIds ?? [], tagDraft })
  const showBase = custom || text.baseUrl !== '' || base.baseUrl !== ''
  const fieldOf = (f: FieldName | null): FieldName | null => (f === 'settings' ? (showBase ? 'baseUrl' : null) : f === 'adapter' || f === 'advanced' || f === 'form' ? null : f)
  const errorOf = (f: FieldName): string | undefined => {
    if (tried && problems[f]) return t(`form.v.${problems[f]}`, { id })
    return server !== null && fieldOf(server.field) === f ? t(`form.w.${server.words}`) : undefined
  }
  const set = (key: keyof FormText) => (value: string) => setText((x) => ({ ...x, [key]: value }))

  const focus = (field: FieldName): void => {
    if (ADVANCED_ALWAYS.has(field) || (field === 'baseUrl' && !custom)) setAdvOpen((n) => n + 1)
    window.setTimeout(() => document.getElementById(`${fid}-${field}`)?.focus(), 0)
  }

  const flow = async (): Promise<void> => {
    const acct = id
    const creating = mode === 'create' && entry !== undefined
    const answer = creating ? await create.run(createBody(entry, text, { credential, proxy })) : await update.run(updateBody(acct, base, text, { credential, proxy, proxyTouched: touched }, proxySet))
    if (answer === null) {
      const failure = (creating ? create : update).failure()
      setPhase('idle')
      if (failure === SUPERSEDED) return
      const problem = saveProblem(creating ? 'create' : 'update', failure)
      setSaved({ ok: false, problem, target: acct })
      setServer({ field: problem.field, words: problem.words })
      const target = fieldOf(problem.field)
      if (target !== null) focus(target)
      return
    }
    // Saved: the account is in the gateway whatever the test says, and the secrets have done their work.
    setSaved({ ok: true, created: creating, report: reloadReport(answer.reload) })
    setDidSave(true)
    setBound(acct)
    setMode('update')
    setBase(text)
    setProxySet(touched ? proxy.trim() !== '' : proxySet || proxy.trim() !== '')
    setCredential('')
    setProxy('')
    setTouched(false)
    setTried(false)
    const listing = lists === null ? await readLists(acct) : { k: 'go' as const, lists }
    if (listing.k === 'stop') {
      setPhase('idle')
      if (listing.failure !== SUPERSEDED) setTest(testProblem(listing.failure))
      return
    }
    setLists(listing.lists)
    if (!listing.lists) {
      setTest({ k: 'skipped' })
      setPhase('idle')
      return
    }
    setPhase('testing')
    const tested = await refresh.run(acct)
    setTest(tested ? testView(tested) : testProblem(refresh.failure()))
    setPhase('idle')
  }

  const submit = (): void => {
    if (busy) return
    setTried(true)
    const first = (Object.keys(problems) as FieldName[])[0]
    if (first !== undefined) return focus(first)
    setServer(null)
    setSaved(null)
    setTest(null)
    verify.reset()
    setReloadFailed(false)
    if (login) {
      openCodexLogin({ body: codexStartBody(login, text), patch: codexPatch(text), onDone: toAccount })
      setAsked(true)
      return
    }
    setPhase('saving')
    void flow()
  }

  const reloadHere = async (): Promise<void> => {
    if (busy) return
    setReloadFailed(false)
    setReloading(true)
    try {
      if (onReload) {
        const done = await onReload()
        if (alive.current) setReloadFailed(!done)
        return
      }
      const fresh = await readAccount(id)
      const next = editState(fresh)
      if (!alive.current) return
      if (!next.editable) return setReloadFailed(true)
      setText(next.text)
      setBase(next.text)
      setTagDraft('')
      setProxySet(fresh.proxy_set)
      setCredential('')
      setProxy('')
      setTouched(false)
      setTried(false)
      setServer(null)
      setSaved(null)
      setTest(null)
      verify.reset()
    } catch {
      if (alive.current) setReloadFailed(true)
    } finally {
      if (alive.current) setReloading(false)
    }
  }
  const madeFrom = entry ? entryName(entry, t) : detail?.preset ? <PresetName id={detail.preset} read={presets?.find((p) => p.id === detail.preset)} /> : t('presetGroup.custom')
  const addressHint = entry?.kind === 'preset' || detail?.preset ? 'form.baseUrlPreset' : (entry?.adapter ?? detail?.adapter) === 'anthropic' ? 'form.baseUrlHintAnthropic' : 'form.baseUrlHint'
  const keyField = (
    <Field label={t('form.key')} htmlFor={`${fid}-credential`} hint={detail ? t('form.keyEditHint') : t('form.keyHint')} error={errorOf('credential')}>
      <Input
        id={`${fid}-credential`}
        type="password"
        className="mono"
        value={credential}
        disabled={busy}
        onChange={(e) => setCredential(e.target.value)}
        placeholder={detail ? t('form.keyKeep') : undefined}
        invalid={!!errorOf('credential')}
        autoComplete="off"
        spellCheck={false}
      />
    </Field>
  )
  const address = (
    <Field label={t('form.baseUrl')} htmlFor={`${fid}-baseUrl`} hint={<Trans t={t} i18nKey={addressHint} components={{ m: <span className="mono" /> }} />} error={errorOf('baseUrl')}>
      <Input id={`${fid}-baseUrl`} className="mono" value={text.baseUrl} disabled={reloading} onChange={(e) => set('baseUrl')(e.target.value)} placeholder="https://" invalid={!!errorOf('baseUrl')} autoComplete="off" spellCheck={false} />
    </Field>
  )

  return (
    <section className="panel acct-form" aria-labelledby={`${fid}-who`}>
      <header className="panel__head">
        <div className="acct-form__who">
          <VendorIcon preset={entry ? (entry.kind === 'preset' ? entry.preset.id : null) : (detail?.preset ?? null)} size={32} tile />
          <span className="acct-form__who-text">
            <span className="acct-form__who-name" id={`${fid}-who`}>
              {id ? <span className="mono">{id}</span> : null}
              <span className="acct-form__who-preset">{madeFrom}</span>
            </span>
            {entry ? <span className="acct-form__who-line">{presetLine(entry, t)}</span> : null}
          </span>
        </div>
        {changeLink ? (
          <AppLinkTo link={changeLink} className={buttonClass('tertiary', 'sm')}>
            {t('form.change')}
          </AppLinkTo>
        ) : null}
      </header>
      <form
        className="panel__body"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        {changed ? <p className="acct-form__note">{t('form.changedBanner')}</p> : null}
        <div className="acct-form__fields">
          {custom ? address : null}
          {loginNew ? (
            <Field label={t('form.login')}>
              <div className="acct-form__login">
                <span>{t('form.loginLine')}</span>
              </div>
            </Field>
          ) : codexAccount ? (
            <Field label={t('form.login')}>
              <div className="acct-form__login">
                <span>{t('form.loginEditLine')}</span>
              </div>
            </Field>
          ) : (
            keyField
          )}
          <Field label={t('form.models')} htmlFor={`${fid}-models`} hint={t('form.modelsHint')} error={errorOf('models')}>
            <Input id={`${fid}-models`} className="mono" value={text.models} disabled={reloading} onChange={(e) => set('models')(e.target.value)} invalid={!!errorOf('models')} autoComplete="off" spellCheck={false} />
          </Field>
          <TagEditor
            id={`${fid}-sourceTags`}
            tags={parseTags(text.sourceTags)}
            draft={tagDraft}
            template={detail?.file?.template === true}
            disabled={reloading}
            error={errorOf('sourceTags')}
            onChange={(tags) => set('sourceTags')(formatTags(tags))}
            onDraft={setTagDraft}
          />
          <Disclosure key={advOpen} summary={t('form.advanced')} hint={t(detail ? 'form.advancedHintEdit' : 'form.advancedHint')} defaultOpen={advOpen > 0}>
            {server?.field === 'advanced' ? <p className="acct-form__result is-bad">{t(`form.w.${server.words}`)}</p> : null}
            <div className="acct-form__sets">
              <FieldSet title={t(mode === 'create' ? 'form.set.account' : 'form.set.connection')}>
                {mode === 'create' ? (
                  <Field label={t('form.id')} htmlFor={`${fid}-id`} hint={t('form.idHint')} error={errorOf('id')}>
                    <Input id={`${fid}-id`} className="mono" value={text.id} disabled={busy} onChange={(e) => (busy ? undefined : set('id')(e.target.value))} invalid={!!errorOf('id')} autoComplete="off" spellCheck={false} />
                  </Field>
                ) : null}
                {loginNew ? null : (
                  <div className={mode === 'create' ? undefined : 'is-wide'}>
                    <Field label={t('form.proxy')} htmlFor={`${fid}-proxy`} hint={proxySet ? t('form.proxyEditHint') : t('form.proxyHint')} error={errorOf('proxy')}>
                      <Input
                        id={`${fid}-proxy`}
                        className="mono"
                        value={proxy}
                        disabled={busy}
                        onChange={(e) => {
                          setProxy(e.target.value)
                          setTouched(true)
                        }}
                        placeholder="http://"
                        invalid={!!errorOf('proxy')}
                        autoComplete="off"
                        spellCheck={false}
                      />
                    </Field>
                  </div>
                )}
                {showBase && !custom ? <div className="is-wide">{address}</div> : null}
              </FieldSet>
              <FieldSet title={t('form.set.models')}>
                <Field label={t('form.autoModels')} htmlFor={`${fid}-autoModels`}>
                  <Select id={`${fid}-autoModels`} value={text.autoModels} disabled={reloading} onChange={(e) => set('autoModels')(e.target.value === 'true' || e.target.value === 'false' ? e.target.value : '')}>
                    {base.autoModels === '' ? <option value="">{t('form.autoDefault')}</option> : null}
                    <option value="true">{t('form.autoOn')}</option>
                    <option value="false">{t('form.autoOff')}</option>
                  </Select>
                </Field>
                <Field label={t('form.exclude')} htmlFor={`${fid}-exclude`} error={errorOf('exclude')}>
                  <Input id={`${fid}-exclude`} className="mono" value={text.excludeModels} disabled={reloading} onChange={(e) => set('excludeModels')(e.target.value)} invalid={!!errorOf('exclude')} autoComplete="off" spellCheck={false} />
                </Field>
              </FieldSet>
              {NUMBER_SETS.map((s) => (
                <FieldSet key={s} title={t(`form.set.${s}`)}>
                  {NUMBER_FIELDS.filter((n) => NUMBER_SET[n.field] === s).map((n) => (
                    <Field key={n.field} label={t(NUMBER_LABEL[n.field])} htmlFor={`${fid}-${n.field}`} error={errorOf(n.field)}>
                      <Input
                        id={`${fid}-${n.field}`}
                        inputMode="numeric"
                        value={text[n.field]}
                        disabled={reloading}
                        onChange={(e) => set(n.field)(e.target.value)}
                        placeholder={t(DEFAULT_EMPTY.has(n.field) ? 'form.default' : 'form.noLimit')}
                        invalid={!!errorOf(n.field)}
                        autoComplete="off"
                      />
                    </Field>
                  ))}
                </FieldSet>
              ))}
            </div>
          </Disclosure>
        </div>
        <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
        <Outcome
          phase={phase}
          saved={saved}
          test={test}
          id={id}
          verify={verify}
          asked={asked}
          existing={mode === 'update'}
          reloadFailed={reloadFailed}
          busy={busy}
          onReload={() => void reloadHere()}
        />
      </form>
      <footer className="acct-form__foot">
        {detail ? (
          <Button variant="tertiary" size="sm" className="acct-form__delete" disabled={busy} onClick={() => {
            deleting.clear()
            deleting.setOpen(true)
          }}>
            {t('form.delete')}
          </Button>
        ) : null}
        <div className="acct-form__btns">
          <AppLinkTo link={didSave ? accountLink(id) : detail ? accountLink(detail.id) : plainLink('/accounts')} className={buttonClass('secondary', 'sm')}>
            {didSave ? t('form.openNew', { id }) : t('form.cancel')}
          </AppLinkTo>
          <Button variant="primary" size="sm" disabled={busy} onClick={submit}>
            {loginNew ? t('form.submitLogin') : t('form.submit')}
          </Button>
        </div>
      </footer>
      {detail ? <DeleteDialog id={detail.id} open={deleting.open} onOpenChange={deleting.setOpen} del={deleting} blocked={phase !== 'idle' || reloading} /> : null}
    </section>
  )
}

/** One titled group of the advanced settings, two fields to a row. */
function FieldSet({ title, children }: { title: string; children: ReactNode }) {
  return (
    <fieldset className="acct-form__set">
      <legend className="acct-form__set-title">{title}</legend>
      <div className="acct-form__grid">{children}</div>
    </fieldset>
  )
}

type Listing = { k: 'go'; lists: boolean } | { k: 'stop'; failure: Failure }

/**
 * Whether the adapter can list models. A read that fails the ordinary way lets
 * the test go ahead, which says for itself; one a ban, a sign-out or an ended
 * session stopped must not be followed by another request.
 */
async function readLists(id: string): Promise<Listing> {
  try {
    return { k: 'go', lists: (await readAccount(id)).discovery !== null }
  } catch (e) {
    if (isSuperseded(e)) return { k: 'stop', failure: SUPERSEDED }
    if (isPermanent(e)) return { k: 'stop', failure: asFailure(e) ?? NETWORK }
    return { k: 'go', lists: true }
  }
}

function Line({ tone, children }: { tone: 'ok' | 'bad' | 'plain'; children: ReactNode }) {
  return (
    <p className={`acct-form__result${tone === 'plain' ? '' : ` is-${tone}`}`}>
      {tone === 'ok' ? <Check size={14} strokeWidth={2} aria-hidden="true" /> : tone === 'bad' ? <CircleAlert size={14} strokeWidth={2} aria-hidden="true" /> : null}
      {children}
    </p>
  )
}

/** The save and the connection test, one line each, then what else the reload said and the check. */
function Outcome({ phase, saved, test, id, verify, asked, existing, reloadFailed, busy, onReload }: { phase: string; saved: Saved | null; test: TestView | null; id: string; verify: ReturnType<typeof useCheck>; asked: boolean; existing: boolean; reloadFailed: boolean; busy: boolean; onReload: () => void }) {
  const { t } = useTranslation(NS)
  const saving = phase === 'saving' || phase === 'testing'
  if (!saving && saved === null && test === null) return asked ? <p className="acct-form__out">{t('form.loginAsked')}</p> : null
  const problem = saved?.ok === false ? saved.problem : null
  const located = problem !== null && problem.field !== null && !['adapter', 'advanced', 'form'].includes(problem.field)
  return (
    <div className="acct-form__out" role="status" aria-live="polite">
      {phase === 'saving' ? (
        <Line tone="plain">
          <Loader2 size={14} strokeWidth={2} className="spin" aria-hidden="true" />
          {t('form.saving')}
        </Line>
      ) : null}
      {saved?.ok ? (
        <Line tone="ok">{saved.created ? <Trans t={t} i18nKey="form.savedNew" values={{ id }} components={{ m: <span className="mono" /> }} /> : t('form.saved')}</Line>
      ) : null}
      {problem ? <Line tone="bad">{t(located ? 'form.w.notSaved' : `form.w.${problem.words}`)}</Line> : null}
      {problem?.gone ? (
        <AppLinkTo link={plainLink('/accounts')} className="link">
          {t('detail.notFoundBack')}
        </AppLinkTo>
      ) : null}
      {problem?.reload ? (
        <Button variant="secondary" size="xs" disabled={busy} onClick={onReload}>
          {t('form.reloadForm')}
        </Button>
      ) : null}
      {reloadFailed ? <Line tone="bad">{t('form.checkFailed')}</Line> : null}
      {problem?.check && saved?.ok === false ? <Verify id={saved.target} verify={verify} existing={existing} /> : null}
      {saved?.ok && saved.report.items.length + saved.report.watchErrors.length > 0 ? (
        <div className="acct-form__sub">
          <p>{t('form.reload.other')}</p>
          <ul>
            {saved.report.items.map((l) => (
              <li key={`${l.source}-${l.result}`}>
                {t('form.reload.line', { source: l.source, result: t(`form.reload.${l.result}`) })}
                <Reason item={l} />
              </li>
            ))}
            {saved.report.watchErrors.length > 0 ? (
              <li>
                {t('form.reload.watch', { count: saved.report.watchErrors.length })}
                <ul>
                  {saved.report.watchErrors.map((e, i) => (
                    <li key={`${i}:${e}`}>
                      <span className="mono">{e}</span>
                    </li>
                  ))}
                </ul>
              </li>
            ) : null}
          </ul>
        </div>
      ) : null}
      {phase === 'testing' ? (
        <Line tone="plain">
          <Loader2 size={14} strokeWidth={2} className="spin" aria-hidden="true" />
          {t('form.testing')}
        </Line>
      ) : null}
      {test ? <TestLine test={test} /> : null}
      {saved?.ok && saved.created && test !== null && test.k !== 'failed' && test.k !== 'refused' ? <ListNextStep id={id} /> : null}
      {test?.k === 'unknown' ? <Verify id={id} verify={verify} existing={existing} /> : null}
    </div>
  )
}

function Reason({ item }: { item: ReloadItem }) {
  return <ReloadReason item={item} />
}

function TestLine({ test }: { test: TestView }) {
  const { t } = useTranslation(NS)
  if (test.k === 'ok') return <Line tone="ok">{t('form.t.ok', { count: test.count })}</Line>
  if (test.k === 'failed') {
    const why = t(`form.t.why.${test.why}`, { status: test.status ?? '' })
    return <Line tone="bad">{t('form.t.failed', { why })}{test.kept === null ? '' : t('form.t.kept', { count: test.kept })}</Line>
  }
  if (test.k === 'refused') return <Line tone="bad">{t(`form.t.refused.${test.words}`)}</Line>
  if (test.k === 'unknown') return <Line tone="bad">{t('form.t.unknown')}</Line>
  return <Line tone="plain">{t('form.t.skipped')}</Line>
}

/** The check after a write whose outcome is not certain: read again, then say what is there. What it says is only ever about the account it read. */
function Verify({ id, verify, existing, onRun }: { id: string; verify: ReturnType<typeof useCheck>; existing: boolean; onRun?: () => void }) {
  const { t } = useTranslation(NS)
  const mine = verify.shown?.id === id ? verify.shown.state : 'idle'
  return (
    <span className="acct-form__checks">
      <Button variant="secondary" size="xs" disabled={mine === 'reading'} onClick={onRun ?? (() => void verify.run(id))}>
        {t('form.check')}
      </Button>
      {mine === 'exists' ? (
        <>
          <span>{t('form.checkExists', { id })}</span>
          <AppLinkTo link={existing ? accountLink(id) : accountEditLink(id)} className="link">
            {t(existing ? 'form.openNew' : 'form.checkEdit', { id })}
          </AppLinkTo>
        </>
      ) : null}
      {mine === 'absent' ? <span>{t('form.checkAbsent', { id })}</span> : null}
      {mine === 'unknown' ? <span>{t('form.checkFailed')}</span> : null}
    </span>
  )
}

/** A file the gateway cannot use: no old text is shown, and nothing can be edited; the account can still be deleted. */
function NotEditable({ detail, reason, del }: { detail: WireAccountDetail; reason: 'missing' | 'invalid' | 'unreadable'; del: Deleting }) {
  const { t } = useTranslation(NS)
  return (
    <section className="panel acct-form">
      <div className="panel__body">
        <p className="acct-form__result is-bad" role="status">
          <CircleAlert size={14} strokeWidth={2} aria-hidden="true" />
          {t(`form.fileState.${reason}`)}
        </p>
      </div>
      <footer className="acct-form__foot">
        <Button variant="tertiary" size="sm" className="acct-form__delete" disabled={del.pending} onClick={() => {
            del.clear()
            del.setOpen(true)
          }}>
          {t('form.delete')}
        </Button>
        {reason === 'missing' ? (
          <AppLinkTo link={plainLink('/accounts/new')} className={buttonClass('primary', 'sm')}>
            {t('form.readd')}
          </AppLinkTo>
        ) : null}
      </footer>
      <DeleteDialog id={detail.id} open={del.open} onOpenChange={del.setOpen} del={del} blocked={del.pending} />
    </section>
  )
}

/**
 * Deleting an account. The state lives with the page and not with the dialog,
 * so closing and opening the dialog neither forgets a delete in flight nor
 * lets a second one go out, and a page that has been left is not navigated.
 */
function useDelete(id: string) {
  const navigate = useNavigate()
  const del = useWriteOf('delete', idOf, deleteAccount)
  const verify = useCheck()
  const [note, setNote] = useState<string | null>(null)
  const [needsCheck, setNeedsCheck] = useState(false)
  // The dialog is the account's: the branch showing it may change while it is open or while it holds the answer of a delete that did not say.
  const [open, setOpen] = useState(false)
  const alive = useRef(true)
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])
  const leave = (): void => {
    if (alive.current) void navigate({ to: '/accounts' })
  }
  /** A dialog opened again starts without the last failure. */
  const clear = (): void => {
    setNote(null)
    setNeedsCheck(false)
    verify.reset()
  }
  const run = async (): Promise<void> => {
    clear()
    const answer = await del.run(id)
    if (answer !== null) return leave()
    const failure = del.failure()
    if (failure === SUPERSEDED) return
    const p = deleteProblem(failure)
    if (p.gone) return leave()
    setNote(p.words)
    setNeedsCheck(p.check)
  }
  // A check that finds the account gone is the answer the delete did not give.
  const recheck = async (): Promise<void> => {
    if ((await verify.run(id)) === 'absent') leave()
  }
  return { pending: del.state.pending, note, needsCheck, verify, run, recheck, clear, open, setOpen }
}
type Deleting = ReturnType<typeof useDelete>

function DeleteDialog({ id, open, onOpenChange, del, blocked }: { id: string; open: boolean; onOpenChange: (o: boolean) => void; del: Deleting; blocked: boolean }) {
  const { t } = useTranslation(NS)
  return (
    <AlertDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('form.deleteTitle', { id })}
      description={t('form.deleteBody')}
      cancelLabel={t('form.cancel')}
      confirmLabel={t('form.deleteConfirm')}
      pending={del.pending || blocked}
      onConfirm={() => void del.run()}
    >
      {del.note ? (
        <div role="status" aria-live="polite">
          <Line tone="bad">{t(`form.w.${del.note}`)}</Line>
          {del.needsCheck ? <Verify id={id} verify={del.verify} existing onRun={() => void del.recheck()} /> : null}
        </div>
      ) : null}
    </AlertDialog>
  )
}
