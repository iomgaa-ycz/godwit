export interface Box {
  left: number
  width: number
}

export const MIN_BAR = 8
const AIR = 2
export const BESIDE = 6

export function barsIn(places: readonly { from: number; to: number }[], lane: number): Box[] {
  const n = places.length
  if (n === 0) return []
  const air = n * (MIN_BAR + AIR) <= lane ? AIR : Math.min(1, lane / (2 * n))
  const room = lane - air * (n - 1)
  const least = Math.min(MIN_BAR, room / n)
  const over = places.map((p) => Math.max(0, (p.to - p.from) * lane - least))
  const give = Math.min(1, (room - n * least) / Math.max(1e-9, over.reduce((sum, x) => sum + x, 0)))
  const boxes = places.map((p, i) => ({ left: p.from * lane, width: least + over[i] * give }))
  for (let i = 1; i < n; i++) boxes[i].left = Math.max(boxes[i].left, boxes[i - 1].left + boxes[i - 1].width + air)
  let edge = lane
  for (let i = n - 1; i >= 0; i--) {
    boxes[i].left = Math.max(0, Math.min(boxes[i].left, edge - boxes[i].width))
    edge = boxes[i].left - air
  }
  return boxes
}

export function between(a: Box, b: Box): Box | null {
  const left = a.left + a.width + AIR
  const width = b.left - AIR - left
  return width >= MIN_BAR ? { left, width } : null
}

export function textWidth(text: string): number {
  return [...text].reduce((sum, c) => sum + (c > '⺀' ? 12.1 : 'mwMW'.includes(c) ? 11 : 'iljftrI .,:·()'.includes(c) ? 4 : 7.3), 0)
}

const APART = 12

export function labelsIn<T extends { at: number; text: string }>(labels: readonly T[], last: string, lane: number): T[] {
  const end = lane - textWidth(last) - APART
  let edge = textWidth('0') + APART
  return labels.filter(({ at, text }) => {
    const half = textWidth(text) / 2
    if (at - half < edge || at + half > end) return false
    edge = at + half + APART
    return true
  })
}

export function sideOf(mark: Box, text: string, lane: number): 'after' | 'before' | null {
  const room = textWidth(text) + BESIDE
  if (mark.left + mark.width + room <= lane) return 'after'
  return mark.left >= room ? 'before' : null
}
