import type { DeletePriceOverrideBody, PriceOverride, SetPriceOverrideBody } from '../../../data/contract'
import { MOST_PRICE, priceText, readPrice, readTokens, rescale, type DecimalProblem, type PerTokens } from './decimal'
import type { SavedPrice, Target } from './prices'

export const MOST_TIERS = 16
export const FIELDS = ['input', 'output', 'cache_read', 'cache_write', 'cache_write_1h'] as const

export type Field = (typeof FIELDS)[number]
export type PriceBody = NonNullable<SetPriceOverrideBody['price']>
type TierBody = NonNullable<PriceBody['tiers']>[number]
type AmountsBody = Omit<TierBody, 'above'>
export type AmountsDraft = Record<Field, string | null>

export interface TierDraft {
  id: number
  above: string
  amounts: AmountsDraft
}

export interface PriceDraft {
  currency: string
  amounts: AmountsDraft
  tiers: TierDraft[]
}

export type AboveProblem = 'empty' | 'aboveBad' | 'aboveOrder'
export type AmountProblem = DecimalProblem | 'hourLarge'
export type AmountProblems = Partial<Record<Field, AmountProblem>>
export interface DraftRead {
  price: PriceBody | null
  amounts: AmountProblems
  tiers: { above: AboveProblem | null; amounts: AmountProblems }[]
}

const FOLLOWS_INPUT: ReadonlySet<Field> = new Set(['cache_read', 'cache_write'])
const OPTIONAL: ReadonlySet<Field> = new Set(['cache_write_1h'])
const DOUBLED = 2

const NO_AMOUNTS: AmountsDraft = { input: '', output: '', cache_read: null, cache_write: null, cache_write_1h: null }

export const isDefaulted = (field: Field): boolean => FOLLOWS_INPUT.has(field) || OPTIONAL.has(field)
export const textIn = (amounts: AmountsDraft, field: Field): string => amounts[field] ?? (FOLLOWS_INPUT.has(field) ? (amounts.input ?? '') : '')
export const hourDoubles = (model: string, cacheWrite: number): boolean => model.toLowerCase().includes('claude') && cacheWrite > 0
const hourOf = (model: string, { input, cache_write, cache_write_1h }: AmountsBody): number => cache_write_1h ?? (hourDoubles(model, cache_write) ? input * DOUBLED : cache_write)

export const emptyDraft = (currency: string): PriceDraft => ({ currency, amounts: NO_AMOUNTS, tiers: [] })
export const emptyTier = (tiers: readonly TierDraft[]): TierDraft => ({ id: Math.max(0, ...tiers.map((t) => t.id)) + 1, above: '', amounts: NO_AMOUNTS })

function amountsOf(price: Required<AmountsBody>, per: PerTokens, model: string): AmountsDraft {
  const text = (field: Field): string => priceText(price[field], per)
  const isHourUsual = price.cache_write_1h === hourOf(model, { ...price, cache_write_1h: undefined })
  return { input: text('input'), output: text('output'), cache_read: text('cache_read'), cache_write: text('cache_write'), cache_write_1h: isHourUsual ? null : text('cache_write_1h') }
}

export const draftFrom = (price: SavedPrice, per: PerTokens, model: string): PriceDraft => ({
  currency: price.currency,
  amounts: amountsOf(price, per, model),
  tiers: price.tiers.map((tier, i) => ({ id: i + 1, above: String(tier.above), amounts: amountsOf(tier, per, model) })),
})

const inUnit = (amounts: AmountsDraft, from: PerTokens, to: PerTokens): AmountsDraft =>
  Object.fromEntries(FIELDS.map((field) => [field, amounts[field] === null ? null : rescale(amounts[field], from, to)])) as AmountsDraft

export const draftInUnit = (draft: PriceDraft, from: PerTokens, to: PerTokens): PriceDraft => ({
  ...draft,
  amounts: inUnit(draft.amounts, from, to),
  tiers: draft.tiers.map((tier) => ({ ...tier, amounts: inUnit(tier.amounts, from, to) })),
})

export function amountIn(amounts: AmountsDraft, field: Field, per: PerTokens): number | null {
  return readPrice(textIn(amounts, field), per).value
}

