import { readFileSync } from 'node:fs'
import { resolve as fromRoot } from 'node:path'
import { expect, test } from 'vitest'

const tokens = readFileSync(fromRoot(process.cwd(), 'src/styles/theme.css'), 'utf8')
const ui = readFileSync(fromRoot(process.cwd(), 'src/components/ui/ui.css'), 'utf8')

function block(source: string, start: string): string {
  const from = source.indexOf(start)
  if (from < 0) throw new Error(`missing ${start}`)
  let depth = 0
  for (let index = from; index < source.length; index++) {
    if (source[index] === '{') depth++
    else if (source[index] === '}') {
      depth--
      if (depth === 0) return source.slice(from, index + 1)
    }
  }
  throw new Error(`unterminated ${start}`)
}

const light = block(tokens, ':root {')
const dark = block(tokens, ':root[data-theme="dark"]')
const systemDark = block(tokens, ':root:not([data-theme="light"])')

function token(scope: string, name: string): string {
  const match = new RegExp(`--${name}:\\s*([^;]+);`).exec(scope)
  if (!match) throw new Error(`missing token --${name}`)
  return match[1].trim()
}

export function rgb(value: string): [number, number, number] {
  const hsl = /^hsla?\(([^)]+)\)$/.exec(value.trim())
  if (hsl) {
    const parts = hsl[1].split(',').map((part) => part.trim())
    if (parts[3] !== undefined && Number(parts[3]) !== 1) throw new Error(`unsupported alpha in ${value}`)
    const hue = Number(parts[0]) / 360
    const saturation = Number(parts[1].replace('%', '')) / 100
    const lightness = Number(parts[2].replace('%', '')) / 100
    const amplitude = saturation * Math.min(lightness, 1 - lightness)
    const channel = (offset: number) => {
      const k = (offset + hue * 12) % 12
      return lightness - amplitude * Math.max(-1, Math.min(k - 3, 9 - k, 1))
    }
    return [channel(0), channel(8), channel(4)]
  }
  const hex = /^#([0-9a-fA-F]{6})$/.exec(value.trim())
  if (hex) {
    const digits = hex[1]
    return [0, 2, 4].map((offset) => Number.parseInt(digits.slice(offset, offset + 2), 16) / 255) as [number, number, number]
  }
  const short = /^#([0-9a-fA-F]{3})$/.exec(value.trim())
  if (short) {
    const digits = short[1]
    return [0, 1, 2].map((offset) => Number.parseInt(digits[offset].repeat(2), 16) / 255) as [number, number, number]
  }
  throw new Error(`unsupported colour ${value}`)
}

function luminance([r, g, b]: [number, number, number]): number {
  const channel = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
}

function contrast(a: string, b: string): number {
  const la = luminance(rgb(a))
  const lb = luminance(rgb(b))
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05)
}

function ink(scope: string, name: string): string {
  const value = scope.includes(`--${name}:`) ? token(scope, name) : token(light, name)
  const reference = /^var\(--([\w-]+)\)$/.exec(value)
  return reference ? ink(scope, reference[1]) : value
}

function resolve(scope: string, value: string): string {
  const reference = /^var\(--([\w-]+)\)$/.exec(value.trim())
  return reference ? ink(scope, reference[1]) : value.trim()
}

const solidRules = [...ui.matchAll(/\.badge--solid\.badge--(\w+)\s*\{([^}]*)\}/g)].map(([, tone, body]) => {
  const background = /background:\s*([^;]+);/.exec(body)?.[1]
  const color = /color:\s*([^;]+);/.exec(body)?.[1]
  if (!background || !color) throw new Error(`solid badge ${tone} is missing a background or a colour`)
  return { tone, background, color }
})

test('a colour that is not opaque is refused rather than measured as opaque', () => {
  expect(() => rgb('hsla(0, 0%, 30%, 0.5)')).toThrow()
})

const scopes = [
  ['light', light],
  ['forced dark', dark],
  ['system dark', systemDark],
] as const

