import type { ReactNode } from 'react'
import type { AppLink } from '../../lib/links'
import { AppLinkTo } from './app-link'
import { Tooltip } from './tooltip'

/**
 * A count that opens the calls behind it. It keeps its ink: pass
 * `emph` inside a sentence (L1 500), leave it off in a table cell, where the
 * cell sets L1, L2 or red. Underline only on hover and keyboard focus; after
 * 400 ms the tooltip says what it counts, over which window, and where the
 * click goes ("swe-eval 过去 24 小时没救回来的调用 · 打开这 47 个调用").
 *
 * <NumLink to={callsLink({ project, result: 'unsaved' })} tip={…} emph>{fmtInt(47, lang)}</NumLink>
 *
 * `children` is optional so it can fill a <Trans> slot, where the sentence
 * supplies the figure: components={{ n: <NumLink to={…} emph /> }}.
 */
export function NumLink({ to, tip, emph, className, children }: { to: AppLink; tip?: ReactNode; emph?: boolean; className?: string; children?: ReactNode }) {
  const cls = ['num-link', emph ? 'emph' : '', className ?? ''].filter(Boolean).join(' ')
  const link = (
    <AppLinkTo link={to} className={cls}>
      {children}
    </AppLinkTo>
  )
  return tip ? (
    <Tooltip content={tip} delay={400}>
      {link}
    </Tooltip>
  ) : (
    link
  )
}
