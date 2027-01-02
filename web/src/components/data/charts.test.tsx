import '../../i18n'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { StatsBucket } from '../../data'
import { valueTicks } from '../../lib/chart'
import { TooltipProvider } from '../ui/tooltip'
import { AreaCurve } from './AreaCurve'
import { OutcomeBars, OutcomeLegend, TrendSpark } from './charts'

const HOUR = 3_600_000
const DAY = 24 * HOUR
const FROM = Date.UTC(2026, 11, 18)
const zone = process.env.TZ

beforeEach(() => {
  process.env.TZ = 'Asia/Shanghai'
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  if (zone === undefined) delete process.env.TZ
  else process.env.TZ = zone
})

type Segments = StatsBucket['segments']
const bucket = (i: number, segments: Partial<Segments>, step = DAY): StatsBucket => {
  const all: Segments = { first_try: 0, recovered: 0, not_recovered: 0, other: 0, undetermined: 0, ...segments }
  return { from: new Date(FROM + i * step).toISOString(), to: new Date(FROM + (i + 1) * step).toISOString(), calls: Object.values(all).reduce((a, b) => a + b, 0), segments: all, cost_micros: null, list_cost_micros: null }
}
const WEEK = [bucket(0, {}), bucket(1, { first_try: 33_000 }), bucket(2, { first_try: 115_000, recovered: 300, not_recovered: 47 }), bucket(3, { first_try: 69_000, not_recovered: 3 }), bucket(4, {}), bucket(5, { first_try: 4_600 }), bucket(6, { first_try: 2, other: 1 })]
const draw = (node: React.ReactElement) => render(<TooltipProvider>{node}</TooltipProvider>).container
const slots = (of: HTMLElement) => [...of.querySelectorAll<HTMLElement>('.obars__col')]
const boxOf = (path: Element) => {
  const n = path.getAttribute('d')?.match(/-?\d+(\.\d+)?/g)?.map(Number) ?? []
  const [xs, ys] = [[n[0], n[7], n[8], n[10]], [n[1], n[2], n[4]]]
  return { left: Math.min(...xs), right: Math.max(...xs), top: Math.min(...ys), foot: Math.max(...ys) }
}

test('a bucket is a slot with its local span and its calls; seven bars are at most 36 pixels wide, in the middle of their slots', () => {
  const view = draw(<OutcomeBars buckets={WEEK} height={140} />)
  expect(slots(view).map((s) => s.getAttribute('aria-label'))).toEqual([
    '12/18 周五 08:00 – 12/19 周六 08:00: 0',
    '12/19 周六 08:00 – 12/20 周日 08:00: 33,000',
    '12/20 周日 08:00 – 12/21 周一 08:00: 115,347',
    '12/21 周一 08:00 – 12/22 周二 08:00: 69,003',
    '12/22 周二 08:00 – 12/23 周三 08:00: 0',
    '12/23 周三 08:00 – 12/24 周四 08:00: 4,600',
    '12/24 周四 08:00 – 12/25 周五 08:00: 3',
  ])
  expect([...view.querySelectorAll('.obars__tick')].map((e) => e.textContent)).toEqual(['12/18 周五', '12/19 周六', '12/20 周日', '12/21 周一', '12/22 周二', '12/23 周三', '12/24 周四'])
  expect([...view.querySelectorAll('.obars__y')].map((e) => e.textContent)).toEqual(['0', '4 万', '8 万', '12 万'])
  const slot = 1200 / 7
  const bars = [...view.querySelectorAll('.obars__svg > g')]
  expect(bars).toHaveLength(7)
  bars.forEach((g, i) => {
    for (const part of g.querySelectorAll('path')) {
      const { left, right } = boxOf(part)
      expect(right - left).toBeLessThanOrEqual(36)
      expect(Math.abs((left + right) / 2 - (i + 0.5) * slot)).toBeLessThanOrEqual(1)
    }
  })
})

