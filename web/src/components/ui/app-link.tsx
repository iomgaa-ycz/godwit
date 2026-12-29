import { Link } from '@tanstack/react-router'
import { forwardRef, type AnchorHTMLAttributes, type ReactNode } from 'react'
import type { AppLink } from '../../lib/links'

const THIS_PAGE = { exact: true }

export const AppLinkTo = forwardRef<HTMLAnchorElement, { link: AppLink; children: ReactNode; state?: Record<string, unknown>; resetScroll?: boolean } & Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'>>(
  function AppLinkTo({ link, children, state, resetScroll, ...rest }, ref) {
    const props = { to: link.to, params: link.params, search: link.search, activeOptions: THIS_PAGE, ...(link.hash ? { hash: link.hash } : {}), ...(state ? { state } : {}), ...(resetScroll === false ? { resetScroll } : {}) } as unknown as Parameters<typeof Link>[0]
    return (
      <Link ref={ref} {...props} {...(rest as object)}>
        {children}
      </Link>
    )
  },
)
