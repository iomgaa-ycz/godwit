import { useNavigate } from '@tanstack/react-router'
import { ChevronRight } from 'lucide-react'
import { useCallback, useEffect, useRef } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { AppLinkTo } from '../../components/ui/app-link'
import { Na } from '../../components/ui/page'
import { Sheet, SheetSection } from '../../components/ui/sheet'
import { fmtInt } from '../../lib/format'
import { plainLink, settingsLink, type AppLink } from '../../lib/links'
import { usePlugins } from '../../data'
import { slotRows, type SlotRow } from '../../data/views/settings'
import { NS } from './i18n'
import { SectionHead, State } from './parts'

const GO: Record<string, { link: AppLink; key: string }> = {
  policy: { link: settingsLink('policies'), key: 'policy' },
  auth: { link: settingsLink('keys'), key: 'auth' },
  upstream: { link: plainLink('/accounts'), key: 'upstream' },
}

/** The slot's name in words, the contract's own name kept for the hover. */
const useSlotWord = () => {
  const { t } = useTranslation(NS)
  return (slot: string) => t(`plugins.slot.${slot}`, { defaultValue: slot })
}

/** One slot: a row that opens its plugins (`?slot=`). The node is filled where a plugin is at work. */
function SlotLine({ info, selected }: { info: SlotRow; selected: boolean }) {
  const { t } = useTranslation(NS)
  const word = useSlotWord()(info.slot)
  const on = info.plugins.filter((p) => p.enabled)
  return (
    <li className="set-flow__item">
      <AppLinkTo link={settingsLink('plugins', { slot: info.slot })} resetScroll={false} data-slot={info.slot} className={['set-flow__row', on.length === 0 ? 'is-empty' : '', selected ? 'is-selected' : ''].filter(Boolean).join(' ')} aria-current={selected ? 'true' : undefined} aria-label={t('plugins.open', { slot: word })} title={info.slot}>
        <span className="set-flow__node" aria-hidden="true" />
        <span className="set-flow__word">{word}</span>
        <span className="set-flow__ids">
          {on.length > 0 ? (
            on.map((p) => (
              <span key={p.id} className="mono set-chip">
                {p.id}
              </span>
            ))
          ) : (
            <Na label={t('plugins.none')} />
          )}
        </span>
        <ChevronRight size={16} strokeWidth={2} aria-hidden="true" className="set-flow__chev" />
      </AppLinkTo>
    </li>
  )
}

/** The slots a call passes, strung on one line, or the ones beside it. */
function Segment({ path, label, rows, selected }: { path?: boolean; label: string; rows: SlotRow[]; selected: string | undefined }) {
  const { t } = useTranslation(NS)
  if (rows.length === 0) return null
  return (
    <div className="set-flow__seg">
      <div className="set-flow__label">
        <span>{label}</span>
        <span>{t('plugins.enabled')}</span>
      </div>
      <ol className={path ? 'set-flow__rows is-path' : 'set-flow__rows'}>
        {rows.map((s) => (
          <SlotLine key={s.slot} info={s} selected={selected === s.slot} />
        ))}
      </ol>
    </div>
  )
}

/** A plugin of the slot: its id, a line of what it does when known, whether it is built in and whether it is enabled. */
function PluginLine({ id, builtin, enabled }: SlotRow['plugins'][number]) {
  const { t, i18n } = useTranslation(NS)
  const descKey = `plugins.desc.${id}`
  const desc = i18n.exists(`${NS}:${descKey}`) ? t(descKey) : null
  return (
    <li className={enabled ? 'set-plug' : 'set-plug is-off'}>
      <div className="set-plug__main">
        <span className="mono set-plug__id">{id}</span>
        {desc ? <span className="set-plug__desc">{desc}</span> : null}
      </div>
      <span className="set-plug__status">
        <State on={enabled}>{enabled ? t('plugins.drawer.on') : t('plugins.drawer.off')}</State>
      </span>
      <span className="set-plug__n">{builtin ? t('plugins.drawer.builtin') : t('plugins.drawer.extra')}</span>
    </li>
  )
}

