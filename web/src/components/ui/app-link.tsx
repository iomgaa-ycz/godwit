import { Link } from '@tanstack/react-router'
import { forwardRef, type AnchorHTMLAttributes, type ReactNode } from 'react'
import type { AppLink } from '../../lib/links'

/** A link is the current page only when it opens this very page, not one above it: the way back in a breadcrumb is not where one is. */
const THIS_PAGE = { exact: true }

/**
 * Router link for an `AppLink` from src/lib/links.ts (linkTo, projectLink,
 * accountLink, callLink, callsLink). The link already carries the current
 * window (`range`, `from`, `to`), so every page counts over the same span.
 * `state` is router history state that the target page may read.
 * `resetScroll={false}` keeps the page where it is scrolled, for a link that
 * only opens something over it.
 */
export const AppLinkTo = forwardRef<HTMLAnchorElement, { link: AppLink; children: ReactNode; state?: Record<string, unknown>; resetScroll?: boolean } & Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'>>(
  function AppLinkTo({ link, children, state, resetScroll, ...rest }, ref) {
    // AppLink.to is a route path string built at runtime; the router checks it when it navigates.
    // `state` rides in the history entry (not the URL), e.g. where a call link came from.
    const props = { to: link.to, params: link.params, search: link.search, activeOptions: THIS_PAGE, ...(link.hash ? { hash: link.hash } : {}), ...(state ? { state } : {}), ...(resetScroll === false ? { resetScroll } : {}) } as unknown as Parameters<typeof Link>[0]
    return (
      <Link ref={ref} {...props} {...(rest as object)}>
        {children}
      </Link>
    )
  },
)
