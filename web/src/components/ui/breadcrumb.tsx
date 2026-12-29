import { Fragment, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { AppLink } from '../../lib/links'
import { AppLinkTo } from './app-link'

export interface Crumb {
  label: ReactNode
  link?: AppLink
  mono?: boolean
}

export function Breadcrumb({ items }: { items: Crumb[] }) {
  const { t } = useTranslation()
  return (
    <nav className="crumbs" aria-label={t('common.back')}>
      {items.map((c, i) => {
        const last = i === items.length - 1
        const cls = c.mono ? 'crumbs__item mono' : 'crumbs__item'
        return (
          <Fragment key={i}>
            {i > 0 ? (
              <span className="crumbs__sep" aria-hidden="true">
                /
              </span>
            ) : null}
            {c.link && !last ? (
              <AppLinkTo link={c.link} className={`${cls} crumbs__link`}>
                {c.label}
              </AppLinkTo>
            ) : (
              <span className={cls} aria-current={last ? 'page' : undefined}>
                {c.label}
              </span>
            )}
          </Fragment>
        )
      })}
    </nav>
  )
}
