import './i18n'
import { cleanup, render } from '@testing-library/react'
import type { ReactElement } from 'react'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, expect, test } from 'vitest'
import { OutcomeBars } from './components/data/charts'
import { TooltipProvider } from './components/ui/tooltip'
import * as sheet from './components/ui/sheet'
import type { StatsBucket } from './data/contract'

afterEach(cleanup)

const read = (rel: string): string => readFileSync(join(process.cwd(), rel), 'utf8')
const shown = (node: ReactElement) => render(<TooltipProvider>{node}</TooltipProvider>)
const bucket = (n: number): StatsBucket => ({ from: `2026-12-16T0${n}:00:00Z`, to: `2026-12-16T0${n + 1}:00:00Z`, calls: n, segments: { first_try: n, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 } }) as StatsBucket

test('the note of a bar chart sits above the plot, outside it, and without a note there is no note element', () => {
  const noted = shown(<OutcomeBars buckets={[bucket(1), bucket(2)]} note="since 12/15" />)
  const note = noted.container.querySelector('.obars__note')
  expect(note?.textContent).toBe('since 12/15')
  expect(noted.container.querySelector('.obars__plot')?.contains(note ?? null)).toBe(false)
  expect(note?.nextElementSibling?.classList.contains('obars__plot')).toBe(true)
  noted.unmount()
  const plain = shown(<OutcomeBars buckets={[bucket(1)]} />)
  expect(plain.container.querySelector('.obars__note')).toBeNull()
})

test('the note rule takes its own line: it is not positioned over the bars', () => {
  const css = read('src/components/data/data.css')
  const rule = css.match(/\.obars__note\s*\{[^}]*\}/)?.[0] ?? ''
  expect(rule).not.toBe('')
  expect(rule).not.toMatch(/position\s*:/)
})

test('the mark of an outcome stands on the line of its word, not of its dot, so text beside it does too', () => {
  const css = read('src/components/data/data.css')
  expect(css.match(/\.outcome \{[^}]*\}/)?.[0]).toMatch(/align-items: baseline/)
  expect(css.match(/\.outcome > \.odot \{[^}]*\}/)?.[0]).toMatch(/align-self: center/)
})

