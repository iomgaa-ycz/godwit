import type { ReactNode } from 'react'
import { CopyButton } from '../ui/copy-button'

const words = (text: string): ReactNode[] =>
  text.split(/(\s+)/).map((w, i) =>
    w.trim() ? (
      <span key={i} className="rule__word">
        {w}
      </span>
    ) : (
      w
    ),
  )

export function RuleLine({ name, children, snippet, muted = false }: { name: ReactNode; children: ReactNode; snippet?: string; muted?: boolean }) {
  return (
    <li className={muted ? 'rule rule--default' : 'rule'}>
      <div className="rule__name">{name}</div>
      <div className="rule__text">{children}</div>
      {snippet ? (
        <div className="rule__config">
          <pre className="rule__code mono">{words(snippet)}</pre>
          <CopyButton text={snippet} />
        </div>
      ) : null}
    </li>
  )
}

export function RuleLines({ children, footer }: { children: ReactNode; footer?: ReactNode }) {
  return (
    <div className="rules">
      <ul className="rules__list">{children}</ul>
      {footer ? <p className="rules__foot">{footer}</p> : null}
    </div>
  )
}
