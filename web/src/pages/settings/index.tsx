import type { ReactNode } from 'react'
import { useSearch } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { AppLinkTo } from '../../components/ui/app-link'
import { PageHeader } from '../../components/ui/page'
import { Tooltip } from '../../components/ui/tooltip'
import { settingsLink } from '../../lib/links'
import { useStatus } from '../../data'
import { reloadProblem } from '../../data/views/reload'
import { SlotErrorBoundary, useHasPermission, useSlotItems } from '../../runtime'
import { NS } from './i18n'
import './settings.css'

/**
 * `/settings?section=policies|keys|plugins|gateway` 设置: how the gateway is
 * configured. Sections are supplied by the settings Cordis module via the
 * `settings:sections` slot, each isolated inside its own SlotErrorBoundary.
 */
function SettingsSectionView({ item, slot }: { item: { render: (props: { slot?: string }) => ReactNode }; slot?: string }) {
  return <>{item.render({ slot })}</>
}

export default function SettingsPage() {
  const { t } = useTranslation(NS)
  const canRead = useHasPermission('gateway.read')
  const { section = 'policies', slot } = useSearch({ from: '/settings' })
  const status = useStatus({ enabled: canRead })
  const sections = useSlotItems('settings:sections')
  const reloadBad = reloadProblem(status.data?.last_reload)
  const active = sections.find((s) => s.section === section) ?? sections[0]

  if (!canRead) {
    return (
      <div className="page set">
        <PageHeader title={t('title')} />
        <EmptyLine framed>{t('noPermission')}</EmptyLine>
      </div>
    )
  }

  return (
    <div className="page set">
      <PageHeader title={t('title')} />
      <div className="set-layout">
        <nav className="set-nav" aria-label={t('navLabel')}>
          <ul className="set-nav__list">
            {sections.map((item) => (
              <li key={item.id}>
                <AppLinkTo
                  link={settingsLink(item.section)}
                  className={active?.section === item.section ? 'set-nav__item is-active' : 'set-nav__item'}
                  aria-current={active?.section === item.section ? 'page' : undefined}
                >
                  {t(item.labelKey)}
                  {item.section === 'gateway' && reloadBad ? (
                    <Tooltip content={t('reloadProblem')}>
                      <span className="set-nav__dot" role="img" aria-label={t('reloadProblem')} />
                    </Tooltip>
                  ) : null}
                </AppLinkTo>
              </li>
            ))}
          </ul>
        </nav>
        <div className="set-main">
          {active ? (
            <SlotErrorBoundary resetKey={`${active.id}:${slot ?? ''}`}>
              <SettingsSectionView item={active} slot={slot} />
            </SlotErrorBoundary>
          ) : null}
        </div>
      </div>
    </div>
  )
}