test('the primary button hover and the ink on solid fills are tokens, light 22% and dark 80% for the hover', () => {
  const tokens = read('src/styles/tokens.css')
  expect(tokens.match(/--btn-primary-hover:\s*hsl\(0 0% 22%\)/g)).toHaveLength(1)
  expect(tokens.match(/--btn-primary-hover:\s*hsl\(0 0% 80%\)/g)).toHaveLength(2)
  expect(tokens.match(/--solid-ink-amber:\s*#000/g)).toHaveLength(3)
  expect(tokens).not.toContain('--solid-ink-light')
  expect(tokens).toMatch(/--overlay:\s*rgb\(0 0 0 \/ 0\.28\)/)
  expect(read('src/components/ui/ui.css')).not.toMatch(/\.btn--primary:hover[^{]*\{[^}]*hsl\(/)
})

test('blue is for what can be clicked: the note has no info tone and the style sheet has no rule for it', () => {
  expect(read('src/components/ui/note.tsx')).not.toContain('info')
  expect(read('src/components/ui/ui.css')).not.toContain('note--info')
})

test('the sheet module exports the non-modal `Sheet` and its sections, and the style sheet keeps no rule of the removed sheet', () => {
  expect(Object.keys(sheet)).toEqual(['Sheet', 'SheetSection'])
  const css = read('src/components/ui/ui.css')
  expect(css).not.toMatch(/\.sheet\s*\{/)
  expect(css).not.toContain('sheet-in')
  expect(css).not.toContain('.sheet__body')
})

test('the lint turns the rules of hooks on as an error', () => {
  const rules = JSON.parse(read('.oxlintrc.json')).rules as Record<string, string>
  expect(rules['react/rules-of-hooks']).toBe('error')
})

test('a breadcrumb item can break inside a long name, so a long mono name cannot widen the page', () => {
  expect(read('src/components/blocks/blocks.css')).toMatch(/\.crumbs__item\s*\{[^}]*overflow-wrap:\s*anywhere/)
})

test('the title of a dialog can break inside a long account name, so a long name cannot widen the dialog', () => {
  expect(read('src/components/ui/ui.css')).toMatch(/\.dialog__title\s*\{[^}]*overflow-wrap:\s*anywhere/)
})

/** The files under src/ whose text matches, tests left out. */
const filesWith = (text: RegExp): string[] =>
  readdirSync(join(process.cwd(), 'src'), { recursive: true, encoding: 'utf8' })
    .filter((f) => /\.(css|tsx?)$/.test(f) && !/\.test\.tsx?$/.test(f) && text.test(read(`src/${f}`)))
    .sort()

test('green is drawn only where calls were served, and blue, where it is no link, only for a place in line: on the day of an account, on the path of a call, and in the settings for what is allowed and for a mode that waits', () => {
  expect(filesWith(/var\(--ok(-[a-z]+)?\)/)).toEqual(['components/events/events.css', 'pages/calls/calls.css'])
  expect(filesWith(/var\(--queued\)/)).toEqual(['pages/calls/calls.css'])
  expect(filesWith(/['"](green|blue)['"]/)).toEqual(['components/ui/badge.tsx', 'pages/calls/Timeline.tsx', 'pages/settings/Said.tsx', 'pages/settings/parts.tsx'])
  expect(read('src/pages/settings/Said.tsx').match(/case '\w+':\n\s+return \{ tone: '(green|blue)'/g)?.map((m) => m.replace(/\s+/g, ' '))).toEqual(["case 'on_full_wait': return { tone: 'blue'", "case 'fallback_on': return { tone: 'green'"])
})

test('no dot, note or tone says "fine" in green: a state that needs nobody stays neutral', () => {
  const ui = read('src/components/ui/ui.css')
  for (const gone of ['.dot--ok', '.note--success', '.tone-ok']) expect(ui, gone).not.toContain(gone)
  expect(read('src/styles/base.css')).not.toContain('.tone-ok')
  const tokens = read('src/styles/tokens.css')
  for (const gone of ['--ok-text', '--dot-ok', '--ok-bg:']) expect(tokens, gone).not.toContain(gone)
  expect(read('src/components/ui/note.tsx')).not.toContain("'success'")
})

test('the cells of a table stand at the middle of their row; only on a phone, where one holds up to four lines, do they read across from the first', () => {
  expect(read('src/components/ui/ui.css')).toMatch(/\.table th,\s*\.table td\s*\{[^}]*vertical-align:\s*middle/)
  const blocks = read('src/components/blocks/blocks.css')
  expect(blocks.match(/vertical-align/g)).toHaveLength(1)
  expect(blocks.slice(blocks.indexOf('@media (max-width: 767px)'))).toMatch(/\.crow-cell\s*\{\s*vertical-align:\s*top/)
})

test('a row of the path has one height for its first line of cells, whether one line of words stands in it or two, and its dot is at the middle of that line', () => {
  const css = read('src/pages/calls/calls.css')
  expect(css).toMatch(/\.calls-tl__row\s*\{[^}]*grid-template-rows:\s*minmax\(56px, auto\)/)
  expect(css).toMatch(/\.calls-tl__end::before\s*\{[^}]*grid-row:\s*1;[^}]*height:\s*var\(--dot\)/)
  expect(css.match(/--dot:[^;]+/g)).toEqual(['--dot: 50%', '--dot: 18px'])
})

test('no page in Chinese asks for the 600 cut of Geist Sans: what is 600 is a heading or the wordmark, and is 500 there', () => {
  const sheets = filesWith(/font-weight:\s*600/)
    .filter((f) => f !== 'styles/fonts.css')
    .map((f) => read(`src/${f}`))
    .join('\n')
  const bold = [...sheets.matchAll(/^([^\n{}]+?)\s*\{[^{}]*font-weight:\s*600/gm)].map((m) => m[1])
  expect(bold.length).toBeGreaterThan(10)
  // The code of a sign-in is Mono; the title of a dialog is an h2, which base.css sets to 500; no page has an h4.
  expect(bold.filter((s) => !sheets.includes(`:lang(zh) ${s}`))).toEqual(['.login__code-value', '.dialog__title', 'h4'])
  expect(filesWith(/<h4\b/)).toEqual([])
})
