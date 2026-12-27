import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Peek } from './peek'

/** Term keys (definitions in i18n `term.<key>`). The two verbs: `saved` counts calls, `absorbed` counts attempts. */
export type TermKey = 'absorbed' | 'saved' | 'unsaved' | 'queued' | 'switched' | 'usage' | 'noProject' | 'resting' | 'inFlight'

/**
 * A term never breaks inside a word, at a hyphen or at "·" ("In-flight call·hours",
 * "在途调用·小时"): each space-separated word is one nowrap run, so a long English
 * label can still wrap between words instead of pushing a narrow table wide.
 */
function unbroken(node: ReactNode): ReactNode {
  if (typeof node !== 'string') return node
  const words = node.split(/( +)/)
  return words.map((w, i) => (w.trim() ? (
    <span key={i} className="term__word">
      {w}
    </span>
  ) : (
    w
  )))
}

/**
 * A domain word with its definition behind it: hover or focus shows it, a press
 * keeps it (dotted underline, always visible, unlike NumLink). Use each key once
 * per view, in a table header or legend, never per row. Pass children to show
 * different text than the term's own name.
 */
export function Term({ k, children }: { k: TermKey; children?: ReactNode }) {
  const { t } = useTranslation()
  return (
    <Peek
      content={
        <span className="term-tip">
          <span className="term-tip__name">{t(`term.${k}.name`)}</span>
          {t(`term.${k}.def`)}
        </span>
      }
    >
      <button type="button" className="peek term">
        <span className="term__line">{unbroken(children ?? t(`term.${k}.name`))}</span>
      </button>
    </Peek>
  )
}
