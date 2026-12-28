import { queryEscape } from './encoding.js'

const MASK = '[REDACTED]'

/** Removes known secrets from diagnostics: as written, JSON-escaped and URL-encoded. */
export class Redactor {
  readonly #forms: readonly string[]

  constructor(secrets: Iterable<string | undefined>) {
    const forms = new Set<string>()
    for (const secret of secrets) {
      if (!secret) continue
      forms.add(secret)
      forms.add(JSON.stringify(secret).slice(1, -1))
      forms.add(queryEscape(secret))
    }
    this.#forms = [...forms].toSorted((left, right) => right.length - left.length)
  }

  text(value: string): string {
    return this.#forms.reduce((text, form) => text.replaceAll(form, MASK), value)
  }

  /**
   * Also looks inside JSON string literals whose escapes hide a secret, such as
   * "a". It works on the literals, not on the parsed value, so duplicate
   * keys, deep nesting and text that is not quite JSON are covered too.
   */
  body(value: string): string {
    let clean = ''
    let copied = 0
    let start = value.indexOf('"')
    while (start >= 0) {
      let end = start + 1
      let escaped = false
      while (end < value.length && value[end] !== '"') {
        const escape = value[end] === '\\'
        escaped ||= escape
        end += escape ? 2 : 1
      }
      if (end >= value.length) break
      if (escaped) {
        const literal = value.slice(start, end + 1)
        const safe = this.#literal(literal)
        if (safe !== literal) {
          clean += value.slice(copied, start) + safe
          copied = end + 1
        }
      }
      start = value.indexOf('"', end + 1)
    }
    return this.text(clean + value.slice(copied))
  }

  #literal(literal: string): string {
    let decoded: string
    try {
      decoded = JSON.parse(literal) as string
    } catch {
      return literal
    }
    const safe = this.text(decoded)
    return safe === decoded ? literal : JSON.stringify(safe)
  }
}
