import type { ReactNode } from 'react'
import type { AppLink } from '../../lib/links'
import { AppLinkTo } from './app-link'
import { Tooltip } from './tooltip'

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
