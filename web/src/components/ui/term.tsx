import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Peek } from './peek'

export type TermKey = 'absorbed' | 'saved' | 'unsaved' | 'queued' | 'switched' | 'usage' | 'noProject' | 'resting' | 'inFlight'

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
