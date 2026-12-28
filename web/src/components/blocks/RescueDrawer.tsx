import { useRouterState } from '@tanstack/react-router'
import type { TFunction } from 'i18next'
import { ArrowRight, Check, CircleDot, RefreshCw, ShieldAlert } from 'lucide-react'
import { useEffect, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useCallDetail } from '../../data'
import { classifyRescue, type RescuePlan, type RescueTone } from '../../data/views/rescue'
import { fmtInt, fmtWaitParts } from '../../lib/format'
import { callLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useStore } from '../../lib/store'
import { AppLinkTo } from '../ui/app-link'
import { buttonClass } from '../ui/button'
import { Sheet } from '../ui/sheet'
import { DataState } from './DataState'
import { closeRescueDrawer, rescueStore, type RescuePreviewTarget } from './rescueHost'

interface RenderedStep {
  key: string
  title: string
  body: ReactNode
  detail: ReactNode
  tone: RescueTone
}

function formatBlockedReason(t: TFunction, category: string | null, status: number | null): string {
  const cat = category ? t(`category.${category}`, { defaultValue: category }) : t('rescue.upstreamError')
  return status ? `${cat} · HTTP ${status}` : cat
}

function renderPlan(plan: RescuePlan, t: TFunction, lang: string): readonly RenderedStep[] {
  const { step1, step2, step3 } = plan

  const modelOrDash = (model: string | null): ReactNode =>
    model ? <span className={monoClass(model)}>{model}</span> : '—'

  const renderStep1 = (): RenderedStep => {
    if (step1.kind === 'attempted') {
      let detail: ReactNode
      switch (step1.detail.kind) {
        case 'blocked': {
          const reason = formatBlockedReason(t, step1.detail.category, step1.detail.status)
          detail = t(step1.detail.awaitingNext ? 'rescue.step1.blockedWaiting' : 'rescue.step1.blocked', { reason })
          break
        }
        case 'delivered':
          detail = t('rescue.step1.delivered')
          break
        case 'awaitingResponse':
          detail = t('rescue.step1.awaitingResponse')
          break
        case 'notCompleted': {
          const reason =
            (step1.detail.why ? t(`reasonShort.${step1.detail.why}`, { defaultValue: step1.detail.why }) : null) ??
            (step1.detail.category ? t(`category.${step1.detail.category}`, { defaultValue: step1.detail.category }) : null) ??
            t(`result.${step1.detail.outcome}`)
          detail = t('rescue.step1.notCompleted', { reason })
          break
        }
      }
      return {
        key: 'step-1',
        title: t('rescue.step1.titleAttempt'),
        body: step1.account ? <span className={monoClass(step1.account)}>{step1.account}</span> : modelOrDash(step1.model),
        detail,
        tone: step1.tone,
      }
    }
    if (step1.kind === 'sentNoDetail') {
      return {
        key: 'step-1',
        title: t('rescue.step1.titleAttempt'),
        body: modelOrDash(step1.model),
        detail: t('rescue.step1.sentNoDetail'),
        tone: step1.tone,
      }
    }
    const intakeReason =
      (step1.why ? t(`reasonShort.${step1.why}`, { defaultValue: step1.why }) : null) ?? t(`result.${step1.outcome}`)
    return {
      key: 'step-1',
      title: t('rescue.step1.titleIntake'),
      body: modelOrDash(step1.model),
      detail: step1.running ? t('rescue.step1.waitingAccount') : t('rescue.step1.notSent', { reason: intakeReason }),
      tone: step1.tone,
    }
  }

  const renderStep2 = (): RenderedStep => {
    let body: ReactNode
    switch (step2.body.kind) {
      case 'none':
        body = t('rescue.step2.none')
        break
      case 'counts': {
        const parts = [
          step2.body.attempts > 0 ? t('rescue.step2.attempts', { count: step2.body.attempts, n: fmtInt(step2.body.attempts, lang) }) : null,
          step2.body.switches > 0 ? t('rescue.step2.switches', { count: step2.body.switches, n: fmtInt(step2.body.switches, lang) }) : null,
          step2.body.waits > 0 ? t('rescue.step2.waits', { count: step2.body.waits, n: fmtInt(step2.body.waits, lang) }) : null,
        ].filter((part): part is string => part !== null)
        body = <span className="tnum">{parts.join(' · ')}</span>
        break
      }
      case 'runningQueued':
        body = t('rescue.step2.runningQueued')
        break
      case 'runningWaiting':
        body = t('rescue.step2.runningWaiting')
        break
      case 'endedWaited':
        body = <span className="tnum">{t('rescue.step2.endedWaited', { dur: fmtWaitParts(step2.body.waitMs, lang) })}</span>
        break
    }

    let detail: ReactNode
    switch (step2.detail.kind) {
      case 'chain': {
        const { accounts, omitted, gapIndex } = step2.detail
        const nodes: ReactNode[] = []
        accounts.forEach((account, i) => {
          if (omitted > 0 && gapIndex === i) {
            nodes.push(
              <span key="omitted" className="muted tnum">
                {t('rescue.step2.omitted', { count: omitted, n: fmtInt(omitted, lang) })}
              </span>,
            )
          }
          nodes.push(
            <span key={`${account ?? 'x'}-${i}`} className={account ? monoClass(account) : undefined}>
              {account ?? '?'}
            </span>,
          )
        })
        if (omitted > 0 && gapIndex === accounts.length) {
          nodes.push(
            <span key="omitted-tail" className="muted tnum">
              {t('rescue.step2.omitted', { count: omitted, n: fmtInt(omitted, lang) })}
            </span>,
          )
        }
        detail = (
          <span className="rescue-step__chain">
            {nodes.map((node, idx) => (
              <span key={idx}>
                {idx > 0 ? ' → ' : null}
                {node}
              </span>
            ))}
          </span>
        )
        break
      }
      case 'noDetail':
        detail = t('rescue.step2.noDetail')
        break
      case 'waitingInQueue':
        detail = t('rescue.step2.waitingInQueue')
        break
      case 'waitingForAccount':
        detail = t('rescue.step2.waitingForAccount')
        break
      case 'endedWhileWaiting':
        detail = t('rescue.step2.endedWhileWaiting')
        break
      case 'notRouted':
        detail = t(step2.detail.running ? 'rescue.step2.awaitingAccount' : 'rescue.step2.notRouted')
        break
      case 'singlePath':
        detail = t('rescue.step2.singlePath')
        break
    }

    return { key: 'step-2', title: t('rescue.step2.title'), body, detail, tone: step2.tone }
  }

  const renderStep3 = (): RenderedStep => {
    const whyWord = step3.why ? t(`reasonShort.${step3.why}`, { defaultValue: step3.why }) : null
    let body: ReactNode
    if (step3.running) {
      const phaseWord = step3.phase ? t(`rescue.phase.${step3.phase}`) : null
      body = (
        <>
          {t('result.running')}
          {phaseWord ? ` · ${phaseWord}` : null}
        </>
      )
    } else if (step3.outcome === 'first_try' || step3.outcome === 'recovered') {
      body = (
        <>
          {t('rescue.step3.delivered')}
          {step3.deliveredAccount ? (
            <>
              {' · '}
              <span className={monoClass(step3.deliveredAccount)}>{step3.deliveredAccount}</span>
            </>
          ) : null}
        </>
      )
    } else {
      body = (
        <>
          {t(`result.${step3.outcome}`)}
          {whyWord ? ` · ${whyWord}` : null}
        </>
      )
    }

    const durText = t(step3.running ? 'rescue.step3.elapsed' : 'rescue.step3.duration', {
      dur: fmtWaitParts(step3.durationMs, lang),
    })

    return {
      key: 'step-3',
      title: t(step3.running ? 'rescue.step3.titleCurrent' : 'rescue.step3.titleFinal'),
      body,
      detail: (
        <span className="tnum">
          {durText}
          {step3.status !== null ? ` · HTTP ${step3.status}` : ''}
        </span>
      ),
      tone: step3.tone,
    }
  }

  return [renderStep1(), renderStep2(), renderStep3()] as const
}

