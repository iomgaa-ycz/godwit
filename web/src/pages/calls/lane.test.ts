import { expect, test } from 'vitest'
import { barsIn, between, labelsIn, MIN_BAR, sideOf, textWidth, type Box } from './lane'

const LANE = 560
const right = (b: Box): number => b.left + b.width
/** No bar over the one before it, none outside the lane. */
const tidy = (boxes: Box[], lane = LANE): void => {
  boxes.forEach((b, i) => {
    expect(b.left, `bar ${i} starts inside`).toBeGreaterThanOrEqual(0)
    expect(right(b), `bar ${i} ends inside`).toBeLessThanOrEqual(lane + 1e-6)
    if (i > 0) expect(b.left - right(boxes[i - 1]), `air before bar ${i}`).toBeGreaterThan(0)
  })
}

test('a bar that is long enough stands exactly where the axis puts it', () => {
  expect(barsIn([{ from: 0.25, to: 0.75 }], LANE)).toEqual([{ left: 140, width: 280 }])
  expect(barsIn([], LANE)).toEqual([])
})

test('no bar is ever a sliver: the shortest is eight pixels, at either end of the lane too', () => {
  for (const at of [0, 0.4, 1]) {
    const boxes = barsIn([{ from: at, to: at }], LANE)
    expect(boxes[0].width).toBe(MIN_BAR)
    tidy(boxes)
  }
})

test('bars of the same moment stand side by side in their order, with air between them', () => {
  const boxes = barsIn([{ from: 0, to: 0.0001 }, { from: 0.0001, to: 0.0002 }, { from: 0.5, to: 0.6 }], LANE)
  tidy(boxes)
  expect(boxes.map((b) => Math.round(b.width))).toEqual([8, 8, 56])
  expect(boxes[1].left).toBe(10)
  expect(boxes[2].left).toBe(280)
})

test('bars at the end of the lane move left to make room, and a long one gives what the short ones need', () => {
  const crowd = barsIn([{ from: 0.02, to: 0.98 }, ...Array.from({ length: 6 }, () => ({ from: 0.99, to: 0.99 }))], LANE)
  tidy(crowd)
  expect(crowd.slice(1).every((b) => b.width === MIN_BAR)).toBe(true)
  expect(crowd[0].width).toBeLessThan(0.96 * LANE)
  expect(crowd[0].width).toBeGreaterThan(0.8 * LANE)
})

test('more bars than the lane has room for get thinner together and still lie inside it', () => {
  for (const n of [56, 70, 200, 900]) {
    const boxes = barsIn(Array.from({ length: n }, (_, i) => ({ from: i / n, to: i / n })), LANE)
    tidy(boxes)
    expect(new Set(boxes.map((b) => b.width.toFixed(6))).size, String(n)).toBe(1)
    expect(boxes[0].width, String(n)).toBeGreaterThan(0)
  }
})

test('what lies between two marks is drawn only where there is room for it', () => {
  expect(between({ left: 0, width: 8 }, { left: 100, width: 8 })).toEqual({ left: 10, width: 88 })
  expect(between({ left: 0, width: 8 }, { left: 14, width: 8 })).toBeNull()
})

test('a text is taken for a little wider than it is, never for narrower', () => {
  // Measured in Chromium, Geist Sans at 12 pixels with the Chinese face behind it.
  const measured = { '冷却等待 12 分 27 秒（轴已折叠）': 184.8, 'Cooldown wait 12m 27s (collapsed)': 200.1, 'Quota wait 1h 59m (collapsed)': 171.3, '298 ms': 41.3, '298ms': 38.3, '4.2 秒': 31.8, '≤ 1 小时 59 分': 76.5, '12 分 27 秒': 61.8 }
  for (const [text, width] of Object.entries(measured)) {
    expect(textWidth(text), text).toBeGreaterThanOrEqual(width)
    expect(textWidth(text), text).toBeLessThanOrEqual(width * 1.15)
  }
})

test('a label of the axis that would touch the one at its end, or the one before it, is left out', () => {
  const minutes = (all: number[], lane: number) => all.map((m) => ({ at: (m / 17.68) * lane, text: `${m} 分钟` }))
  const kept = (lane: number) => labelsIn(minutes([5, 10, 15], lane), '17 分 41 秒', lane).map((l) => l.text)
  expect(kept(530)).toEqual(['5 分钟', '10 分钟'])
  expect(kept(900)).toEqual(['5 分钟', '10 分钟', '15 分钟'])
  expect(kept(160)).toEqual(['5 分钟'])
  expect(kept(60)).toEqual([])
})

test('the words beside a mark stand after it, before it at the end of the lane, and nowhere when neither side has room', () => {
  expect(sideOf({ left: 0, width: 8 }, '298 ms', LANE)).toBe('after')
  expect(sideOf({ left: 540, width: 8 }, '298 ms', LANE)).toBe('before')
  expect(sideOf({ left: 20, width: 20 }, '12 分 27 秒', 60)).toBeNull()
})
