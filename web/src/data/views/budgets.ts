import { modelKey } from './accounts'

export const MODEL_PATTERN_LIMIT = 256
export const isRegexPattern = (pattern: string): boolean => pattern.startsWith('re:')

const READ_OTHERWISE_BY_RE2 = /\(\?(?!:)|\\[1-9k]/

function compiled(pattern: string): RegExp | null {
  const source = pattern.slice(3)
  if (source === '' || READ_OTHERWISE_BY_RE2.test(source)) return null
  try {
    void new RegExp(source, 'iu')
    return new RegExp(`^(?:${source})$`, 'iu')
  } catch {
    return null
  }
}

function globFits(parts: readonly string[], name: string): boolean {
  const first = parts[0] ?? ''
  const last = parts.at(-1) ?? ''
  const end = name.length - last.length
  if (end < first.length || !name.startsWith(first) || !name.endsWith(last)) return false
  let at = first.length
  for (const part of parts.slice(1, -1)) {
    const found = name.indexOf(part, at)
    if (found < 0) return false
    at = found + part.length
  }
  return at <= end
}

export function modelFits(pattern: string | null): ((model: string) => boolean) | null {
  if (pattern === null) return () => true
  const text = pattern.trim()
  if (isRegexPattern(text)) {
    const whole = compiled(text)
    return whole && ((model) => whole.test(modelKey(model)))
  }
  const parts = modelKey(text).split('*')
  return parts.length === 1 ? (model) => modelKey(model) === parts[0] : (model) => globFits(parts, modelKey(model))
}
