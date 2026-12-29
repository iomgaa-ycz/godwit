import { ChevronRight } from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { PresetName } from '../../components/data/names'
import { StateLabel } from '../../components/data/StateLabel'
import { Chip } from '../../components/ui/badge'
import { DescList, Na } from '../../components/ui/page'
import { Sheet, SheetSection } from '../../components/ui/sheet'
import { useLiveNow, type MySource } from '../../data'
import { modelKey } from '../../data/views/accounts'
import { hoursOf } from '../../data/views/strip'
import { fmtCountdown, fmtInt, fmtSpan, fmtWhole } from '../../lib/format'
import { monoClass } from '../../lib/mono'
import type { OwnLoad } from './data'
import { NS } from './i18n'

interface Seat {
  source: MySource
  /** Whether it can serve this model now: the account as a whole can, and this model of it does not cool. */
  callable: boolean
  state: MySource['state']
  until: string | null
}

export interface OwnModel {
  key: string
  name: string
  seats: Seat[]
  callable: number
  /** The seat whose state stands for the model: a normal one that can serve, any that can, else the first to be back. */
  lead: Seat
  active: number
  queued: number
  tags: string[]
}

function seatOf(source: MySource, key: string): Seat {
  const cooled = source.model_cooldowns.find((c) => modelKey(c.model) === key)
  const own = { source, state: source.state, until: source.cooldown_until }
  if (cooled) return source.state === 'normal' || source.state === 'quota_tight' || source.state === 'low_balance' ? { source, callable: false, state: 'cooling', until: cooled.until } : { ...own, callable: false }
  return { ...own, callable: source.scoped_callable }
}

const order = (s: Seat): number => (s.callable ? (s.state === 'normal' ? 0 : 1) : s.until !== null ? 2 : 3)
const earlier = (a: Seat, b: Seat): number => order(a) - order(b) || (a.until === null || b.until === null ? 0 : Date.parse(a.until) - Date.parse(b.until))

/** The models the user may call, by name: one row for a model whatever its case, over all the accounts that serve it. */
export function ownModels(sources: readonly MySource[]): OwnModel[] {
  const by = new Map<string, { name: string; sources: MySource[] }>()
  for (const source of sources) {
    for (const name of source.models) {
      const key = modelKey(name)
      const row = by.get(key)
      if (!row) by.set(key, { name, sources: [source] })
      else if (!row.sources.includes(source)) row.sources.push(source)
    }
  }
  return [...by]
    .map(([key, row]) => {
      const seats = row.sources.map((s) => seatOf(s, key)).sort(earlier)
      return {
        key,
        name: row.name,
        seats,
        callable: seats.filter((s) => s.callable).length,
        lead: seats[0],
        active: row.sources.reduce((n, s) => n + s.admission.active, 0),
        queued: row.sources.reduce((n, s) => n + s.admission.queued, 0),
        tags: [...new Set(row.sources.flatMap((s) => s.matched_source_tags))].sort(),
      }
    })
    .sort((a, b) => a.name.localeCompare(b.name, 'en'))
}

/** How long until an account is back, second by second. */
function Countdown({ until }: { until: string }) {
  const { t } = useTranslation()
  const left = Date.parse(until) - useLiveNow()
  return left > 0 ? <span className="tnum">{t('common.recoversIn', { left: fmtCountdown(left) })}</span> : null
}

function State({ state, until }: { state: MySource['state']; until: string | null }) {
  return <StateLabel state={state} compact suffix={until === null ? undefined : <Countdown until={until} />} />
}

/** The day of a model as the user's own calls made it: an hour is green by how many ended in it, with a red cap where one was not recovered. */
function Strip({ model, load }: { model: OwnModel; load: OwnLoad | null }) {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const buckets = load?.of(model.key) ?? null
  if (load === null || buckets === null) {
    return (
      <div className="band my-strip" role="img" aria-label={t('models.stripReading', { model: model.name })}>
        {Array.from({ length: 24 }, (_, i) => (
          <span key={i} className="band__hour band__hour--quiet" />
        ))}
      </div>
    )
  }
  const hours = hoursOf([], load.window, { window: load.window, bucket_ms: load.bucket_ms, buckets }, 24)
  const sum = (of: (h: (typeof hours)[number]) => number) => fmtInt(hours.reduce((n, h) => n + of(h), 0), lang)
  return (
    <div className="band my-strip" role="img" aria-label={t('models.stripLabel', { model: model.name, calls: sum((h) => h.calls ?? 0), lost: sum((h) => h.lost) })}>
      {hours.map((h) => {
        const span = fmtSpan(h.from, h.to, lang)
        const title = h.calls === null || h.state === 'none' ? span : t(h.lost > 0 ? 'models.hourLost' : 'models.hour', { span, calls: fmtInt(h.calls, lang), lost: fmtInt(h.lost, lang) })
        return <span key={h.from} title={title} className={['band__hour', `band__hour--${h.state === 'active' ? `on-${h.shade}` : h.state}`, h.lost > 0 ? 'has-lost' : ''].filter(Boolean).join(' ')} />
      })}
    </div>
  )
}

