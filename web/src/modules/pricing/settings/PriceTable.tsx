import { useLocation } from '@tanstack/react-router'
import { Search } from 'lucide-react'
import { useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DataTable, type Column } from '../../../components/blocks/DataTable'
import { Input } from '../../../components/ui/field'
import { Note } from '../../../components/ui/note'
import { isUsableFocusTarget } from '../../../components/ui/overlay'
import { Na } from '../../../components/ui/page'
import { Panel } from '../../../components/ui/panel'
import { Segmented } from '../../../components/ui/segmented'
import type { Pricing } from '../../../data/contract'
import { fmtInt } from '../../../lib/format'
import { wantsUnpriced } from '../../../lib/links'
import { useHasPermission } from '../../../runtime'
import { NS_PRICING } from '../shared/i18n'
import { priceProblem } from '../shared/problem'
import type { PerTokens } from './decimal'
import { NS_PRICING_SETTINGS } from './i18n'
import { bookOf, linesOf, type Line } from './lines'
import { LineActs, LineName, LineSource, type Editing } from './PriceCells'
import { PriceSheet } from './PriceSheet'
import { AMOUNTS, currencyOf, figure, FILTERS, fits, inOrder, isNamed, rowsOf, signOf, targetKey, targetName, toldKey, viewCurrencies, type Filter, type PriceView, type Told } from './prices'
import { RateSheet } from './RateSheet'
import { useQuickWrites } from './useQuickWrites'

const UNPRICED_ANCHOR = 'unpriced'
const PER_LABELS: Record<PerTokens, string> = { million: '/ 1M', thousand: '/ 1K' }

function useFilter(onLink: () => void): [Filter, (next: Filter) => void] {
  const wants = useLocation({ select: wantsUnpriced })
  const [known, setKnown] = useState(wants)
  const [filter, setFilter] = useState<Filter>(wants ? 'unset' : 'all')
  if (known !== wants) {
    setKnown(wants)
    if (wants) {
      setFilter('unset')
      onLink()
    }
  }
  return [filter, setFilter]
}