const FOUR_GROUNDS = ['color-paper', 'color-wash', 'color-wash-strong', 'color-bad-wash'] as const

test('every solid badge keeps its contrast against its own fill in every theme scope', () => {
  expect(solidRules.length).toBeGreaterThan(0)
  for (const rule of solidRules) {
    const floor = rule.tone === 'gray' || rule.tone === 'red' ? 4.5 : 3
    for (const [theme, scope] of scopes) {
      const ratio = contrast(resolve(scope, rule.background), resolve(scope, rule.color))
      expect(ratio, `${rule.tone} ${theme}`).toBeGreaterThanOrEqual(floor)
    }
  }
})

test('DESIGN.md §3.1.2 primary, destructive, text, mark, and multi-channel tokens satisfy WCAG floors on all four grounds', () => {
  for (const [theme, scope] of scopes) {
    expect(contrast(ink(scope, 'color-primary-fg'), ink(scope, 'color-primary')), `primary ${theme}`).toBeGreaterThanOrEqual(13.9)
    expect(contrast(ink(scope, 'color-bad-fg'), ink(scope, 'color-bad')), `bad button ${theme}`).toBeGreaterThanOrEqual(4.8)
    for (const ground of FOUR_GROUNDS) {
      for (const t of ['color-ink', 'color-ink-secondary', 'color-ink-muted']) {
        expect(contrast(ink(scope, t), ink(scope, ground)), `${t} on ${ground} ${theme}`).toBeGreaterThanOrEqual(4.5)
      }
      for (const m of ['color-mark', 'color-ok', 'color-ok-strong', 'color-warn', 'color-bad', 'color-chart-ok', 'color-chart-recovered', 'color-chart-other', 'color-chart-undetermined', 'color-chart-mid']) {
        expect(contrast(ink(scope, m), ink(scope, ground)), `${m} on ${ground} ${theme}`).toBeGreaterThanOrEqual(3)
      }
    }
    expect(contrast(ink(scope, 'color-ok-ink'), ink(scope, 'color-ok-bg')), `ok pill ${theme}`).toBeGreaterThanOrEqual(4.5)
    expect(contrast(ink(scope, 'color-warn-ink'), ink(scope, 'color-warn-bg')), `warn pill ${theme}`).toBeGreaterThanOrEqual(4.5)
    expect(contrast(ink(scope, 'color-bad-ink'), ink(scope, 'color-bad-soft')), `bad pill ${theme}`).toBeGreaterThanOrEqual(4.5)
    expect(contrast(ink(scope, 'color-info-ink'), ink(scope, 'color-info-bg')), `info pill ${theme}`).toBeGreaterThanOrEqual(4.5)
    expect(contrast(ink(scope, 'color-paper'), ink(scope, 'color-ok')), `tight notch ${theme}`).toBeGreaterThanOrEqual(3)
    expect(contrast(ink(scope, 'color-paper'), ink(scope, 'color-warn')), `cool/breaker stripe ${theme}`).toBeGreaterThanOrEqual(3)
    expect(contrast(ink(scope, 'color-paper'), ink(scope, 'color-bad')), `locked keyhole / lost dots ${theme}`).toBeGreaterThanOrEqual(4.5)
    expect(contrast(ink(scope, 'color-mark'), ink(scope, 'color-paper')), `4th share stripe ${theme}`).toBeGreaterThanOrEqual(3)
  }
})

test('every mark of a chart holds 3:1 against the surface it is drawn on, and the saved calls stand apart from the ones that needed no saving', () => {
  for (const [theme, scope] of scopes) {
    for (const mark of ['chart-ok', 'chart-ok-hover', 'chart-recovered', 'chart-lost', 'chart-input', 'spark-stroke']) {
      expect(contrast(ink(scope, mark), ink(scope, 'surface')), `${mark} ${theme}`).toBeGreaterThanOrEqual(3)
    }
    expect(contrast(ink(scope, 'chart-ok'), ink(scope, 'chart-recovered')), theme).toBeGreaterThanOrEqual(2)
  }
})

