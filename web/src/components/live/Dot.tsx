import type { WireAccount } from '../../data'

export type Shape = 'idle' | 'project' | WireAccount['state']

const TONES: Record<Shape, string> = {
  project: 'ldot ldot--ink',
  normal: 'ldot ldot--ok',
  quota_tight: 'ldot ldot--ok',
  idle: 'ldot ldot--idle',
  cooling: 'ldot ldot--warn',
  breaker_open: 'ldot ldot--warn',
  half_open: 'ldot ldot--warn',
  quota_exhausted: 'ldot ldot--warn',
  locked: 'ldot ldot--bad',
  low_balance: 'ldot ldot--bad',
  balance_exhausted: 'ldot ldot--bad',
}

export function shapeOf(state: WireAccount['state'], busy: boolean): Shape {
  if (state === 'normal') return busy ? 'normal' : 'idle'
  return Object.hasOwn(TONES, state) ? state : 'idle'
}

function Mark({ shape }: { shape: Shape }) {
  switch (shape) {
    case 'idle':
      return <circle className="ldot__hollow" cx="6" cy="6" r="4" />
    case 'quota_tight':
      return (
        <>
          <circle cx="6" cy="6" r="5" />
          <path className="ldot__cut" d="M6 0v12" />
        </>
      )
    case 'cooling':
      return (
        <>
          <circle cx="6" cy="6" r="5" />
          <path className="ldot__cut" d="M0 8.5 8.5 0M3.5 12 12 3.5" />
        </>
      )
    case 'breaker_open':
      return (
        <>
          <circle className="ldot__hollow" cx="6" cy="6" r="4.5" />
          <path className="ldot__line" d="m3 3 6 6" />
        </>
      )
    case 'half_open':
      return (
        <>
          <circle className="ldot__hollow" cx="6" cy="6" r="4.5" />
          <path d="M6 1.5a4.5 4.5 0 0 0 0 9z" />
        </>
      )
    case 'quota_exhausted':
      return (
        <>
          <circle cx="6" cy="6" r="5" />
          <path className="ldot__cut" d="M2 6h8" />
        </>
      )
    case 'locked':
      return <path fillRule="evenodd" d="M1 1h10v10H1zM6 4a2 2 0 1 0 0 4 2 2 0 0 0 0-4z" />
    case 'low_balance':
      return <path fillRule="evenodd" d="M6 .5 12 11.5H0zM6 6a1.75 1.75 0 1 0 0 3.5A1.75 1.75 0 0 0 6 6z" />
    case 'balance_exhausted':
      return <path fillRule="evenodd" d="M0 .5h12L6 11.5zM6 2.5A1.75 1.75 0 1 0 6 6a1.75 1.75 0 0 0 0-3.5z" />
    default:
      return <circle cx="6" cy="6" r="4.5" />
  }
}

export function Dot({ shape }: { shape: Shape }) {
  return (
    <svg className={TONES[shape]} data-shape={shape} width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
      <Mark shape={shape} />
    </svg>
  )
}
