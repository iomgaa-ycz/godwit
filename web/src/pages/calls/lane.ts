// Where the marks and the words of one lane of the waterfall stand, in pixels
// from its left end. The axis says where a moment is; this keeps what is drawn
// there readable: a try of 300 ms beside a wait of an hour is still a bar.

export interface Box {
  left: number
  width: number
}

/** The shortest a bar gets. Any shorter, and it reads as a stray letter. */
export const MIN_BAR = 8
/** The air between two marks. */
const AIR = 2
/** The air between a mark and the words beside it. */
export const BESIDE = 6

/**
 * The bars of one lane, in the order of time, from their places on the axis (0
 * to 1): each as long as it took but never shorter than MIN_BAR, never over the
 * one before it, never outside the lane. Where the short ones need more room
 * than the lane has left, the long ones give it; where there are too many for
 * that, all get thinner.
 */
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

/** The room between two marks, or null when it is too small to draw anything in. */
export function between(a: Box, b: Box): Box | null {
  const left = a.left + a.width + AIR
  const width = b.left - AIR - left
  return width >= MIN_BAR ? { left, width } : null
}

/** About how wide a text of 12 pixels gets, and rather a little more than less: Chinese a full square a letter, Latin by three widths of letter. */
export function textWidth(text: string): number {
  return [...text].reduce((sum, c) => sum + (c > '⺀' ? 12.1 : 'mwMW'.includes(c) ? 11 : 'iljftrI .,:·()'.includes(c) ? 4 : 7.3), 0)
}

/** The least air between two labels of the axis. */
const APART = 12

/** The labels that have room on an axis which says "0" at its start and `last` at its end: clear of both, and of the one kept before them. `at` is the middle of a label. */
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

/** On which side of a mark a text has room: after it, before it where the lane ends too soon, null where neither will do. */
export function sideOf(mark: Box, text: string, lane: number): 'after' | 'before' | null {
  const room = textWidth(text) + BESIDE
  if (mark.left + mark.width + room <= lane) return 'after'
  return mark.left >= room ? 'before' : null
}
