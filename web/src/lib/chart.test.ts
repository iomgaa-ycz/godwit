import { expect, test } from 'vitest'
import { barWidth, smoothPath, timeAxis, valueTicks } from './chart'

const HOUR = 3_600_000
const DAY = 24 * HOUR

/** Runs `read` with the reader's clock set to `zone`. */
function inZone<T>(zone: string, read: () => T): T {
  const was = process.env.TZ
  process.env.TZ = zone
  try {
    return read()
  } finally {
    if (was === undefined) delete process.env.TZ
    else process.env.TZ = was
  }
}

test.each([
  [0, [0, 1]],
  [1, [0, 1]],
  [3, [0, 1, 2, 3]],
  [4, [0, 2, 4]],
  [7, [0, 4, 8]],
  [100, [0, 50, 100]],
  [101, [0, 40, 80, 120]],
  [115_347, [0, 40_000, 80_000, 120_000]],
])('the value axis over a tallest bar of %i', (max, ticks) => {
  expect(valueTicks(max)).toEqual(ticks)
})

test('the value axis always reaches the tallest bar on two or three even whole steps, and wastes little height', () => {
  for (let max = 4; max < 2_000_000; max = Math.ceil(max * 1.07)) {
    const ticks = valueTicks(max)
    const step = ticks[1]
    expect(ticks.length === 3 || ticks.length === 4, String(max)).toBe(true)
    expect(ticks, String(max)).toEqual(ticks.map((_, i) => i * step))
    expect(Number.isInteger(step), String(max)).toBe(true)
    expect(ticks[ticks.length - 1], String(max)).toBeGreaterThanOrEqual(max)
    expect(max / ticks[ticks.length - 1], String(max)).toBeGreaterThan(0.6)
  }
})

test('a bar is never wider than its cap nor than its slot: 36 px for up to ten buckets, 18 px for up to 32', () => {
  expect([barWidth(180, 7), barWidth(60, 7), barWidth(40, 8)]).toEqual([36, 25, 16])
  expect([barWidth(50, 24), barWidth(20, 25)]).toEqual([18, 11])
  expect([barWidth(20, 60), barWidth(8, 145), barWidth(4, 145), barWidth(2, 145)]).toEqual([18, 6, 3, 2])
  for (const count of [1, 7, 10, 11, 24, 32, 33, 145]) {
    for (let slot = 2; slot < 400; slot += 3) {
      expect(barWidth(slot, count)).toBeLessThanOrEqual(count <= 10 ? 36 : count <= 32 ? 18 : slot)
      expect(barWidth(slot, count)).toBeLessThanOrEqual(slot)
    }
  }
})

// 2026-12-18 is a Friday. A day's bucket starts at midnight UTC wherever the reader is.
const FRIDAY = Date.UTC(2026, 11, 18)

test.each([
  ['Asia/Shanghai', ['12/18 周五', '12/19 周六', '12/20 周日']],
  ['America/New_York', ['12/18 周五', '12/19 周六', '12/20 周日']],
  ['Pacific/Honolulu', ['12/18 周五', '12/19 周六', '12/20 周日']],
  ['Pacific/Kiritimati', ['12/19 周六', '12/20 周日', '12/21 周一']],
])('a day of UTC is named by the local day most of it falls on, under the middle of its bar: %s', (zone, names) => {
  const labels = inZone(zone, () => timeAxis(FRIDAY, DAY, 3, 600, 'zh-CN'))
  expect(labels).toEqual(names.map((text, i) => ({ x: 100 + i * 200, text, clock: false })))
})

test('where a day has no room for its whole name every second or third has one, the newest among them, so no two read alike; many days have the date alone', () => {
  const texts = (step: number, count: number, width: number, lang = 'zh-CN') => inZone('Asia/Shanghai', () => timeAxis(FRIDAY, step, count, width, lang).map((l) => l.text))
  expect(texts(DAY, 7, 540)).toHaveLength(7)
  expect(texts(DAY, 7, 420)).toEqual(['12/18 周五', '12/20 周日', '12/22 周二', '12/24 周四'])
  expect(texts(DAY, 8, 340)).toEqual(['12/19 周六', '12/21 周一', '12/23 周三', '12/25 周五'])
  expect(texts(DAY, 8, 268)).toEqual(['12/19 周六', '12/22 周二', '12/25 周五'])
  for (let width = 180; width < 900; width += 37) expect(new Set(texts(DAY, 8, width)).size, String(width)).toBe(texts(DAY, 8, width).length)
  expect(texts(DAY, 2, 400, 'en')).toEqual(['Fri 12/18', 'Sat 12/19'])
  expect(texts(DAY, 30, 1200)).toHaveLength(15)
  expect(texts(3 * DAY, 4, 400)).toEqual(['12/18', '12/21', '12/24', '12/27'])
})

test('on a phone the name of the newest day keeps clear of the edge of its panel; the others stand under their bars', () => {
  const at = (count: number, width: number) => inZone('Asia/Shanghai', () => timeAxis(FRIDAY, DAY, count, width, 'zh-CN').map((l) => l.x))
  expect(at(8, 268)).toEqual([50.25, 150.75, 246])
  expect(at(8, 238)).toEqual([44.625, 133.875, 216])
  expect(at(7, 700)).toEqual([50, 150, 250, 350, 450, 550, 650])
})

