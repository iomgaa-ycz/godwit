import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { liveNow, useSession, type ActionState, type createMyToken, type WireNewToken, type WirePermission } from '../../data'
import { Button } from '../ui/button'
import { Checkbox } from '../ui/checkbox'
import { Field, Input, Select, useFieldId } from '../ui/field'
import { Note } from '../ui/note'
import { BrowserOnly } from './BrowserOnly'
import { problemOf } from './problem'

const DAY = 86_400_000
const LIFETIMES = ['never', '30', '90', '365', 'custom'] as const
type Lifetime = (typeof LIFETIMES)[number]
const NAME_MAX = 128

/** An instant as the contract writes it, UTC to the second; null for one that is not a date. */
const instant = (ms: number): string | null => (Number.isNaN(ms) ? null : new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z'))

/** What a new token is called, may do and how long it lasts. It can do no more than the session that makes it. */
export function TokenForm({ state, onSubmit, onCancel }: { state: ActionState<WireNewToken>; onSubmit: (body: Parameters<typeof createMyToken>[0]) => void; onCancel: () => void }) {
  const { t } = useTranslation()
  const mine = useSession().capabilities?.permissions ?? []
  const id = useFieldId('token')
  const [name, setName] = useState('')
  const [off, setOff] = useState<ReadonlySet<WirePermission>>(new Set())
  const [life, setLife] = useState<Lifetime>('never')
  const [until, setUntil] = useState('')
  const [late, setLate] = useState(false)
  const picked = mine.filter((p) => !off.has(p))
  const label = name.trim()
  const fits = label !== '' && [...label].length <= NAME_MAX
  const ready = fits && picked.length > 0 && (life !== 'custom' || until !== '') && !state.pending
  const problem = state.cls === 'U' ? t('tokens.createUnknown') : problemOf(t, state, { bad_request: 'tokens.refused', forbidden: 'tokens.forbidden', browser_session_required: 'tokens.browserOnly' }, 'tokens.createFailed')

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!ready) return
    const now = liveNow()
    const end = life === 'never' ? null : life === 'custom' ? new Date(until).getTime() : now + Number(life) * DAY
    if (end !== null && !(end > now)) return setLate(true)
    onSubmit({ name: label, permissions: picked, expires_at: end === null ? null : instant(end) })
  }

  return (
    <form className="acct-form acct-form--token" aria-label={t('tokens.new')} onSubmit={submit}>
      <BrowserOnly>{t('tokens.browserOnly')}</BrowserOnly>
      {problem ? <Note tone="error">{problem}</Note> : null}
      <Field label={t('tokens.name')} htmlFor={`${id}-name`} error={label !== '' && !fits ? t('tokens.nameLong') : undefined}>
        <Input id={`${id}-name`} size="md" autoFocus autoComplete="off" value={name} invalid={label !== '' && !fits} onChange={(e) => setName(e.target.value)} />
      </Field>
      <fieldset className="acct-perms">
        <legend className="field__label">{t('tokens.permissions')}</legend>
        <div className="acct-perms__head">
          <span className="tnum">{t('tokens.picked', { n: picked.length, all: mine.length })}</span>
          <Button variant="ghost" size="xs" onClick={() => setOff(picked.length === mine.length ? new Set(mine) : new Set())}>
            {t(picked.length === mine.length ? 'tokens.pickNone' : 'tokens.pickAll')}
          </Button>
        </div>
        {mine.map((p) => (
          <Checkbox
            key={p}
            checked={!off.has(p)}
            aside={<span className="mono">{p}</span>}
            onChange={(on) => {
              const next = new Set(off)
              if (on) next.delete(p)
              else next.add(p)
              setOff(next)
            }}
          >
            {t(`permission.${p}`)}
          </Checkbox>
        ))}
      </fieldset>
      <Field label={t('tokens.lifetime')} htmlFor={`${id}-life`}>
        <Select id={`${id}-life`} size="md" value={life} onChange={(e) => setLife(e.target.value as Lifetime)}>
          {LIFETIMES.map((l) => (
            <option key={l} value={l}>
              {l === 'never' || l === 'custom' ? t(`tokens.life.${l}`) : t('tokens.life.days', { n: l })}
            </option>
          ))}
        </Select>
      </Field>
      {life === 'custom' ? (
        <Field label={t('tokens.until')} htmlFor={`${id}-until`} error={late ? t('tokens.untilPast') : undefined}>
          <Input
            id={`${id}-until`}
            type="datetime-local"
            size="md"
            value={until}
            invalid={late}
            onChange={(e) => {
              setLate(false)
              setUntil(e.target.value)
            }}
          />
        </Field>
      ) : null}
      <div className="acct-form__acts">
        <Button variant="secondary" size="sm" disabled={state.pending} onClick={onCancel}>
          {t('tokens.cancel')}
        </Button>
        <Button type="submit" variant="primary" size="sm" disabled={!ready} aria-busy={state.pending}>
          {t('tokens.create')}
        </Button>
      </div>
    </form>
  )
}