test('the parts are drawn to scale; one thinner than a pixel is left out, and a bucket with any call is never invisible', () => {
  const view = draw(<OutcomeBars buckets={WEEK} height={120} />)
  const parts = (i: number) => [...(view.querySelectorAll('.obars__svg > g')[i]?.querySelectorAll('path') ?? [])]
  expect(WEEK.map((_, i) => parts(i).length)).toEqual([0, 1, 1, 1, 0, 1, 1])
  const height = (i: number) => boxOf(parts(i)[0]).foot - boxOf(parts(i)[0]).top
  expect([height(1), height(2), height(3), height(5), height(6)]).toEqual([33, 115, 69, 5, 1])
  cleanup()
  const mixed = draw(<OutcomeBars buckets={[bucket(0, { first_try: 40, recovered: 20, undetermined: 20, other: 20, not_recovered: 20 })]} height={120} />)
  const stack = [...mixed.querySelectorAll('.obars__svg > g path')]
  expect(stack.map((p) => p.getAttribute('class'))).toEqual(['obars__seg c-first', 'obars__seg c-absorbed', 'obars__seg c-neutral', 'obars__seg c-other', 'obars__seg c-bad'])
  const boxes = stack.map(boxOf)
  for (let i = 1; i < boxes.length; i++) expect(boxes[i].foot).toBeLessThan(boxes[i - 1].top)
  expect(stack[2].getAttribute('style')).toMatch(/fill: url\("?#/)
})

test('between two parts the taller one gives up a pixel, never the last one it has', () => {
  const view = draw(<OutcomeBars buckets={[bucket(0, { first_try: 3, recovered: 2, not_recovered: 3 }), bucket(1, { first_try: 150 })]} height={96} />)
  const boxes = [...view.querySelectorAll('.obars__svg > g')[0].querySelectorAll('path')].map(boxOf)
  const foot = boxes[0].foot
  expect(boxes.map((b) => [foot - b.foot, foot - b.top])).toEqual([[0, 1], [2, 3], [4, 5]])
})

const SMALL = [bucket(0, { first_try: 1, not_recovered: 1 }), bucket(1, { first_try: 33, not_recovered: 1 }), bucket(2, { first_try: 148, recovered: 1, not_recovered: 1 }), bucket(3, { first_try: 90, recovered: 30, not_recovered: 30 }), bucket(4, { not_recovered: 2 })]

test('a bar is exactly as high as its calls: a few lost ones never add to it, and are counted in the lane instead', () => {
  const view = draw(<OutcomeBars buckets={SMALL} height={96} />)
  const zero = Number(view.querySelector('.obars__zero')?.getAttribute('y1')) - 0.5
  const bars = [...view.querySelectorAll('.obars__svg > g')].map((g) => [...g.querySelectorAll('path')])
  expect(bars.map((parts) => zero - Math.min(...parts.map((p) => boxOf(p).top)))).toEqual([2, 34, 150, 150, 2].map((n) => Math.round(n * 0.64)))
  expect(bars.map((parts) => parts.map((p) => p.getAttribute('class')?.split(' ')[1]))).toEqual([['c-first'], ['c-first'], ['c-first'], ['c-first', 'c-absorbed', 'c-bad'], ['c-bad']])
  expect(slots(view).map((s) => s.textContent)).toEqual(['1', '1', '1', '30', '2'])
})

test('no bar is ever off by more than a pixel, whatever is in it, and its parts never overlap', () => {
  for (const top of [2, 7, 34, 150, 9_000]) {
    for (const height of [96, 140]) {
      const many = Array.from({ length: 40 }, (_, i) => bucket(i, { first_try: (i * 7) % 23, recovered: (i * 5) % 7, undetermined: i % 3, other: (i * 11) % 5, not_recovered: i % 4 }))
      const view = draw(<OutcomeBars buckets={[...many, bucket(40, { first_try: top })]} height={height} />)
      const zero = Number(view.querySelector('.obars__zero')?.getAttribute('y1')) - 0.5
      const scale = height / (valueTicks(Math.max(top, ...many.map((b) => b.calls))).at(-1) ?? 0)
      many.forEach((b, i) => {
        const boxes = [...view.querySelectorAll('.obars__svg > g')[i].querySelectorAll('path')].map(boxOf)
        if (b.calls === 0) return expect(boxes).toEqual([])
        const drawn = zero - Math.min(...boxes.map((x) => x.top))
        expect(Math.abs(drawn - Math.max(1, b.calls * scale)), `${b.calls} calls at ${scale}`).toBeLessThanOrEqual(1)
        boxes.forEach((x, k) => {
          expect(x.foot - x.top, `part ${k} of ${b.calls} calls at ${scale}`).toBeGreaterThan(0)
          if (k > 0) expect(x.foot).toBeLessThanOrEqual(boxes[k - 1].top)
        })
      })
      cleanup()
    }
  }
})

test('the zero line and the bars on it are inside the drawing, and the lane under it stands clear of the zero', () => {
  const view = draw(<OutcomeBars buckets={WEEK} height={120} />)
  const zero = Number(view.querySelector('.obars__zero')?.getAttribute('y1'))
  const foot = Number(view.querySelector('.obars__svg')?.getAttribute('height'))
  expect(foot - (zero - 0.5)).toBe(32)
  expect([...view.querySelectorAll('.obars__svg > g')].flatMap((g) => [...g.querySelectorAll('path')].slice(0, 1).map((p) => boxOf(p).foot))).toEqual(Array(5).fill(zero - 0.5))
})

test('the lane prints how many of each bucket were lost: a quiet dot for none, the red number, a red dot where a number has no room', () => {
  const lane = (view: HTMLElement) => slots(view).map((s) => (s.firstElementChild ? s.firstElementChild.className.replace('obars__', '') + (s.textContent ? `:${s.textContent}` : '') : null))
  const week = draw(<OutcomeBars buckets={WEEK} />)
  expect(lane(week)).toEqual(['dot', 'dot', 'loss:47', 'loss:3', 'dot', 'dot', 'dot'])
  expect(week.querySelector('.obars__lane')?.textContent).toBe('没救回来')
  cleanup()
  const hours = draw(<OutcomeBars buckets={Array.from({ length: 48 }, (_, i) => bucket(i, { first_try: 5, not_recovered: i === 7 ? 2 : 0 }, HOUR))} />)
  expect(lane(hours)[7]).toBe('dot obars__dot--lost')
  expect(lane(hours).filter((c) => c === 'dot')).toHaveLength(47)
})

test('where the quiet dots would run together the lane is a line, and only the lost buckets are marked on it', () => {
  const minutes = (count: number) => draw(<OutcomeBars buckets={Array.from({ length: count }, (_, i) => bucket(i, { first_try: 5, not_recovered: i === 7 ? 2 : 0 }, 60_000))} />)
  const marks = (view: HTMLElement) => [view.querySelectorAll('.obars__cols.is-dense').length, view.querySelectorAll('.obars__dot').length, view.querySelectorAll('.obars__dot--lost').length]
  expect(marks(minutes(200))).toEqual([0, 200, 1])
  cleanup()
  expect(marks(minutes(201))).toEqual([1, 1, 1])
})

test('the lane may only be left out while there is nothing lost to say', () => {
  const lost = draw(<OutcomeBars buckets={WEEK} lane={false} />)
  expect([lost.querySelector('.obars__lane')?.textContent, slots(lost)[2].textContent]).toEqual(['没救回来', '47'])
  cleanup()
  const none = draw(<OutcomeBars buckets={[WEEK[0], WEEK[1], WEEK[5]]} lane={false} />)
  expect([none.querySelector('.obars__lane'), slots(none)[1].childElementCount]).toEqual([null, 0])
})

test('the chart is one stop of the Tab key: arrows, Home and End move between the buckets', () => {
  const view = draw(<OutcomeBars buckets={WEEK} onSelect={() => undefined} />)
  const stops = () => slots(view).flatMap((s, i) => (s.tabIndex === 0 ? [i] : []))
  const press = (key: string) => fireEvent.keyDown(document.activeElement as Element, { key })
  expect(stops()).toEqual([1])
  act(() => slots(view)[1].focus())
  for (const [key, at] of [['ArrowRight', 2], ['ArrowRight', 3], ['ArrowLeft', 2], ['End', 6], ['ArrowRight', 6], ['Home', 0], ['ArrowLeft', 0]] as const) {
    press(key)
    expect([document.activeElement, stops()], key).toEqual([slots(view)[at], [at]])
  }
})

const cards = () => [...document.querySelectorAll<HTMLElement>('.tip--card')]
const press = (el: Element, pointerType: 'mouse' | 'touch') => {
  fireEvent.pointerDown(el, { button: 0, pointerType })
  fireEvent.click(el)
}
const onPhone = () => vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener: () => undefined, removeEventListener: () => undefined }))

