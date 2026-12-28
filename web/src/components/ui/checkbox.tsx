import { Check } from 'lucide-react'
import type { ReactNode } from 'react'

/** A native checkbox in the console's look: the box, its words, and at the row's end what the choice stands for (`aside`). */
export function Checkbox({ checked, onChange, disabled, aside, children }: { checked: boolean; onChange: (checked: boolean) => void; disabled?: boolean; aside?: ReactNode; children: ReactNode }) {
  return (
    <label className="check">
      <span className="check__box">
        <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
        <Check size={13} strokeWidth={2.75} aria-hidden="true" />
      </span>
      <span className="check__label">{children}</span>
      {aside ? <span className="check__aside">{aside}</span> : null}
    </label>
  )
}