test('hours stand on round local hours, the new day named in place of its midnight', () => {
  const from = Date.UTC(2026, 11, 24, 15)
  const china = inZone('Asia/Shanghai', () => timeAxis(from, HOUR, 25, 1250, 'zh-CN'))
  expect(china.map((l) => ({ ...l, x: Math.round(l.x) }))).toEqual([
    { x: 50, text: '12/25 周五', clock: false },
    ...['03:00', '06:00', '09:00', '12:00', '15:00', '18:00', '21:00'].map((text, i) => ({ x: 50 + (i + 1) * 150, text, clock: true })),
  ])
  const india = inZone('Asia/Kolkata', () => timeAxis(from, HOUR, 25, 1250, 'zh-CN'))
  expect(india.filter((l) => l.clock).every((l) => /^\d\d:00$/.test(l.text))).toBe(true)
  expect([india[0].text, india[0].x]).toEqual(['21:00', 25])
})

test('the day the clocks change keeps its labels on round hours, in order', () => {
  const labels = inZone('America/New_York', () => timeAxis(Date.UTC(2026, 10, 1, 2), HOUR, 25, 1250, 'en'))
  expect(labels.filter((l) => l.clock).every((l) => Number(l.text.slice(0, 2)) % 3 === 0 && l.text.endsWith(':00'))).toBe(true)
  for (const [i, l] of labels.entries()) if (i > 0) expect(l.x).toBeGreaterThan(labels[i - 1].x)
})

test('at any width there are at most nine clock labels, none cut at an edge and none on top of another', () => {
  for (const [step, count] of [[HOUR, 24], [HOUR, 25], [8 * HOUR, 10], [600_000, 24], [600_000, 145], [60_000, 61], [60_000, 1]]) {
    for (let width = 240; width <= 1300; width += 53) {
      const labels = inZone('Asia/Shanghai', () => timeAxis(Date.UTC(2026, 11, 24, 15, 34), step, count, width, 'zh-CN'))
      expect(labels.length).toBeLessThanOrEqual(10)
      for (const [i, l] of labels.entries()) {
        const half = (l.clock ? l.text.length * 7.3 : l.text.length * 8) / 2
        expect(l.x - half, `${l.text} at ${width}`).toBeGreaterThanOrEqual(-1)
        expect(l.x + half, `${l.text} at ${width}`).toBeLessThanOrEqual(width + 1)
        if (i > 0) expect(l.x - labels[i - 1].x, `${labels[i - 1].text} ${l.text} at ${width}`).toBeGreaterThanOrEqual(48)
      }
    }
  }
})

test('a clock label stands where a bucket starts, never in the middle of one', () => {
  const from = Date.UTC(2026, 11, 24)
  for (const [step, counts] of [[60_000, [2, 5, 30, 119]], [600_000, [12, 13, 40, 144]], [HOUR, [24, 25, 71]], [8 * HOUR, [9, 10, 20]]] as const) {
    for (const count of counts) {
      for (const width of [280, 640, 1200]) {
        const labels = inZone('Asia/Shanghai', () => timeAxis(from, step, count, width, 'zh-CN'))
        expect(labels.length, `${count} of ${step} at ${width}`).toBeGreaterThan(0)
        for (const l of labels) expect(Math.abs((l.x / width) * count - Math.round((l.x / width) * count)), `${l.text}, ${count} of ${step} at ${width}`).toBeLessThan(1e-6)
      }
    }
  }
})

test('a ledger one bucket old has its start under the bar', () => {
  for (const step of [60_000, 600_000]) expect(inZone('Asia/Shanghai', () => timeAxis(Date.UTC(2026, 11, 24, 0, 20), step, 1, 1200, 'zh-CN'))).toEqual([{ x: 600, text: '08:20', clock: true }])
})

test('a span that cannot be read has no labels, and asking for them ends', () => {
  for (const [from, step, count, width] of [[NaN, HOUR, 24, 900], [FRIDAY, NaN, 24, 900], [FRIDAY, 0, 24, 900], [FRIDAY, -HOUR, 24, 900], [FRIDAY, HOUR, 0, 900], [FRIDAY, Infinity, 3, 900], [FRIDAY, HOUR, 24, 0], [FRIDAY, HOUR, 24, NaN]]) {
    expect(timeAxis(from, step, count, width, 'zh-CN')).toEqual([])
  }
})

test('the smooth line goes through every point and never past the two it joins', () => {
  const ys = [22, 3, 22, 22, 10, 9.5, 4, 22]
  const path = smoothPath(ys, 2, 18)
  const numbers = path.match(/-?\d+(\.\d+)?/g)?.map(Number) ?? []
  expect(numbers.slice(0, 2)).toEqual([2, 22])
  for (let i = 1; i < ys.length; i++) {
    const [x1, y1, x2, y2, x, y] = numbers.slice(2 + (i - 1) * 6, 2 + i * 6)
    expect([x, y]).toEqual([2 + i * 18, ys[i]])
    expect([x1, x2]).toEqual([2 + (i - 1) * 18 + 6, x - 6])
    for (const control of [y1, y2]) {
      expect(control).toBeGreaterThanOrEqual(Math.min(ys[i - 1], ys[i]) - 0.01)
      expect(control).toBeLessThanOrEqual(Math.max(ys[i - 1], ys[i]) + 0.01)
    }
  }
  expect([smoothPath([], 0, 1), smoothPath([5], 2, 9)]).toEqual(['', 'M2,5'])
})