test('a mouse press or Enter on a bucket narrows to its exact span and leaves no card; one with no calls narrows nothing', () => {
  const chosen: number[][] = []
  const view = draw(<OutcomeBars buckets={WEEK} onSelect={(from, to) => chosen.push([from, to])} />)
  press(slots(view)[0], 'mouse')
  expect(chosen).toEqual([])
  press(slots(view)[2], 'mouse')
  act(() => slots(view)[3].focus())
  expect(cards()).toHaveLength(1)
  fireEvent.click(slots(view)[3])
  expect(chosen).toEqual([[FROM + 2 * DAY, FROM + 3 * DAY], [FROM + 3 * DAY, FROM + 4 * DAY]])
  expect(cards()).toHaveLength(0)
  expect(slots(view).map((s) => s.classList.contains('is-live'))).toEqual([false, true, true, true, false, true, true])
})

test.each(['touch', 'narrow'])('without a hover to look first (%s), a press opens the card, and the card has the button that narrows', (how) => {
  if (how === 'narrow') onPhone()
  const chosen: number[][] = []
  const view = draw(<OutcomeBars buckets={WEEK} onSelect={(from, to) => chosen.push([from, to])} />)
  const last = slots(view)[6]
  press(last, how === 'touch' ? 'touch' : 'mouse')
  expect(chosen).toEqual([])
  const card = screen.getByRole('dialog', { name: /^12\/24 周四 08:00/ })
  expect([card.querySelector('.ocard__total')?.textContent, card.querySelector('.ocard__foot'), last.getAttribute('aria-expanded')]).toEqual(['3 个调用', null, 'true'])
  expect(view.querySelectorAll('.is-hover')).toHaveLength(2)
  fireEvent.click(within(card).getByRole('button', { name: '只看这段调用' }))
  expect(chosen).toEqual([[FROM + 6 * DAY, FROM + 7 * DAY]])
  expect([cards().length, view.querySelectorAll('.is-hover').length]).toEqual([0, 0])
  press(slots(view)[0], 'touch')
  expect(within(screen.getByRole('dialog')).queryByRole('button')).toBeNull()
})

