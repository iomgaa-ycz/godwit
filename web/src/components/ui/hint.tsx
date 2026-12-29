import type { ReactNode } from 'react'
import { Peek } from './peek'

export function Hint({ text, children }: { text: ReactNode; children: ReactNode }) {
  return (
    <Peek content={<span className="term-tip">{text}</span>}>
      <button type="button" className="peek term">
        <span className="term__line">{children}</span>
      </button>
    </Peek>
  )
}
