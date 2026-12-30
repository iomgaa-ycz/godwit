export interface UsageEntry {
  value: number
  unit?: string | null
  source?: string
}

export type UsageMap = Readonly<Record<string, UsageEntry | undefined>>

export interface Figure {
  value: number
  estimated: boolean
}

export interface OtherMeasure extends Figure {
  name: string
  unit: string | null
}

export type TokenPart = 'input' | 'cacheRead' | 'cacheWrite' | 'output'

export const TOKEN_MEASURES: Readonly<Record<TokenPart, string>> = { input: 'input_tokens', cacheRead: 'cache_read_tokens', cacheWrite: 'cache_write_tokens', output: 'output_tokens' }

const CACHE_WRITE_1H = 'cache_write_1h_tokens'
const TOKEN_NAMES: ReadonlySet<string> = new Set([...Object.values(TOKEN_MEASURES), CACHE_WRITE_1H])

export interface UsageView extends Record<TokenPart, Figure | null> {
  cacheWrite1h: Figure | null
  cache: Figure | null
  prompt: Figure | null
  total: (Figure & { partial: boolean }) | null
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
  const hour = known(usage, CACHE_WRITE_1H)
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
    cacheWrite1h: hour && figure(hour),
    cache: tokens.cacheRead || tokens.cacheWrite ? sum([tokens.cacheRead, tokens.cacheWrite]) : null,
    prompt,
    total: all.some((p) => p !== null) ? { ...sum(all), partial: prompt === null || tokens.output === null } : null,
    others,
  }
}