/** The slot's plugins, beside the list on a wide screen and under it on a narrow one. Esc, the close button or a press outside closes it. */
function SlotDetail({ info, onClose, keepOpenOn, returnFocus }: { info: SlotRow; onClose: () => void; keepOpenOn: (target: Element) => boolean; returnFocus: () => HTMLElement | null }) {
  const { t, i18n } = useTranslation(NS)
  const word = useSlotWord()(info.slot)
  const ref = useRef<HTMLDivElement>(null)
  const on = info.plugins.filter((p) => p.enabled).length
  const go = GO[info.slot]
  useEffect(() => {
    const el = ref.current
    if (el && window.matchMedia?.('(max-width: 1199px)').matches) el.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  }, [info.slot])
  return (
    <Sheet
      ref={ref}
      open
      onOpenChange={(o) => {
        if (!o) onClose()
      }}
      className="panel set-slot"
      title={word}
      description={
        <>
          <span className="mono">{info.slot}</span>
          <span className="sep">·</span>
          {t(`plugins.slotDesc.${info.slot}`, { defaultValue: '' })}
        </>
      }
      keepOpenOn={keepOpenOn}
      returnFocus={returnFocus}
      footer={
        go ? (
          <AppLinkTo link={go.link} className="link">
            {t(`plugins.drawer.go.${go.key}`)}
          </AppLinkTo>
        ) : undefined
      }
    >
      <div className="set-slot__body">
        <SheetSection title={t('plugins.drawer.plugins')} aside={t('plugins.drawer.enabled', { on: fmtInt(on, i18n.language), all: fmtInt(info.plugins.length, i18n.language) })}>
          <div className="set-plugs">
            <div className="set-plugs__head" aria-hidden="true">
              <span>{t('plugins.drawer.col.plugin')}</span>
              <span>{t('plugins.drawer.col.state')}</span>
              <span className="num">{t('plugins.drawer.col.kind')}</span>
            </div>
            <ul className="set-plugs__list">
              {info.plugins.map((p) => (
                <PluginLine key={p.id} {...p} />
              ))}
            </ul>
          </div>
        </SheetSection>
        <p className="set-drawer__note">
          <Trans t={t} i18nKey="plugins.drawer.foot" components={{ s: <span className="mono" /> }} />
        </p>
      </div>
    </Sheet>
  )
}

/** 插件: the fourteen slots in their fixed order; a slot opens its plugins in the drawer (`?slot=`). */
export function PluginsSection({ slot }: { slot: string | undefined }) {
  const { t } = useTranslation(NS)
  const navigate = useNavigate()
  const query = usePlugins()
  const close = useCallback(() => void navigate({ to: '/settings', search: { section: 'plugins' }, resetScroll: false }), [navigate])
  const flow = useRef<HTMLDivElement>(null)
  const rows = query.data ? slotRows(query.data) : []
  const open = slot ? rows.find((r) => r.slot === slot) : undefined
  const keepOpenOn = (el: Element) => (flow.current?.contains(el) ?? false) || el.closest('a[href]') !== null
  const returnFocus = () => (open ? (flow.current?.querySelector<HTMLElement>(`[data-slot="${open.slot}"]`) ?? null) : null)
  return (
    <section className="set-sec" aria-labelledby="set-plugins">
      <SectionHead id="set-plugins" title={t('nav.plugins')} sub={t('plugins.sub')} />
      <StaleNote query={query} />
      {query.data ? (
        <div className={open ? 'set-plugins is-open' : 'set-plugins'}>
          <div ref={flow} className="panel set-flow" role="group" aria-label={t('plugins.label')}>
            <Segment path label={t('plugins.seg.path')} rows={rows.filter((r) => r.onPath)} selected={open?.slot} />
            <Segment label={t('plugins.seg.beside')} rows={rows.filter((r) => !r.onPath)} selected={open?.slot} />
          </div>
          {open ? <SlotDetail info={open} onClose={close} keepOpenOn={keepOpenOn} returnFocus={returnFocus} /> : null}
        </div>
      ) : (
        <DataState query={query} framed />
      )}
    </section>
  )
}