const declared = (file: string, cls: string): string =>
  [...readFileSync(fromRoot(process.cwd(), file), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .filter(([, selectors]) => selectors.split(',').some((s) => s.trim() === `.${cls}`))
    .map(([, , body]) => body)
    .join('')

test('the four parts of a usage bar hold 3:1 against the surface, and each stands apart from the next one', () => {
  const paint = (cls: string) => /var\(--([\w-]+)\)/.exec(declared('src/components/data/data.css', cls))?.[1] as string
  const [read, write, input, output] = ['u-read', 'u-write', 'u-input', 'u-output'].map(paint)
  expect(write).toBe(read)
  for (const [theme, scope] of scopes) {
    for (const part of [read, input, output]) expect(contrast(ink(scope, part), ink(scope, 'surface')), `${part} ${theme}`).toBeGreaterThanOrEqual(3)
    expect(contrast(ink(scope, read), ink(scope, input)), `${read} | ${input} ${theme}`).toBeGreaterThanOrEqual(2)
    expect(contrast(ink(scope, input), ink(scope, output)), `${input} | ${output} ${theme}`).toBeGreaterThanOrEqual(2)
  }
})

test('the words of every tinted badge hold 4.5:1 on its own fill', () => {
  const tinted = [...ui.matchAll(/^\.badge--(\w+) \{ background: var\(--([\w-]+)\); color: var\(--([\w-]+)\); \}/gm)].map(([, tone, fill, words]) => ({ tone, fill, words }))
  expect(tinted.map((b) => b.tone)).toEqual(expect.arrayContaining(['gray', 'green', 'blue', 'amber', 'red']))
  for (const [theme, scope] of scopes) for (const b of tinted) expect(contrast(ink(scope, b.words), ink(scope, b.fill)), `${b.tone} ${theme}`).toBeGreaterThanOrEqual(4.5)
})

test('every stretch of a call holds 3:1 against the row it is drawn on, by its edge where its fill is pale, and what stands side by side is told apart', () => {
  const sheet = 'src/pages/calls/calls.css'
  const marks = { wait: 'text-faint', failed: 'warn-text', final: 'bad', queue: 'queued', first: 'ok-line', stream: 'ok', rest: 'text-faint' }
  for (const [phase, name] of Object.entries(marks)) {
    expect(declared(sheet, `tseg--${phase}`), phase).toContain(`var(--${name})`)
    for (const [theme, scope] of scopes) for (const row of ['surface', 'surface-hover', 'row-alert']) expect(contrast(ink(scope, name), ink(scope, row)), `${phase} on ${row} ${theme}`).toBeGreaterThanOrEqual(3)
  }
  for (const [theme, scope] of scopes) {
    expect(contrast(ink(scope, 'ok-soft'), ink(scope, 'ok')), `the first token | the writing ${theme}`).toBeGreaterThanOrEqual(2)
    expect(contrast(ink(scope, 'strip-idle'), ink(scope, 'text-faint')), `the dashes of a wait on its own ground ${theme}`).toBeGreaterThanOrEqual(2)
  }
})

const ROWS = ['surface', 'surface-hover', 'row-alert', 'row-alert-hover'] as const

test('a block of the 24-hour strip that says something holds 3:1 on every row, by its edge where its fill is pale; each green stands apart from the next', () => {
  const css = readFileSync(fromRoot(process.cwd(), 'src/components/events/events.css'), 'utf8')
  const bandBlock = (state: string) => new RegExp(`\\.band__hour--${state} \\{([^}]*)\\}`).exec(css)?.[1] ?? ''
  expect(declared('src/components/events/events.css', 'band__hour::before')).toContain('box-shadow: inset 0 0 0 1px var(--edge, transparent)')
  const seen = { 'on-1': 'ok-line', 'on-2': 'ok', 'on-3': 'ok-strong', cooldown: 'warn-text', breaker: 'warn-text', credential: 'bad' }
  for (const [state, name] of Object.entries(seen)) {
    expect(bandBlock(state).match(/--edge: var\(--([\w-]+)\)/)?.[1] ?? bandBlock(state).match(/.*var\(--([\w-]+)\);/)?.[1], state).toBe(name)
    for (const [theme, scope] of scopes) for (const row of ROWS) expect(contrast(ink(scope, name), ink(scope, row)), `${state} on ${row} ${theme}`).toBeGreaterThanOrEqual(3)
  }
  for (const [theme, scope] of scopes) {
    expect(contrast(ink(scope, 'ok-soft'), ink(scope, 'ok')), `pale | mid ${theme}`).toBeGreaterThanOrEqual(2)
    expect(contrast(ink(scope, 'ok'), ink(scope, 'ok-strong')), `mid | deep ${theme}`).toBeGreaterThanOrEqual(1.54)
    expect(contrast(ink(scope, 'surface'), ink(scope, 'bad')), `the keyhole of a locked hour ${theme}`).toBeGreaterThanOrEqual(3)
  }
})

test('the red dot of a time with lost calls holds 3:1 wherever it may stand', () => {
  for (const cls of ['trend__dot--lost', 'lostdot']) expect(declared('src/components/data/data.css', cls), cls).toContain('var(--bad)')
  for (const [theme, scope] of scopes) for (const ground of ['surface', 'surface-hover', 'surface-subtle']) expect(contrast(ink(scope, 'bad'), ink(scope, ground)), `${ground} ${theme}`).toBeGreaterThanOrEqual(3)
})

test('text holds 4.5:1 on every ground it stands on', () => {
  const pairs = [
    ...['surface', 'surface-sunken', 'surface-subtle', 'surface-group', 'surface-hover', 'surface-selected'].flatMap((ground) => [['text', ground], ['text-muted', ground]]),
    ...['surface', 'surface-sunken', 'surface-subtle', 'surface-group', 'surface-hover'].map((ground) => ['text-quiet', ground]),
    ...['surface', 'amber-100', 'warn-bg'].map((ground) => ['warn-text', ground]),
    ...['surface', 'red-100', 'row-alert', 'row-alert-hover', 'bad-bg'].map((ground) => ['bad-text', ground]),
  ]
  for (const [theme, scope] of scopes) {
    for (const [text, ground] of pairs) expect(contrast(ink(scope, text), ink(scope, ground)), `${text} on ${ground} ${theme}`).toBeGreaterThanOrEqual(4.5)
  }
})

test('a mark that carries no words holds 3:1 on every ground, the tinted rows included', () => {
  const grounds = ['surface', 'surface-sunken', 'surface-subtle', 'surface-group', 'surface-hover', 'surface-selected', 'row-alert', 'row-alert-hover', 'amber-100', 'warn-bg']
  for (const [theme, scope] of scopes) {
    for (const ground of grounds) expect(contrast(ink(scope, 'text-faint'), ink(scope, ground)), `text-faint on ${ground} ${theme}`).toBeGreaterThanOrEqual(3)
  }
})

test('the two dark scopes say the same, and every semantic colour and shadow token has a value of its own there', () => {
  const values = (scope: string) => [...scope.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(([, name, value]) => `${name}: ${value.trim()}`)
  expect(values(dark)).toEqual(values(systemDark))
  const own = [
    'color-paper',
    'color-rail',
    'color-wash',
    'color-wash-strong',
    'color-float',
    'color-line',
    'color-line-subtle',
    'color-line-strong',
    'color-ink',
    'color-ink-secondary',
    'color-ink-muted',
    'color-mark',
    'color-primary',
    'color-primary-hover',
    'color-primary-fg',
    'color-ok',
    'color-ok-strong',
    'color-ok-soft',
    'color-warn',
    'color-bad',
    'color-bad-fg',
    'color-chart-ok',
    'color-chart-recovered',
    'color-chart-lost',
    'color-chart-mid',
    'color-band-idle',
    'shadow-ctl',
    'shadow-float',
    'shadow-sheet',
  ]
  for (const [theme, scope] of scopes) for (const name of own) expect(token(scope, name), `--${name} ${theme}`).not.toBe('')
})