function Row({ model, load, ledger, open, controls, onOpen }: { model: OwnModel; load: OwnLoad | null; ledger: boolean; open: boolean; controls: string; onOpen: (opener: HTMLElement) => void }) {
  const { t, i18n } = useTranslation(NS)
  const n = (v: number) => fmtInt(v, i18n.language)
  const button = useRef<HTMLButtonElement>(null)
  // The hours stand over the button to say their counts, so the row takes the press wherever it lands; one on the button, or a key, comes up to it.
  return (
    <li className="my-model" onClick={() => button.current && onOpen(button.current)}>
      <button ref={button} type="button" className="my-model__row" aria-expanded={open} aria-controls={open ? controls : undefined} aria-label={t('models.open', { model: model.name })} />
      <div className="my-model__id">
        <span className={['my-model__name', monoClass(model.name)].filter(Boolean).join(' ')}>{model.name}</span>
        {model.tags.length > 0 ? (
          <span className="my-chips">
            {model.tags.map((tag) => (
              <Chip key={tag}>{tag}</Chip>
            ))}
          </span>
        ) : null}
      </div>
      <div className="my-model__day">{ledger ? <Strip model={model} load={load} /> : <span className="my-note">{t('models.stripOff')}</span>}</div>
      <div className="my-model__now">
        <State state={model.lead.state} until={model.callable > 0 ? null : model.lead.until} />
        <span className="my-model__live tnum">
          <span>{t('models.sources', { n: n(model.callable), all: n(model.seats.length) })}</span>
          <span>{t('models.flight', { n: n(model.active) })}</span>
          <span>{t('models.queued', { n: n(model.queued) })}</span>
        </span>
      </div>
      <ChevronRight className="my-model__chev" size={14} strokeWidth={2} aria-hidden="true" />
    </li>
  )
}

/** One account the user may use, only what the gateway tells of it to them. */
function Source({ source }: { source: MySource }) {
  const { t, i18n } = useTranslation(NS)
  const chips = (list: readonly string[]) => (
    <span className="my-chips">
      {list.map((v) => (
        <Chip key={v}>{v}</Chip>
      ))}
    </span>
  )
  const at = (iso: string) => <span className="tnum">{fmtWhole(iso)}</span>
  return (
    <SheetSection title={<span className={monoClass(source.id)}>{source.id}</span>} aside={<State state={source.state} until={source.cooldown_until} />}>
      <DescList
        columns={2}
        items={[
          { label: t('source.preset'), value: source.preset === null ? t('source.custom') : <PresetName id={source.preset} /> },
          { label: t('source.callable'), value: t(source.scoped_callable ? 'common.yes' : 'common.no') },
          { label: t('source.active'), value: <span className="tnum">{fmtInt(source.admission.active, i18n.language)}</span> },
          { label: t('source.queued'), value: <span className="tnum">{fmtInt(source.admission.queued, i18n.language)}</span> },
          { label: t('source.breaker'), value: t(`source.breakerState.${source.breaker_state}`) },
          { label: t('source.cooling'), value: source.cooldown_until === null ? <Na /> : at(source.cooldown_until) },
          { label: t('source.tags'), value: source.matched_source_tags.length > 0 ? chips(source.matched_source_tags) : <span className="muted">{t('source.noTags')}</span>, wide: true },
          { label: t('source.models'), value: chips(source.models), wide: true },
          ...(source.model_cooldowns.length > 0
            ? [
                {
                  label: t('source.modelCooling'),
                  wide: true,
                  value: (
                    <ul className="my-cooling">
                      {source.model_cooldowns.map((c) => (
                        <li key={c.model}>
                          <span className={monoClass(c.model)}>{c.model}</span>
                          {at(c.until)}
                        </li>
                      ))}
                    </ul>
                  ),
                },
              ]
            : []),
        ]}
      />
    </SheetSection>
  )
}

/** The models as rows; a row opens a panel beside the page with the accounts behind the model. */
export function OwnModels({ models, load, ledger }: { models: readonly OwnModel[]; load: OwnLoad | null; ledger: boolean }) {
  const { t, i18n } = useTranslation(NS)
  const [open, setOpen] = useState<string | null>(null)
  const opener = useRef<HTMLElement | null>(null)
  const panel = useId()
  const shown = open === null ? undefined : models.find((m) => m.key === open)
  return (
    <>
      <div className="my-models__cols" aria-hidden="true">
        <span>{t('col.model')}</span>
        <span>{t('models.strip')}</span>
        <span>{t('source.state')}</span>
      </div>
      <ul className="my-models__list" aria-label={t('models.title')}>
        {models.map((m) => (
          <Row
            key={m.key}
            model={m}
            load={load}
            ledger={ledger}
            open={m.key === open}
            controls={panel}
            onOpen={(el) => {
              opener.current = el
              setOpen(m.key === open ? null : m.key)
            }}
          />
        ))}
      </ul>
      <div id={panel}>
        <Sheet
          open={open !== null}
          onOpenChange={(next) => (next ? undefined : setOpen(null))}
          title={shown?.name ?? t('models.title')}
          description={shown ? t('source.sub', { count: shown.seats.length, n: fmtInt(shown.seats.length, i18n.language) }) : t('source.gone')}
          className="sheet sheet--floating"
          keepOpenOn={(el) => el.closest('.my-model') !== null}
          returnFocus={() => opener.current}
        >
          {shown?.seats.map((s) => <Source key={s.source.id} source={s.source} />)}
        </Sheet>
      </div>
    </>
  )
}
