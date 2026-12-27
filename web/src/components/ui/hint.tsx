import type { ReactNode } from 'react'
import { Peek } from './peek'

/**
 * A word with one plain sentence behind it ("首字前断流" → "上游还没回出第一个字
 * 就断开了连接"): hover or focus shows it, a press keeps it. The dotted underline
 * of `Term`, for words that are not glossary terms: failure categories, "保活".
 */
export function Hint({ text, children }: { text: ReactNode; children: ReactNode }) {
  return (
    <Peek content={<span className="term-tip">{text}</span>}>
      <button type="button" className="peek term">
        <span className="term__line">{children}</span>
      </button>
    </Peek>
  )
}
