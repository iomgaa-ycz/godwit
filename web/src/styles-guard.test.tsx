import './i18n'
import { cleanup, render } from '@testing-library/react'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, expect, test } from 'vitest'
import { OutcomeWord } from './components/data/Outcome'

afterEach(cleanup)

const ROOT = join(process.cwd(), 'src')
const walk = (dir: string): string[] => readdirSync(dir).flatMap((n) => (statSync(join(dir, n)).isDirectory() ? walk(join(dir, n)) : [join(dir, n)]))
const files = walk(ROOT)
const sources = files.filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && !f.includes(`${join(ROOT, 'api')}/`))
const sheets = files.filter((f) => f.endsWith('.css'))
/** The sheets of the counted pages (calls, home, project, refused), of the accounts and the settings, and of the blocks they are made of. */
const SHEETS = ['pages/calls/', 'pages/home/', 'pages/project/', 'pages/refused/', 'pages/accounts/', 'pages/settings/', 'components/blocks/', 'components/data/', 'components/events/']
const sourceText = sources.map((f) => readFileSync(f, 'utf8')).join('\n')
/** Names a component builds at run time (`tone-${tone}`, `is-${tone}`), so no source writes them whole. */
const BUILT = new Set(['tone-ok', 'tone-warn', 'tone-bad', 'is-ok', 'is-bad'])
const classesOf = (css: string): string[] => [...new Set([...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/\.([A-Za-z][\w-]*)(?=[\s,.:>+~[{)]|$)/g)].map((m) => m[1] as string))]
/** Every rule of a sheet, those inside a media query too. */
const rulesOf = (sheet: string): { selector: string; body: string }[] =>
  [...readFileSync(sheet, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ selector: (m[1] as string).trim(), body: m[2] as string }))
const bodyOf = (sheet: string, selector: string): string => rulesOf(join(ROOT, sheet)).find((r) => r.selector === selector)?.body ?? ''

const CALLS: Parameters<typeof OutcomeWord>[0]['call'][] = [
  { segment: 'first_try', outcome: 'success', reason: null, stop: null },
  { segment: 'recovered', outcome: 'success', reason: null, stop: null },
  { segment: 'undetermined', outcome: null, reason: null, stop: null },
  { segment: 'not_recovered', outcome: 'exhausted', reason: 'retry_exhausted', stop: null },
  { segment: 'other', outcome: 'refused', reason: null, stop: null },
  { segment: 'other', outcome: 'canceled', reason: null, stop: null },
  { segment: null, outcome: null, reason: null, stop: null },
]

test('the colours of an outcome are written for the outcomes the page really shows, and for no other', () => {
  const css = readFileSync(join(ROOT, 'components/data/data.css'), 'utf8')
  const shown = { outcome: new Set<string>(), dot: new Set<string>() }
  for (const call of CALLS) {
    const { container, unmount } = render(<OutcomeWord call={call} />)
    for (const c of container.querySelectorAll('[class]')) {
      for (const k of c.classList) {
        const o = /^outcome--(.+)$/.exec(k)
        const d = /^odot--(.+)$/.exec(k)
        if (o) shown.outcome.add(o[1] as string)
        if (d) shown.dot.add(d[1] as string)
      }
    }
    unmount()
  }
  const ruled = (prefix: string): string[] => [...css.matchAll(new RegExp(`\\.${prefix}--([a-z_]+)`, 'g'))].map((m) => m[1] as string)
  for (const key of ruled('outcome')) expect(shown.outcome, `.outcome--${key} styles an outcome that is never shown`).toContain(key)
  for (const key of ['not_recovered', 'recovered', 'running']) expect(ruled('outcome'), key).toContain(key)
  for (const dot of shown.dot) expect(ruled('odot'), `odot--${dot} has no rule`).toContain(dot)
})

