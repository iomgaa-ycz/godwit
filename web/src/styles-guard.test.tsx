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
const SHEETS = ['pages/calls/', 'pages/home/', 'pages/project/', 'pages/refused/', 'pages/accounts/', 'pages/settings/', 'pages/team/', 'pages/keys/', 'pages/my/', 'components/keys/', 'components/blocks/', 'components/data/', 'components/events/']
const sourceText = sources.map((f) => readFileSync(f, 'utf8')).join('\n')
const BUILT = new Set(['tone-ok', 'tone-warn', 'tone-bad', 'is-ok', 'is-bad'])
const classesOf = (css: string): string[] => [...new Set([...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/\.([A-Za-z][\w-]*)(?=[\s,.:>+~[{)]|$)/g)].map((m) => m[1] as string))]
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

test('the notes behind an amount are written by its card and by the price settings, and by no page', () => {
  const naming = (word: RegExp) => sources.filter((f) => word.test(readFileSync(f, 'utf8'))).map((f) => f.slice(ROOT.length + 1)).sort()
  expect(naming(/\bRateNote\b/)).toEqual(['components/money/RateNote.tsx', 'modules/budgets/shared/BudgetForm.tsx', 'modules/budgets/shared/BudgetPeek.tsx', 'modules/pricing/settings/Section.tsx', 'modules/pricing/shared/SpendPeek.tsx'])
  expect(naming(/\bGapLink\b/)).toEqual(['modules/pricing/shared/Spend.tsx', 'modules/pricing/shared/SpendPeek.tsx'])
  expect(naming(/\b(?:SpendGaps|BudgetFootnotes|BudgetMoneyNote|TableNote|BudgetNotes)\b/)).toEqual([])
})