test('a chart that only reads keeps the card of a pressed bucket open, with nothing to press in it', () => {
  const view = draw(<OutcomeBars buckets={WEEK} />)
  press(slots(view)[2], 'mouse')
  expect(within(screen.getByRole('dialog')).queryByRole('button')).toBeNull()
  expect(document.querySelector('.ocard__foot')).toBeNull()
  press(slots(view)[2], 'mouse')
  expect(cards()).toHaveLength(0)
  expect(slots(view).some((s) => s.classList.contains('is-live'))).toBe(false)
})

test('an edge bucket is named and chosen by the part of it inside the window', () => {
  const chosen: number[][] = []
  const window = { from: new Date(FROM + DAY + 16 * HOUR).toISOString(), to: new Date(FROM + 6 * DAY + 15 * HOUR + 34 * 60_000).toISOString() }
  const view = draw(<OutcomeBars buckets={WEEK.slice(1)} window={window} onSelect={(from, to) => chosen.push([from, to])} />)
  const names = slots(view).map((s) => s.getAttribute('aria-label'))
  expect([names[0], names[1], names[5]]).toEqual(['12/20 周日 00:00–08:00: 33,000', '12/20 周日 08:00 – 12/21 周一 08:00: 115,347', '12/24 周四 08:00–23:34: 3'])
  press(slots(view)[0], 'mouse')
  press(slots(view)[1], 'mouse')
  press(slots(view)[5], 'mouse')
  expect(chosen).toEqual([[Date.parse(window.from), FROM + 2 * DAY], [FROM + 2 * DAY, FROM + 3 * DAY], [FROM + 6 * DAY, Date.parse(window.to)]])
})

test('focus opens the card of a bucket: its local span, its results, the share lost, and how much of it the window holds', async () => {
  const window = { from: new Date(FROM + 2 * DAY + 16 * HOUR).toISOString(), to: new Date(FROM + 7 * DAY).toISOString() }
  const view = draw(<OutcomeBars buckets={WEEK} window={window} onSelect={() => undefined} />)
  act(() => slots(view)[2].focus())
  await waitFor(() => expect(document.querySelector('.tip--card .ocard')).not.toBeNull())
  const card = document.querySelector('.tip--card .ocard') as HTMLElement
  expect(card.querySelector('.ocard__when')?.textContent).toBe('12/21 周一 00:00–08:00')
  expect(card.querySelector('.ocard__note')?.textContent).toBe('只含窗口内的 8 小时')
  expect(card.querySelector('.ocard__total')?.textContent).toBe('115,347 个调用')
  expect([...card.querySelectorAll('.ocard__row')].map((r) => r.textContent)).toEqual(['首次即成功115,000', '救回300', '其他（含被拒）0', '没救回来0.04%47'])
  expect(card.querySelector('.ocard__foot')?.textContent).toBe('点一下只看这段')
  expect(view.querySelectorAll('.is-hover')).toHaveLength(2)
})

