import type { ReactNode } from 'react'
import { CopyButton } from '../ui/copy-button'

/** Config text whose words go to the next line whole: a model name never parts at its hyphen unless it is wider than the line. */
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

/**
 * A rule under its name, written as a sentence with its config beside it (
 * 规矩, Cloudflare AI Gateway settings): "最多同时 8 个调用" next to
 * `max_concurrency: 8`. The snippet is Mono 12 px in a well, to copy; on
 * smaller screens it drops under the sentence. A `muted` rule is one the
 * configuration left out: the default in gray, no snippet.
 */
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

/** The list of rules, with one footer line ("在 config.yaml 里改"). */
export function RuleLines({ children, footer }: { children: ReactNode; footer?: ReactNode }) {
  return (
    <div className="rules">
      <ul className="rules__list">{children}</ul>
      {footer ? <p className="rules__foot">{footer}</p> : null}
    </div>
  )
}