const RAW_COLOR_RE = /#[0-9a-fA-F]{3,8}\b|\b(?:rgb|rgba|hsl|hsla|oklch|oklab|lch|lab|hwb|color|color-mix)\(/gi
const NAMED_CSS_COLOR_RE =
  /(?:^|[;{]\s*)(?:color|background(?:-color)?|border(?:-(?:top|right|bottom|left))?-color|outline-color|fill|stroke|text-decoration-color|caret-color|accent-color)\s*:\s*(?:aliceblue|antiquewhite|aqua|aquamarine|azure|beige|bisque|black|blanchedalmond|blue|blueviolet|brown|burlywood|cadetblue|chartreuse|chocolate|coral|cornflowerblue|cornsilk|crimson|cyan|darkblue|darkcyan|darkgoldenrod|darkgray|darkgreen|darkgrey|darkkhaki|darkmagenta|darkolivegreen|darkorange|darkorchid|darkred|darksalmon|darkseagreen|darkslateblue|darkslategray|darkslategrey|darkturquoise|darkviolet|deeppink|deepskyblue|dimgray|dimgrey|dodgerblue|firebrick|floralwhite|forestgreen|fuchsia|gainsboro|ghostwhite|gold|goldenrod|gray|green|greenyellow|grey|honeydew|hotpink|indianred|indigo|ivory|khaki|lavender|lavenderblush|lawngreen|lemonchiffon|lightblue|lightcoral|lightcyan|lightgoldenrodyellow|lightgray|lightgreen|lightgrey|lightpink|lightsalmon|lightseagreen|lightskyblue|lightslategray|lightslategrey|lightsteelblue|lightyellow|lime|limegreen|linen|magenta|maroon|mediumaquamarine|mediumblue|mediumorchid|mediumpurple|mediumseagreen|mediumslateblue|mediumspringgreen|mediumturquoise|mediumvioletred|midnightblue|mintcream|mistyrose|moccasin|navajowhite|navy|oldlace|olive|olivedrab|orange|orangered|orchid|palegoldenrod|palegreen|paleturquoise|palevioletred|papayawhip|peachpuff|peru|pink|plum|powderblue|purple|rebeccapurple|red|rosybrown|royalblue|saddlebrown|salmon|sandybrown|seagreen|seashell|sienna|silver|skyblue|slateblue|slategray|slategrey|snow|springgreen|steelblue|tan|teal|thistle|tomato|turquoise|violet|wheat|white|whitesmoke|yellow|yellowgreen)\b/gi
const RAW_TAILWIND_PALETTE_RE =
  /\b(?:bg|text|border|border-[trblxy]|ring|outline|decoration|divide|accent|caret|shadow|placeholder|fill|stroke|from|via|to)-(?:(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose|black|white)(?:-\d{2,3})?(?:\/\d{1,3})?|\[(?:#[0-9a-fA-F]{3,8}|(?:rgb|rgba|hsl|hsla|oklch|oklab|lch|lab|hwb|color|color-mix)\([^)]*\)|red|blue|green|black|white|gray|amber|emerald|rose|slate|zinc|orange|yellow|purple|violet|pink|cyan|teal|indigo)\])\b/g

test('no style sheet or component source outside styles/theme.css writes a raw colour literal', () => {
  const theme = join(ROOT, 'styles/theme.css')
  const cssFound = sheets
    .filter((f) => f !== theme)
    .flatMap((f) => {
      const stripped = readFileSync(f, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')
      return [...(stripped.match(RAW_COLOR_RE) ?? []), ...(stripped.match(NAMED_CSS_COLOR_RE) ?? [])].map((m) => `${f.slice(ROOT.length + 1)}: ${m.trim()}`)
    })
  const tsFound = sources
    .filter((f) => !f.includes(`${join(ROOT, 'mock')}/`) && !f.includes(`${join(ROOT, 'data')}/`))
    .flatMap((f) => {
      const stripped = readFileSync(f, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').replace(/\/\/[^\n]*/g, '')
      return (stripped.match(RAW_COLOR_RE) ?? []).map((m) => `${f.slice(ROOT.length + 1)}: ${m}`)
    })
  expect([...cssFound, ...tsFound]).toEqual([])
})

test('no component or style sheet uses unmapped Tailwind palette utility classes', () => {
  const theme = join(ROOT, 'styles/theme.css')
  const found = [...sources, ...sheets.filter((f) => f !== theme)].flatMap((f) =>
    (readFileSync(f, 'utf8').match(RAW_TAILWIND_PALETTE_RE) ?? []).map((m) => `${f.slice(ROOT.length + 1)}: ${m}`),
  )
  expect(found).toEqual([])
})

test('no layer has an animation of its own for one state: Radix would keep a closed layer mounted until that animation ends', () => {
  for (const layer of ['tip', 'menu', 'pop']) expect(bodyOf('components/ui/ui.css', `.${layer}`), layer).toMatch(/animation: (?:fade|pop)-in /)
  const byState = sheets.flatMap((f) =>
    rulesOf(f)
      .filter(({ selector, body }) => selector.includes('[data-state') && /(?:^|[\s;])animation(?:-name)?\s*:/.test(body))
      .map(({ selector }) => `${f.slice(ROOT.length + 1)}: ${selector}`),
  )
  expect(byState).toEqual([])
})

const RINGS = /^(none|var\(--(focus-ring|focus-ring-in|focus-border|shadow-menu|shadow-float)\))$/

test('a focus ring is one of the rings of the tokens, never one written by hand', () => {
  const found = sheets
    .filter((f) => f !== join(ROOT, 'styles/theme.css'))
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
    const body = bodyOf(sheet, strip)
    if (!body) continue
    const room = /\bpadding: 0 (\d+)px;/.exec(body)?.[1]
    expect(Number(room), strip).toBeGreaterThanOrEqual(Number(beside))
  }
})

test('what the keyboard goes to stops below the tabs and compact sticky rail at the top of the window', () => {
  expect(bodyOf('styles/base.css', 'html')).toMatch(/scroll-padding-block: calc\(var\(--shell-sticky-h\) \+ \d+px\) \d+px;/)
  const theme = readFileSync(join(ROOT, 'styles/theme.css'), 'utf8')
  expect(theme).toMatch(/--shell-sticky-h:\s*var\(--tabs-h\);/)
  expect(theme).toMatch(/@media \(max-width: 860px\)\s*\{[\s\S]*?--shell-sticky-h:\s*90px;/)
})