function StepIcon({ tone }: { tone: RescueTone }) {
  if (tone === 'ok') return <Check size={15} strokeWidth={2.2} />
  if (tone === 'warn') return <RefreshCw size={14} strokeWidth={2} />
  if (tone === 'bad') return <ShieldAlert size={15} strokeWidth={2} />
  return <CircleDot size={14} strokeWidth={2} />
}

function RescueDrawerBody({ target }: { target: RescuePreviewTarget }) {
  const { t, i18n } = useTranslation()
  const query = useCallDetail(target.id, target.processStart)
  const call = query.data
  const steps = call ? renderPlan(classifyRescue(call), t, i18n.language) : null

  return (
    <Sheet
      open
      onOpenChange={(o) => {
        if (!o) closeRescueDrawer()
      }}
      returnFocus={() => {
        if (target.opener?.isConnected) return target.opener
        if (target.fallbackOpener?.isConnected) return target.fallbackOpener
        return null
      }}
      className="sheet sheet--floating rescue-sheet"
      title={
        <>
          {t('rescue.title')}
          <span className={monoClass(target.id)}>{target.id}</span>
        </>
      }
      description={
        target.model ? (
          <>
            <span className={monoClass(target.model)}>{target.model}</span>
            {target.project ? ` · ${target.project}` : null}
          </>
        ) : undefined
      }
      footer={
        <AppLinkTo link={callLink(target.id, target.processStart)} className={buttonClass('secondary', 'sm')} onClick={() => closeRescueDrawer()}>
          {t('rescue.openDetail')}
          <ArrowRight size={14} strokeWidth={2} aria-hidden="true" />
        </AppLinkTo>
      }
    >
      {!call ? (
        <DataState query={query} />
      ) : (
        <ol className="rescue-steps">
          {steps?.map((s) => (
            <li key={s.key} className={`rescue-step rescue-step--${s.tone}`}>
              <span className="rescue-step__node" aria-hidden="true">
                <StepIcon tone={s.tone} />
              </span>
              <div className="rescue-step__content">
                <div className="rescue-step__title">{s.title}</div>
                <div className="rescue-step__body">{s.body}</div>
                <div className="rescue-step__detail">{s.detail}</div>
              </div>
            </li>
          ))}
        </ol>
      )}
    </Sheet>
  )
}

export function RescueDrawerHost() {
  const target = useStore(rescueStore)
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const prevPath = useRef(pathname)

  useEffect(() => {
    if (prevPath.current !== pathname) {
      prevPath.current = pathname
      if (rescueStore.get() !== null) closeRescueDrawer()
    }
  }, [pathname])

  useEffect(() => {
    return () => {
      if (rescueStore.get() !== null) closeRescueDrawer()
    }
  }, [])

  if (!target) return null
  return <RescueDrawerBody key={`${target.id}@${target.processStart}`} target={target} />
}