export function PriceTable({ pricing, reread }: { pricing: Pricing; reread: () => void }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const { t: tp } = useTranslation(NS_PRICING)
  const lang = i18n.language
  const canManage = useHasPermission('pricing.manage') && pricing.overrides !== null
  const box = useRef<HTMLDivElement>(null)
  const opener = useRef<HTMLElement | null>(null)
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useFilter(() => setQuery(''))
  const [picked, setPicked] = useState<string | null>(null)
  const [per, setPer] = useState<PerTokens>('million')
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set())
  const [editing, setEditing] = useState<Editing | null>(null)
  const [done, setDone] = useState<Told | null>(null)
  const book = useMemo(() => bookOf(pricing), [pricing])
  const quick = useQuickWrites(book.overrides, pricing.currency, setDone)
  const currencies = viewCurrencies(pricing)
  const view: PriceView = { currency: picked !== null && currencies.includes(picked) ? picked : currencyOf(pricing), per }
  const rows = inOrder(rowsOf(pricing, quick.kept), quick.held)
  const shown = rows.filter((row) => (fits(row, filter) || quick.held.has(row.key)) && isNamed(row, query))

  const pick = (next: Filter) => {
    setFilter(next)
    setDone(null)
    quick.letGo()
  }
  const toggle = (key: string) => setOpen((was) => new Set(was.has(key) ? [...was].filter((k) => k !== key) : [...was, key]))
  const edit = (from: HTMLElement, next: Editing) => {
    opener.current = from
    setDone(null)
    quick.reset()
    setEditing(next)
  }
  const money = (micros: number, currency: string) => figure(micros, currency, view, pricing, lang)
  const hour = ({ kind, key, priced }: Line) =>
    priced === null || (kind === 'model' && !open.has(key)) ? null : <span className="price-hour">{t('table.hour', { price: money(priced.price.cache_write_1h, priced.currency) })}</span>

  const columns: Column<Line>[] = [
    { key: 'name', header: t('table.model'), cell: (line) => <LineName line={line} book={book} isOpen={open.has(line.key)} onToggle={toggle} /> },
    { key: 'source', header: t('table.source'), className: 'price-src', cell: (line) => <LineSource line={line} book={book} /> },
    ...AMOUNTS.map((field): Column<Line> => ({
      key: field,
      header: t(`table.${field}`),
      tag: t(`table.${field}`),
      num: true,
      answer: true,
      cell: ({ priced }) => (priced === null ? <Na /> : money(priced.price[field], priced.currency)),
      under: field === 'cache_write' ? hour : undefined,
    })),
    ...(canManage ? [{ key: 'acts', header: t('table.acts'), className: 'price-do', cell: (line: Line) => <LineActs line={line} book={book} quick={quick} onEdit={edit} onAct={() => setDone(null)} /> }] : []),
  ]

  const failed = priceProblem(tp, quick.state)
  const told = done && toldKey(done, pricing)
  const edited = rows.find((row) => row.kind === 'model' && row.key === editing?.row?.key)
  const sheet = {
    pricing,
    reread,
    onClose: () => setEditing(null),
    onDone: (told: Told) => {
      setEditing(null)
      setDone(told)
    },
    returnFocus: () => (opener.current && isUsableFocusTarget(opener.current) ? opener.current : box.current),
  }
  return (
    <Panel
      className="price-table"
      id="pricing-table"
      title={t('table.title')}
      sub={t(`table.${per}`, { currency: view.currency })}
      actions={
        <span className="price-version">
          {t('table.version')} <span className="mono">{pricing.price_version}</span>
        </span>
      }
      flush
    >
      <div id={UNPRICED_ANCHOR} ref={box} tabIndex={-1} className="price-box">
        <div className="price-tools">
          <Input type="search" className="price-search" prefix={<Search size={14} strokeWidth={2} aria-hidden="true" />} value={query} placeholder={t('table.search')} aria-label={t('table.search')} onChange={(e) => setQuery(e.target.value)} />
          <Segmented
            label={t('table.filter')}
            value={filter}
            onChange={pick}
            options={FILTERS.map((value) => ({
              value,
              label: (
                <>
                  {t(`filter.${value}`)} <span className="price-tools__n">{fmtInt(rows.filter((row) => fits(row, value)).length, lang)}</span>
                </>
              ),
            }))}
          />
          <div className="price-tools__units">
            {currencies.length > 1 ? <Segmented label={t('table.currency')} value={view.currency} onChange={setPicked} options={currencies.map((value) => ({ value, label: `${signOf(value, lang)} ${value}` }))} /> : null}
            <Segmented label={t('table.per')} value={per} onChange={setPer} options={(['million', 'thousand'] as const).map((value) => ({ value, label: PER_LABELS[value] }))} />
          </div>
        </div>
        <p className="price-done" role="status">
          {done && told ? t(told, { name: targetName(done.target) }) : ''}
        </p>
        {failed === null ? null : (
          <div className="price-failed">
            <Note tone="error">{failed}</Note>
          </div>
        )}
        <DataTable columns={columns} rows={shown.flatMap((row) => linesOf(row, book, view.currency, open.has(row.key)))} rowKey={(line) => line.key} label={t('table.title')} empty={t(pricing.models.length > 0 ? 'table.noMatch' : 'table.empty')} />
      </div>
      {editing === null || !canManage ? null : editing.target.upstream_model === null ? (
        <RateSheet key={targetKey(editing.target)} account={editing.target.account ?? ''} {...sheet} />
      ) : (
        <PriceSheet key={targetKey(editing.target)} row={edited?.kind === 'model' ? edited : editing.row} start={editing.target} view={view} {...sheet} />
      )}
    </Panel>
  )
}
