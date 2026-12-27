import { Link2 } from 'lucide-react'
import type { CSSProperties, ReactNode } from 'react'
import { vendorOf } from '../../data/views/accounts'
import { MONO_ICONS, VENDOR_ICON } from './meta'

/** Brand marks keep their own colours; single-colour marks take the ink colour of the theme via a mask. */
function Mark({ id, src, size }: { id: string; src: string; size: number }) {
  if (MONO_ICONS.has(id)) {
    const style = { width: size, height: size, '--mark-src': `url("${src}")` } as CSSProperties
    return <span className="mark mark--mono" style={style} aria-hidden="true" />
  }
  return <img className="mark" src={src} width={size} height={size} alt="" aria-hidden="true" draggable={false} />
}

/** A maker without a mark here is the first letter of its preset; an endpoint of one's own is a link. */
function NoMark({ preset, size }: { preset: string | null; size: number }) {
  const letter = preset?.match(/[a-z]/i)?.[0].toUpperCase()
  return (
    <span className="mark mark--none" style={{ width: size, height: size, fontSize: Math.round(size * 0.55) }} aria-hidden="true">
      {letter ?? <Link2 size={Math.round(size * 0.65)} strokeWidth={2} />}
    </span>
  )
}

/** Neutral tile behind a mark (radius 6, hairline ring) so every vendor sits on the same ground in both themes. */
function Tile({ children, size }: { children: ReactNode; size: number }) {
  return (
    <span className="mark-tile" style={{ width: size, height: size }} aria-hidden="true">
      {children}
    </span>
  )
}

/** The mark of a preset's maker, in a box that is never empty: preset cards (tile), account rows (bare, 20 px). `null` is a custom endpoint. */
export function VendorIcon({ preset, size = 20, tile = false }: { preset: string | null; size?: number; tile?: boolean }) {
  const vendor = vendorOf(preset)
  const inner = tile ? size - 8 : size
  const mark = vendor ? <Mark id={vendor} src={VENDOR_ICON[vendor]} size={inner} /> : <NoMark preset={preset} size={inner} />
  return tile ? <Tile size={size}>{mark}</Tile> : mark
}
