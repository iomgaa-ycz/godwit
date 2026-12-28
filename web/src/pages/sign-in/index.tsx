import { useNavigate, useRouter, useSearch } from '@tanstack/react-router'
import { Eye, EyeOff, Loader2 } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { safeNext } from '../../app/session'
import { GodwitEmblem } from '../../components/shell/Wordmark'
import { Button } from '../../components/ui/button'
import { Field, Input, useFieldId } from '../../components/ui/field'
import { Note } from '../../components/ui/note'
import { signIn, useAction, useSession } from '../../data'
import './sign-in.css'

const MESSAGE: Record<string, string> = {
  unauthorized: 'signIn.invalid',
  banned: 'signIn.banned',
  insecure_transport: 'signIn.insecureTransport',
  cross_origin: 'signIn.crossOrigin',
  remote_disabled: 'signIn.remoteDisabled',
  login_not_effective: 'signIn.notEffective',
}

const ENTRY_FRACTIONS = [0.06, 0.15, 0.24, 0.35, 0.47, 0.59, 0.71, 0.83, 0.94] as const

export default function SignInPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const router = useRouter()
  const { next } = useSearch({ from: '/sign-in' })
  const { expired } = useSession()
  const [key, setKey] = useState('')
  const [shown, setShown] = useState(false)
  const [run, state] = useAction(signIn)
  const id = useFieldId('key')
  const gradIn = useId()
  const gradOut = useId()
  const stageRef = useRef<HTMLDivElement | null>(null)
  const birdRef = useRef<HTMLDivElement | null>(null)
  const [geom, setGeom] = useState<{ w: number; h: number; cx: number; beakY: number } | null>(null)

  useEffect(() => {
    const stage = stageRef.current
    const bird = birdRef.current
    if (!stage || !bird || typeof ResizeObserver === 'undefined') return
    const measure = () => {
      const s = stage.getBoundingClientRect()
      if (s.width < 900 || s.height < 200) {
        setGeom(null)
        return
      }
      const b = bird.getBoundingClientRect()
      setGeom({
        w: s.width,
        h: s.height,
        cx: b.left - s.left + b.width / 2,
        beakY: b.top - s.top + b.height * (15.1 / 38),
      })
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(stage)
    ro.observe(bird)
    window.addEventListener('resize', measure)
    return () => {
      ro.disconnect()
      window.removeEventListener('resize', measure)
    }
  }, [])

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (key === '' || state.pending) return
    if ((await run(key)) === 'ok') void navigate({ ...safeNext(next, router), replace: true } as unknown as Parameters<typeof navigate>[0])
  }

  return (
    <div ref={stageRef} className="signin-stage">
      {geom ? (
        <svg className="signin-silk" width={geom.w} height={geom.h} viewBox={`0 0 ${geom.w} ${geom.h}`} fill="none" aria-hidden="true">
          <defs>
            <linearGradient id={gradIn} x1="0" y1="0" x2={geom.cx - 18} y2="0" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stopColor="var(--color-mark)" stopOpacity="0" />
              <stop offset="40%" stopColor="var(--color-mark)" stopOpacity="0.34" />
              <stop offset="100%" stopColor="var(--color-mark)" stopOpacity="0.68" />
            </linearGradient>
            <linearGradient id={gradOut} x1={geom.cx + 22} y1="0" x2={geom.w} y2="0" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stopColor="var(--color-ink)" stopOpacity="0.85" />
              <stop offset="55%" stopColor="var(--color-ink)" stopOpacity="0.28" />
              <stop offset="100%" stopColor="var(--color-ink)" stopOpacity="0" />
            </linearGradient>
          </defs>
          {ENTRY_FRACTIONS.map((frac) => {
            const y0 = frac * geom.h
            const meet = Math.max(120, geom.cx - 190)
            const c1x = meet * 0.48
            const c2x = meet * 0.72
            return (
              <path
                key={frac}
                d={`M0 ${y0.toFixed(1)} C${c1x.toFixed(1)} ${y0.toFixed(1)} ${c2x.toFixed(1)} ${geom.beakY.toFixed(1)} ${meet.toFixed(1)} ${geom.beakY.toFixed(1)} L${(geom.cx - 18).toFixed(1)} ${geom.beakY.toFixed(1)}`}
                stroke={`url(#${gradIn})`}
                strokeWidth="1"
              />
            )
          })}
          <line
            x1={geom.cx + 22}
            y1={geom.beakY}
            x2={geom.w}
            y2={geom.beakY}
            stroke={`url(#${gradOut})`}
            strokeWidth="1.25"
          />
        </svg>
      ) : null}

      <form className="signin" onSubmit={submit}>
        <div ref={birdRef} className="signin__emblem" aria-hidden="true">
          <GodwitEmblem size={56} />
        </div>
        <div className="signin__head">
          <h1 className="signin__title">{t('signIn.title')}</h1>
          <p className="signin__sub">{t('signIn.console')}</p>
        </div>
        {expired ? <Note>{t('signIn.expired')}</Note> : null}
        <Field label={t('signIn.key')} htmlFor={id} error={state.error ? t(MESSAGE[state.error] ?? 'signIn.incomplete') : undefined}>
          <Input
            id={id}
            type={shown ? 'text' : 'password'}
            size="lg"
            autoFocus
            autoComplete="current-password"
            autoCapitalize="none"
            spellCheck={false}
            value={key}
            invalid={!!state.error}
            onChange={(e) => setKey(e.target.value)}
            suffix={
              <Button variant="ghost" size="xs" icon aria-label={t(shown ? 'signIn.hide' : 'signIn.show')} onClick={() => setShown(!shown)}>
                {shown ? <EyeOff size={16} strokeWidth={2} aria-hidden="true" /> : <Eye size={16} strokeWidth={2} aria-hidden="true" />}
              </Button>
            }
          />
        </Field>
        <Button type="submit" variant="primary" size="lg" className="signin__submit" disabled={key === '' || state.pending} aria-busy={state.pending}>
          {state.pending ? <Loader2 size={14} strokeWidth={2} className="spin" aria-hidden="true" /> : null}
          {t('signIn.submit')}
        </Button>
      </form>
    </div>
  )
}