test('every class the timeline of a call uses has a rule', () => {
  const detail = ['detail.tsx', 'Timeline.tsx', 'Cost.tsx', 'Now.tsx', 'Tries.tsx'].map((f) => readFileSync(join(ROOT, 'pages/calls', f), 'utf8')).join('\n')
  const css = classesOf(readFileSync(join(ROOT, 'pages/calls/calls.css'), 'utf8'))
  const used = [...new Set([...detail.matchAll(/calls-(?:tl|cost|sw|each)[\w-]*|tseg--\w+/g)].map((m) => m[0]))]
  expect(used.length).toBeGreaterThanOrEqual(40)
  for (const name of used) expect(css, name).toContain(name)
})

test('a rule of a page or block sheet names a class some component writes', () => {
  const orphans: string[] = []
  for (const sheet of sheets.filter((f) => SHEETS.some((d) => f.startsWith(join(ROOT, d))))) {
    for (const name of classesOf(readFileSync(sheet, 'utf8'))) {
      const prefix = name.includes('--') ? name.slice(0, name.indexOf('--') + 2) : null
      const word = new RegExp(`(^|[^\\w-])${name}($|[^\\w-])`)
      const written = BUILT.has(name) || word.test(sourceText) || (prefix !== null && sourceText.includes(`${prefix}\${`))
      if (!written) orphans.push(`${sheet.slice(ROOT.length + 1)}: .${name}`)
    }
  }
  expect(orphans).toEqual([])
})

test('no style sheet but the tokens writes a colour value', () => {
  const tokens = join(ROOT, 'styles/tokens.css')
  const found = sheets
    .filter((f) => f !== tokens)
    .flatMap((f) => (readFileSync(f, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').match(/#[0-9a-fA-F]{3,8}\b|\b(?:rgb|rgba|hsl|hsla)\(/gi) ?? []).map((m) => `${f.slice(ROOT.length + 1)}: ${m}`))
  expect(found).toEqual([])
})

/** A tip or a popover takes the focus as a whole when it opens, and keeps the shadow of a card. */
const RINGS = /^(none|var\(--(focus-ring|focus-ring-in|focus-border|shadow-menu)\))$/

test('a focus ring is one of the rings of the tokens, never one written by hand', () => {
  const found = sheets
    .filter((f) => f !== join(ROOT, 'styles/tokens.css'))
    .flatMap((f) =>
      rulesOf(f).flatMap(({ selector, body }) =>
        [...body.matchAll(/box-shadow:\s*([^;]+);/g)]
          .map((m) => (m[1] as string).trim())
          .filter((shadow) => (shadow.includes('--focus') || selector.includes(':focus-visible')) && !RINGS.test(shadow))
          .map((shadow) => `${f.slice(ROOT.length + 1)}: ${selector}: ${shadow}`),
      ),
    )
  expect(found).toEqual([])
})

test('the ring of a tab stays inside the strip that scrolls: within its height, and no wider than the room at its ends', () => {
  const tab = ':is(.tabs__item, .gtab, .set-nav__item):focus-visible'
  expect(bodyOf('components/ui/ui.css', tab)).toContain('box-shadow: none;')
  const ring = bodyOf('components/ui/ui.css', `${tab}::before`)
  expect(ring).toContain('box-shadow: var(--focus-ring-in);')
  const [, inside, beside] = /inset: (\d+)px -(\d+)px;/.exec(ring) ?? []
  expect(Number(inside)).toBeGreaterThan(0)
  for (const [sheet, strip] of [['components/shell/shell.css', '.tabs__list'], ['components/ui/ui.css', '.gtabs']] as const) {
    const room = /\bpadding: 0 (\d+)px;/.exec(bodyOf(sheet, strip))?.[1]
    expect(Number(room), strip).toBeGreaterThanOrEqual(Number(beside))
  }
})

test('what the keyboard goes to stops below the tabs that stay at the top of the window', () => {
  expect(bodyOf('styles/base.css', 'html')).toMatch(/scroll-padding-block: calc\(var\(--tabs-h\) \+ \d+px\) \d+px;/)
})
