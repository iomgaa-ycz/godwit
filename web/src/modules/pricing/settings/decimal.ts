export type PerTokens = 'million' | 'thousand'
export type DecimalProblem = 'empty' | 'bad' | 'places' | 'large'
export type Read<T> = { value: T; problem: null } | { value: null; problem: DecimalProblem }

const WRITTEN = /^(\d+|[1-9]\d{0,2}(?:[,，]\d{3})+)(?:\.(\d*))?$/
const PLACES: Record<PerTokens, number> = { million: 6, thousand: 9 }
const THOUSAND_PLACES = PLACES.thousand - PLACES.million
const MOST_MICROS = 10n ** 12n
export const MOST_PRICE = Number(MOST_MICROS)
const RATE_PLACES = 3
const MOST_RATE = 1_000_000n

const isZeros = (digits: string): boolean => /^0*$/.test(digits)

function partsOf(text: string): { whole: string; part: string } | null {
  const [, whole, part = ''] = WRITTEN.exec(text.trim()) ?? []
  return whole === undefined ? null : { whole: whole.replace(/[,，]/g, ''), part }
}

function plain(digits: string, places: number): string {
  const padded = digits.padStart(places + 1, '0')
  const at = padded.length - places
  const whole = padded.slice(0, at).replace(/^0+(?=\d)/, '')
  const part = padded.slice(at).replace(/0+$/, '')
  return part === '' ? whole : `${whole}.${part}`
}

function unitsOf(text: string, places: number, most: bigint): Read<bigint> {
  if (text.trim() === '') return { value: null, problem: 'empty' }
  const parts = partsOf(text)
  if (parts === null) return { value: null, problem: 'bad' }
  if (!isZeros(parts.part.slice(places))) return { value: null, problem: 'places' }
  const value = BigInt(parts.whole + parts.part.slice(0, places).padEnd(places, '0'))
  return value > most ? { value: null, problem: 'large' } : { value, problem: null }
}

export function readPrice(text: string, per: PerTokens): Read<number> {
  const read = unitsOf(text, PLACES[per], MOST_MICROS)
  return read.problem === null ? { value: Number(read.value), problem: null } : read
}

export function readTokens(text: string): Read<number> {
  const read = unitsOf(text, 0, MOST_MICROS)
  return read.problem === null ? { value: Number(read.value), problem: null } : read
}

export function readRate(text: string): Read<string> {
  const read = unitsOf(text, RATE_PLACES, MOST_RATE)
  return read.problem === null ? { value: plain(String(read.value), RATE_PLACES), problem: null } : read
}

export const priceText = (micros: number, per: PerTokens): string => plain(String(micros), PLACES[per])

export function rescale(text: string, from: PerTokens, to: PerTokens): string {
  const parts = from === to ? null : partsOf(text)
  if (parts === null) return text
  const digits = parts.whole + parts.part
  const places = parts.part.length + (to === 'thousand' ? THOUSAND_PLACES : -THOUSAND_PLACES)
  return places < 0 ? plain(digits + '0'.repeat(-places), 0) : plain(digits, places)
}

export function timesRate(micros: number, to: string, from: string): number | null {
  const [up, down] = [partsOf(to), partsOf(from)]
  if (up === null || down === null || isZeros(down.whole + down.part)) return null
  const over = BigInt(micros) * BigInt(up.whole + up.part) * 10n ** BigInt(down.part.length)
  const under = BigInt(down.whole + down.part) * 10n ** BigInt(up.part.length)
  return Number((2n * over + under) / (2n * under))
}