test('a card names the undetermined calls of its bucket where there are some, never a zero', async () => {
  const view = draw(<OutcomeBars buckets={[bucket(0, { first_try: 5, undetermined: 2 }), bucket(1, { first_try: 5 })]} />)
  for (const [i, results] of [['首次即成功5', '救回0', '不可判定2', '其他（含被拒）0', '没救回来0'], ['首次即成功5', '救回0', '其他（含被拒）0', '没救回来0']].entries()) {
    act(() => slots(view)[i].focus())
    await waitFor(() => expect([...document.querySelectorAll('.tip--card .ocard__row')].map((r) => r.textContent)).toEqual(results))
  }
})

test('a bucket the gateway sent without a readable end is still a bar, only the labels under the axis are missing', () => {
  const view = draw(<OutcomeBars buckets={[{ ...bucket(0, { first_try: 3 }, HOUR), to: 'soon' }, bucket(1, { first_try: 5 }, HOUR)]} />)
  expect(view.querySelectorAll('.obars__svg > g path')).toHaveLength(2)
  expect(view.querySelectorAll('.obars__tick')).toHaveLength(0)
})

test('the legend names only the results that appear', () => {
  draw(<OutcomeLegend buckets={WEEK} />)
  expect(screen.getAllByRole('listitem').map((l) => l.textContent)).toEqual(['首次即成功', '救回', '其他（含被拒）', '没救回来'])
})

const trend = (view: HTMLElement) => ({ line: view.querySelectorAll('.trend__line').length, base: view.querySelectorAll('.trend__base').length, dots: [...view.querySelectorAll('.trend__dot')].map((c) => [c.classList.contains('trend__dot--lost') ? 'lost' : 'calls', c.getAttribute('cx'), c.getAttribute('cy')]) })
const lines = (card: HTMLElement) => [...card.querySelectorAll('.ocard__row')].map((r) => r.textContent)

test('the small trend at rest is a line on its baseline and nothing more; a red dot marks each time with lost calls while its card is open; no calls leave the baseline alone, with nothing to open', async () => {
  const view = draw(<TrendSpark buckets={WEEK} title="走势 · 7 天" label="alpha" />)
  const calm = { line: 1, base: 1, dots: [] }
  expect(trend(view)).toEqual(calm)
  const button = screen.getByRole('button', { name: 'alpha' })
  act(() => button.focus())
  await waitFor(() => expect(cards()).toHaveLength(1))
  expect(trend(view)).toEqual({ line: 1, base: 1, dots: [['lost', '38', '3'], ['lost', '56', expect.stringMatching(/^10\./)]] })
  act(() => button.blur())
  await waitFor(() => expect(trend(view)).toEqual(calm))
  cleanup()
  const idle = draw(<TrendSpark buckets={[WEEK[0], WEEK[4]]} title="走势 · 7 天" label="quiet" />)
  expect([trend(idle), screen.getByRole('img', { name: 'quiet' }).textContent, screen.queryByRole('button')]).toEqual([{ line: 0, base: 1, dots: [] }, '', null])
})

test('the card of the small trend says how many calls, when most came and when some were lost; a press holds it', async () => {
  draw(<TrendSpark buckets={WEEK} title="走势 · 7 天" label="alpha 过去 7 天的调用走势" />)
  const button = screen.getByRole('button', { name: 'alpha 过去 7 天的调用走势' })
  act(() => button.focus())
  await waitFor(() => expect(cards()).toHaveLength(1))
  expect([cards()[0].getAttribute('role'), cards()[0].querySelector('.ocard__when')?.textContent, cards()[0].querySelector('.ocard__total')?.textContent]).toEqual(['tooltip', '走势 · 7 天', '221,953 个调用'])
  expect(lines(cards()[0])).toEqual(['最忙12/20 周日115,347', '没救回来50', '12/20 周日47', '12/21 周一3'])
  press(button, 'touch')
  expect(screen.getByRole('dialog', { name: 'alpha 过去 7 天的调用走势' }).querySelectorAll('.lostdot')).toHaveLength(2)
  press(button, 'touch')
  expect(cards()).toHaveLength(0)
})

