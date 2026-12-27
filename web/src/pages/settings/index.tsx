import { useSearch } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { AppLinkTo } from '../../components/ui/app-link'
import { PageHeader } from '../../components/ui/page'
import { Tooltip } from '../../components/ui/tooltip'
import { settingsLink, type SettingsSection } from '../../lib/links'
import { useStatus } from '../../data'
import { reloadProblem } from '../../data/views/reload'
import { GatewaySection } from './Gateway'
import { NS } from './i18n'
import { KeysSection } from './Keys'
import { PluginsSection } from './Plugins'
import { PoliciesSection } from './Policies'
import './settings.css'

const SECTIONS: SettingsSection[] = ['policies', 'keys', 'plugins', 'gateway']

/**
 * `/settings?section=policies|keys|plugins|gateway` 设置: how the gateway is
 * configured. Four sections on the left, one on the right at a time. Read-only;
 * the one action is the gateway's "重新加载配置". Each block of a section reads
 * and fails on its own.
 */
export default function SettingsPage() {
  const { t } = useTranslation(NS)
  const { section = 'policies', slot } = useSearch({ from: '/settings' })
  const status = useStatus()
  const reloadBad = reloadProblem(status.data?.last_reload)
  return (
    <div className="page set">
      <PageHeader title={t('title')} />
      <div className="set-layout">
        <nav className="set-nav" aria-label={t('navLabel')}>
          <ul className="set-nav__list">
            {SECTIONS.map((k) => (
              <li key={k}>
                <AppLinkTo link={settingsLink(k)} className={k === section ? 'set-nav__item is-active' : 'set-nav__item'} aria-current={k === section ? 'page' : undefined}>
                  {t(`nav.${k}`)}
                  {k === 'gateway' && reloadBad ? (
                    <Tooltip content={t('reloadProblem')}>
                      <span className="set-nav__dot" role="img" aria-label={t('reloadProblem')} />
                    </Tooltip>
                  ) : null}
                </AppLinkTo>
              </li>
            ))}
          </ul>
        </nav>
        <div className="set-main">{section === 'keys' ? <KeysSection /> : section === 'plugins' ? <PluginsSection slot={slot} /> : section === 'gateway' ? <GatewaySection /> : <PoliciesSection />}</div>
      </div>
    </div>
  )
}