function hourIsLarge(model: string, { input, cache_write, cache_write_1h }: Partial<AmountsBody>): boolean {
  return cache_write_1h === undefined && input !== undefined && cache_write !== undefined && hourDoubles(model, cache_write) && input * DOUBLED > MOST_PRICE
}

function readAmounts(amounts: AmountsDraft, per: PerTokens, model: string): { body: AmountsBody | null; problems: AmountProblems } {
  const problems: AmountProblems = {}
  const values: Partial<Record<Field, number>> = {}
  let isWhole = true
  for (const field of FIELDS) {
    const text = textIn(amounts, field)
    if (OPTIONAL.has(field) && text.trim() === '') continue
    const read = readPrice(text, per)
    if (read.problem === null) values[field] = read.value
    else {
      isWhole = false
      if (amounts[field] !== null) problems[field] = read.problem
    }
  }
  if (problems.cache_write_1h === undefined && hourIsLarge(model, values)) {
    isWhole = false
    problems.input = 'hourLarge'
  }
  return { body: isWhole ? (values as AmountsBody) : null, problems }
}

function aboveProblem(text: string, previous: number): { above: number; problem: AboveProblem | null } {
  const { value, problem } = readTokens(text)
  if (problem !== null || value === 0) return { above: previous, problem: problem === 'empty' ? 'empty' : 'aboveBad' }
  return value > previous ? { above: value, problem: null } : { above: previous, problem: 'aboveOrder' }
}

export function readDraft(draft: PriceDraft, per: PerTokens, model: string): DraftRead {
  const { body, problems } = readAmounts(draft.amounts, per, model)
  const tiers: DraftRead['tiers'] = []
  const bodies: TierBody[] = []
  let last = 0
  for (const tier of draft.tiers) {
    const amounts = readAmounts(tier.amounts, per, model)
    const { above, problem } = aboveProblem(tier.above, last)
    last = above
    tiers.push({ above: problem, amounts: amounts.problems })
    if (amounts.body !== null && problem === null) bodies.push({ above, ...amounts.body })
  }
  const isReady = body !== null && bodies.length === draft.tiers.length
  return { price: isReady ? { currency: draft.currency, ...body, ...(bodies.length > 0 ? { tiers: bodies } : {}) } : null, amounts: problems, tiers }
}

const isSameAmounts = (saved: Required<AmountsBody>, body: AmountsBody, model: string): boolean =>
  FIELDS.every((field) => saved[field] === (field === 'cache_write_1h' ? hourOf(model, body) : body[field]))

export function isSaved(saved: SavedPrice | null, body: PriceBody | null, model: string): boolean {
  if (saved === null || body === null || saved.currency !== body.currency) return false
  const tiers = body.tiers ?? []
  return isSameAmounts(saved, body, model) && saved.tiers.length === tiers.length && saved.tiers.every((tier, i) => tier.above === tiers[i]?.above && isSameAmounts(tier, tiers[i] as TierBody, model))
}

const aimed = ({ account, upstream_model }: Target): Pick<DeletePriceOverrideBody, 'account' | 'upstream_model'> => ({ ...(account === null ? {} : { account }), ...(upstream_model === null ? {} : { upstream_model }) })

export const setBody = (target: Target, price: PriceBody, expected_revision: number | null): SetPriceOverrideBody => ({ ...aimed(target), price, expected_revision })
export const rateBody = (account: string, price_rate: string, expected_revision: number | null): SetPriceOverrideBody => ({ account, price_rate, expected_revision })
export const clearBody = (target: Target, expected_revision: number | null): DeletePriceOverrideBody => ({ ...aimed(target), expected_revision })
export const freeBody = (target: Target, currency: string, expected_revision: number | null): SetPriceOverrideBody =>
  setBody(target, { currency, input: 0, output: 0, cache_read: 0, cache_write: 0 }, expected_revision)

export function againBody(saved: PriceOverride, expected_revision: number | null): SetPriceOverrideBody {
  if (saved.price === null) return rateBody(saved.account ?? '', saved.price_rate ?? '', expected_revision)
  const { tiers, ...price } = saved.price
  return setBody(saved, { ...price, ...(tiers.length > 0 ? { tiers } : {}) }, expected_revision)
}
