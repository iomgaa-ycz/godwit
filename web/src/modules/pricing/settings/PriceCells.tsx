import { ChevronRight } from 'lucide-react'
import type { MouseEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { AccountName } from '../../../components/data/names'
import { Badge } from '../../../components/ui/badge'
import { Button } from '../../../components/ui/button'
import { ignoreRepeatEnter } from '../../../components/ui/overlay'
import { Tooltip } from '../../../components/ui/tooltip'
import { fmtInt } from '../../../lib/format'
import { monoClass } from '../../../lib/mono'
import { fromText } from './from'
import { NS_PRICING_SETTINGS } from './i18n'
import { brokenCurrency, editTarget, type Book, type Line, type TargetLine } from './lines'
import { afterClear, EVERY_MODEL, isOwnPrice, rankOf, targetKey, targetName, type ModelRow, type Target } from './prices'
import type { QuickWrites } from './useQuickWrites'

export interface Editing {
  target: Target
  row: ModelRow | null
}

export function LineName({ line, book, isOpen, onToggle }: { line: Line; book: Book; isOpen: boolean; onToggle: (key: string) => void }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  if (line.kind === 'tier') return <span className={line.nested ? 'price-line price-line--deep tnum' : 'price-line tnum'}>{t('table.above', { n: fmtInt(line.above, i18n.language) })}</span>
  if (line.kind === 'model') {
    const { key, model, accounts } = line.row
    return (
      <button type="button" className="price-model" aria-expanded={isOpen} onClick={() => onToggle(key)}>
        <ChevronRight size={14} strokeWidth={2} className="price-model__chev" aria-hidden="true" />
        <span className={monoClass(model)}>{model}</span>
        {accounts.length > 0 ? <span className="price-model__n tnum">{t('table.accounts', { count: accounts.length, n: fmtInt(accounts.length, i18n.language) })}</span> : null}
      </button>
    )
  }
  const id = line.target.account ?? ''
  return (
    <span className="price-line">
      <AccountName id={id} link={!book.gone.has(id)} />
      {line.kind === 'account' && line.account.discovered ? <Badge>{t('table.discovered')}</Badge> : null}
      {line.nested ? null : <span className="price-model__n">{t(line.kind === 'rate' ? 'from.rate' : 'from.every')}</span>}
    </span>
  )
}

function Source({ text, tone, sub, broken }: { text: string; tone?: 'bad' | 'warn'; sub?: string | null; broken?: string | null }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const said = broken ? t('from.broken', { currency: broken }) : sub
  return (
    <span className="price-from">
      <span className={tone ? `tone-${tone}` : undefined}>{text}</span>
      {said ? <span className={broken ? 'price-from__sub tone-warn' : 'price-from__sub'}>{said}</span> : null}
    </span>
  )
}

function ModelSource({ line, broken }: { line: Extract<TargetLine, { kind: 'model' }>; broken: string | null }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const { row, priced } = line
  const counted = (key: string, count: number): string => t(key, { count, n: fmtInt(count, i18n.language) })
  if (row.status === 'unpriced') return <Source tone="bad" text={t('from.unset')} sub={counted('from.bare', row.accounts.filter((a) => a.price === null).length)} broken={broken} />
  if (row.status === 'noList') return <Source tone="warn" text={t('from.noList')} sub={t('from.noListHint')} broken={broken} />
  if (row.status === 'unused') {
    const text = priced ? fromText(t, { price: priced.price, source: 'model_default', origin: 'store' }) : t(row.spare.length > 0 ? 'from.store' : 'from.cleared')
    return <Source text={text} sub={t('from.unused')} broken={broken} />
  }
  const own = row.accounts.filter(isOwnPrice).length
  return priced && <Source text={fromText(t, { price: priced.price, source: row.listSource, origin: row.listOrigin })} sub={own > 0 ? counted('from.own', own) : null} broken={broken} />
}

export function LineSource({ line, book: { overrides, rates } }: { line: Line; book: Book }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  if (line.kind === 'tier') return null
  const broken = brokenCurrency(overrides, line.target)
  const rate = rates.get(line.target.account ?? '')
  if (line.kind === 'model') return <ModelSource line={line} broken={broken} />
  if (line.kind === 'rate') return rate ? <Source text={`× ${rate.price_rate}`} sub={t(`from.${rate.origin}`)} /> : <Source text={t('from.cleared')} />
  if (line.kind === 'account') {
    const { price, price_source: source, price_origin: origin } = line.account
    const unused = broken ?? brokenCurrency(overrides, { ...line.target, upstream_model: EVERY_MODEL })
    if (price === null || source === null) return <Source tone="bad" text={t('from.unset')} broken={unused} />
    return <Source text={fromText(t, { price, source, origin, rate })} sub={source === 'catalog' || source === 'highest_known' ? null : t(`from.${source}`)} broken={unused} />
  }
  if (line.priced === null) return <Source text={t('from.cleared')} />
  return <Source text={fromText(t, { price: line.priced.price, source: 'account_model', origin: 'store' })} sub={line.kind === 'spare' ? t('from.idle') : null} broken={broken} />
}

const focusIfLost = (button: HTMLButtonElement | null): void => {
  if (button !== null && (document.activeElement === null || document.activeElement === document.body)) button.focus({ preventScroll: true })
}

export function LineActs({ line, book: { overrides, rates, gone }, quick, onEdit, onAct }: { line: Line; book: Book; quick: QuickWrites; onEdit: (from: HTMLElement, editing: Editing) => void; onAct: () => void }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  if (line.kind === 'tier') return null
  const { target } = line
  const row = 'row' in line ? line.row : null
  const own = overrides.get(targetKey(target)) ?? null
  const undone = quick.undoOf(target)
  const isMine = quick.pending === targetKey(target)
  const rank = rankOf(row)
  const name = targetName(target)
  const rate = line.kind === 'account' ? rates.get(line.account.account) : undefined
  const after = own !== null && undone === null ? afterClear(target, row, overrides) : null
  const canFree = line.kind === 'model' && line.row.list === null && line.row.status !== 'unused' && undone === null
  const canEdit = !gone.has(target.account ?? '') && (undone === null || line.kind === 'model' || line.kind === 'account')
  const once = (act: () => void) => (e: MouseEvent<HTMLElement>) => {
    if (e.detail > 1) return
    onAct()
    act()
  }
  const common = { size: 'xs' as const, disabled: quick.pending !== null && !isMine, 'aria-busy': isMine }
  const edit = (label: string, next: Editing) => (
    <Button {...common} aria-label={`${label} ${name}`} onClick={(e) => onEdit(e.currentTarget, next)}>
      {label}
    </Button>
  )
  return (
    <div className="price-acts">
      {canFree ? (
        <Button {...common} aria-label={`${t('act.free')} ${name}`} onClick={once(() => quick.free(target, rank))}>
          {t('act.free')}
        </Button>
      ) : null}
      {undone === null ? null : (
        <>
          <span className="price-acts__done">{t(undone === 'free' ? 'act.freed' : 'act.cleared')}</span>
          <Button {...common} ref={focusIfLost} aria-label={`${t('act.undo')} ${name}`} onKeyDown={ignoreRepeatEnter} onClick={once(() => quick.undo(target))}>
            {t('act.undo')}
          </Button>
        </>
      )}
      {canEdit ? edit(t(own === null && line.kind !== 'rate' ? 'act.set' : 'act.edit'), { target: editTarget(line), row }) : null}
      {line.kind === 'account' ? edit(rate ? t('act.rateNow', { rate: `× ${rate.price_rate}` }) : t('act.rate'), { target: { ...target, upstream_model: null }, row: null }) : null}
      {after === null ? null : (
        <Tooltip content={t(`after.${after}`)}>
          <Button {...common} aria-label={`${t('act.clear')} ${name}`} onClick={once(() => quick.clear(target, rank))}>
            {t('act.clear')}
          </Button>
        </Tooltip>
      )}
    </div>
  )
}