test('the card names the hour of an hourly trend, at most eight with losses, the worst of them in their order, and counts the rest', () => {
  const hours = Array.from({ length: 24 }, (_, i) => bucket(i, { first_try: i, not_recovered: i < 11 ? i : 0 }, HOUR))
  draw(<TrendSpark buckets={hours} title="走势" label="hours" />)
  press(screen.getByRole('button'), 'mouse')
  expect(lines(screen.getByRole('dialog'))).toEqual(['最忙12/19 周六 07:0023', '没救回来55', ...[3, 4, 5, 6, 7, 8, 9, 10].map((n) => `12/18 周五 ${String(8 + n).padStart(2, '0')}:00${n}`), '另外 2 段时间3'])
  cleanup()
  draw(<TrendSpark buckets={[WEEK[1], WEEK[5]]} title="走势" label="none lost" />)
  press(screen.getByRole('button'), 'mouse')
  expect(lines(screen.getByRole('dialog'))).toEqual(['最忙12/19 周六33,000', '没救回来0'])
})

test('one bucket is no line: the small trend is a dot in the middle, red once it is looked at when it lost calls, and nothing when it had none', () => {
  const one = (segments: Partial<Segments>) => draw(<TrendSpark buckets={[bucket(0, segments, 60_000)]} title="走势" label={JSON.stringify(segments)} />)
  const lossy = one({ first_try: 63, not_recovered: 1 })
  expect([trend(one({ first_try: 64 })).dots, trend(lossy).dots, trend(one({})).dots]).toEqual([[['calls', '56', '3']], [['calls', '56', '3']], []])
  press(screen.getByRole('button', { name: '{"first_try":63,"not_recovered":1}' }), 'mouse')
  expect(lines(screen.getByRole('dialog'))).toEqual(['没救回来1'])
  expect(trend(lossy).dots).toEqual([['lost', '56', '3']])
})

test('AreaCurve aligns 7-day date labels directly under data points and supports keyboard inspection', () => {
  const view = draw(<AreaCurve buckets={WEEK} label="过去 7 天请求量" />)
  const ticks = [...view.querySelectorAll('.acurve__x')].map((t) => ({ x: Number(t.getAttribute('x')), text: t.textContent ?? '' }))
  expect(ticks.length).toBeGreaterThanOrEqual(2)
  expect(ticks.every((t) => /^\d\d\/\d\d/.test(t.text))).toBe(true)
  expect(ticks.some((t) => /^\d\d:\d\d$/.test(t.text))).toBe(false)
  const hitBtns = [...view.querySelectorAll<HTMLElement>('.acurve__hit[role="button"]')]
  expect(hitBtns).toHaveLength(WEEK.length)
  fireEvent.focus(hitBtns[2])
  expect(view.querySelector('.acurve__tip')?.textContent).toContain('115,347')
  fireEvent.keyDown(hitBtns[2], { key: 'ArrowRight' })
  expect(view.querySelector('.acurve__tip')?.textContent).toContain('69,003')
})

test('AreaCurve says over what time its peak of recovered calls was reached', () => {
  const HOUR = 3_600_000
  const peak = (step: number) => draw(<AreaCurve buckets={[bucket(0, { first_try: 3 }, step), bucket(1, { first_try: 9, recovered: 4 }, step), bucket(2, { first_try: 2, recovered: 1 }, step)]} label="请求量" />).textContent
  expect(peak(24 * HOUR)).toContain('单日最高救回 4 次')
  expect(peak(HOUR)).toContain('单小时最高救回 4 次')
  expect(peak(6 * HOUR)).toContain('单段最高救回 4 次')
})

test('AreaCurve clears active tooltip when series shrinks and does not resurface when it grows back', () => {
  const { container, rerender } = render(
    <TooltipProvider>
      <AreaCurve buckets={WEEK} label="过去 7 天请求量" />
    </TooltipProvider>,
  )
  const hitBtns = [...container.querySelectorAll<HTMLElement>('.acurve__hit[role="button"]')]
  fireEvent.mouseEnter(hitBtns[5])
  expect(container.querySelector('.acurve__tip')?.textContent).toContain('4,600')

  rerender(
    <TooltipProvider>
      <AreaCurve buckets={WEEK.slice(0, 3)} label="过去 7 天请求量" />
    </TooltipProvider>,
  )
  expect(container.querySelector('.acurve__tip')).toBeNull()

  rerender(
    <TooltipProvider>
      <AreaCurve buckets={WEEK} label="过去 7 天请求量" />
    </TooltipProvider>,
  )
  expect(container.querySelector('.acurve__tip')).toBeNull()
})
