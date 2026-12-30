import { ChevronRight } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DataTable, type Column } from '../../../components/blocks/DataTable'
import { AccountName } from '../../../components/data/names'
import { Badge } from '../../../components/ui/badge'
import { Na } from '../../../components/ui/page'
import type { Price, Pricing, PricingModel } from '../../../data/contract'
import { fmtInt } from '../../../lib/format'
import { monoClass } from '../../../lib/mono'
import { NS_PRICING } from '../shared/i18n'
import { NS_PRICING_SETTINGS } from './i18n'

const AMOUNTS = ['input', 'output', 'cache_read', 'cache_write', 'cache_write_1h'] as const
type Amounts = Pick<Price, (typeof AMOUNTS)[number]>
type Account = PricingModel['accounts'][number]

type Line = { key: string; price: Amounts | null } & ({ kind: 'model'; model: PricingModel } | { kind: 'account'; account: Account } | { kind: 'tier'; above: number; nested: boolean })

const tierLines = (key: string, price: Price | null, nested: boolean): Line[] => (price?.tiers ?? []).map((tier) => ({ kind: 'tier', key: `${key}>${tier.above}`, price: tier, above: tier.above, nested }))

const linesOf = (model: PricingModel, open: boolean): Line[] => [
  { kind: 'model', key: model.upstream_model, price: model.list_price, model },
  ...tierLines(model.upstream_model, model.list_price, false),
  ...(open
    ? model.accounts.flatMap((account): Line[] => {
        const key = `${model.upstream_model}/${account.account}`
        return [{ kind: 'account', key, price: account.price, account }, ...tierLines(key, account.price, true)]
      })
    : []),
]

function unitPrice(micros: number, lang: string): string {
  return new Intl.NumberFormat(lang, { minimumFractionDigits: 2, maximumFractionDigits: 6 }).format(micros / 1_000_000)
}

function SourceCell({ line }: { line: Line }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const { t: tp } = useTranslation(NS_PRICING)
  if (line.kind === 'tier') return null
  if (line.kind === 'account') return line.account.price_source === null ? <span className="tone-bad">{tp('unpriced')}</span> : <>{tp(`source.${line.account.price_source}`)}</>
  const bare = line.model.accounts.filter((a) => a.price === null).length
  if (bare > 0) return <span className="tone-bad tnum">{t('table.bare', { count: bare, n: fmtInt(bare, i18n.language) })}</span>
  return <>{t(line.model.list_price === null ? 'table.listNone' : 'table.list')}</>
}

export function PriceTable({ pricing }: { pricing: Pricing }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set())
  const toggle = (model: string) => setOpen((was) => new Set(was.has(model) ? [...was].filter((m) => m !== model) : [...was, model]))

  const nameOf = (line: Line) => {
    if (line.kind === 'tier') return <span className={line.nested ? 'price-line price-line--deep tnum' : 'price-line tnum'}>{t('table.above', { n: fmtInt(line.above, i18n.language) })}</span>
    if (line.kind === 'account') {
      return (
        <span className="price-line">
          <AccountName id={line.account.account} />
          {line.account.discovered ? <Badge>{t('table.discovered')}</Badge> : null}
        </span>
      )
    }
    const { upstream_model: model, accounts } = line.model
    return (
      <button type="button" className="price-model" aria-expanded={open.has(model)} onClick={() => toggle(model)}>
        <ChevronRight size={14} strokeWidth={2} className="price-model__chev" aria-hidden="true" />
        <span className={monoClass(model)}>{model}</span>
        <span className="price-model__n tnum">{t('table.accounts', { count: accounts.length, n: fmtInt(accounts.length, i18n.language) })}</span>
      </button>
    )
  }

  const columns: Column<Line>[] = [
    { key: 'name', header: t('table.model'), cell: nameOf },
    { key: 'source', header: t('table.source'), cell: (line) => <SourceCell line={line} /> },
    ...AMOUNTS.map((field): Column<Line> => ({
      key: field,
      header: t(`table.${field}`),
      num: true,
      answer: true,
      cell: ({ price }) => (price === null ? <Na /> : unitPrice(price[field], i18n.language)),
    })),
  ]
  return <DataTable columns={columns} rows={pricing.models.flatMap((m) => linesOf(m, open.has(m.upstream_model)))} rowKey={(line) => line.key} label={t('table.title')} empty={t('table.empty')} />
}
