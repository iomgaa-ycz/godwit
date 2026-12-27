import * as TG from '@radix-ui/react-toggle-group'
import type { ReactNode } from 'react'

export interface SegmentedOption<T extends string> {
  value: T
  label: ReactNode
}

/** Geist Switch (small): single-choice segmented control on Radix ToggleGroup. Always keeps one value selected. */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  label,
}: {
  value: T
  onChange: (v: T) => void
  options: SegmentedOption<T>[]
  label: string
}) {
  return (
    <TG.Root
      type="single"
      className="seg"
      value={value}
      aria-label={label}
      onValueChange={(v) => {
        if (v) onChange(v as T)
      }}
    >
      {options.map((o) => (
        <TG.Item key={o.value} value={o.value} className="seg__item">
          {o.label}
        </TG.Item>
      ))}
    </TG.Root>
  )
}
