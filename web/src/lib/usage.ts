// What a call used, read from the gateway's `usage` map. A chat call has four
// token measures that never overlap: `input_tokens` leaves out what the cache
// read and wrote, so the prompt side is the three together. A measure the
// upstream did not report (`source: "unavailable"`, its value a 0) is unknown,
// never zero; a measured 0 is zero.

export interface UsageEntry {
  value: number
  unit?: string | null
  source?: string
}

export type UsageMap = Readonly<Record<string, UsageEntry | undefined>>

/** A known figure; `estimated` when any part of it is an estimate. */
export interface Figure {
  value: number
  estimated: boolean
}

export interface OtherMeasure extends Figure {
  name: string
  unit: string | null
}

export type TokenPart = 'input' | 'cacheRead' | 'cacheWrite' | 'output'

/** The four token measures under the names the gateway gives them. */
export const TOKEN_MEASURES: Readonly<Record<TokenPart, string>> = { input: 'input_tokens', cacheRead: 'cache_read_tokens', cacheWrite: 'cache_write_tokens', output: 'output_tokens' }

const TOKEN_NAMES: ReadonlySet<string> = new Set(Object.values(TOKEN_MEASURES))

export interface UsageView extends Record<TokenPart, Figure | null> {
  /** What the cache read and wrote together; null while neither is known. */
  cache: Figure | null
  /** Input with what the cache read and wrote; null while the input itself is unknown. */
  prompt: Figure | null
  /** Every known token measure together; `partial` while the prompt or the output is unknown. */
  total: (Figure & { partial: boolean }) | null
  /** Every other known measure, by name. None of them is added to the tokens: what it already counts is not known here. */
  others: OtherMeasure[]
}

function known(usage: UsageMap, name: string): UsageEntry | null {
  const entry = usage[name]
  return entry && entry.source !== 'unavailable' && Number.isFinite(entry.value) ? entry : null
}

const figure = (entry: UsageEntry): Figure => ({ value: entry.value, estimated: entry.source === 'estimated' })

const sum = (parts: readonly (Figure | null)[]): Figure => ({ value: parts.reduce((n, p) => n + (p?.value ?? 0), 0), estimated: parts.some((p) => p?.estimated) })

export function usageView(usage: UsageMap): UsageView {
  const part = (key: TokenPart): Figure | null => {
    const entry = known(usage, TOKEN_MEASURES[key])
    return entry && figure(entry)
  }
  const tokens = { input: part('input'), cacheRead: part('cacheRead'), cacheWrite: part('cacheWrite'), output: part('output') }
  const all = Object.values(tokens)
  const prompt = tokens.input && sum([tokens.input, tokens.cacheRead, tokens.cacheWrite])
  const others = Object.keys(usage)
    .filter((name) => !TOKEN_NAMES.has(name))
    .sort()
    .flatMap((name) => {
      const entry = known(usage, name)
      return entry ? [{ name, unit: entry.unit ?? null, ...figure(entry) }] : []
    })
  return {
    ...tokens,
    cache: tokens.cacheRead || tokens.cacheWrite ? sum([tokens.cacheRead, tokens.cacheWrite]) : null,
    prompt,
    total: all.some((p) => p !== null) ? { ...sum(all), partial: prompt === null || tokens.output === null } : null,
    others,
  }
}
