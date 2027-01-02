import { useSearch } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useCanonicalWindow } from '../../components/blocks/useCanonical'
import { PageHeader } from '../../components/ui/page'
import { PeriodSwitch } from '../../components/ui/period'
import { snapshotNow } from '../../data'
import { requestWindow, type WindowKeys } from '../../data/views/window'
import { SlotOutlet, useSlotItems } from '../../runtime'
import { NS } from './i18n'
import './home.css'

export default function HomePage() {
  const { t } = useTranslation(NS)
  const search = useSearch({ from: '/' })
  useCanonicalWindow(search)
  const windowPlan = requestWindow(search as WindowKeys, snapshotNow())
  const windowSearch = search as Record<string, string | number | boolean>
  const leftItems = useSlotItems('overview:left')
  const rightItems = useSlotItems('overview:right')

  return (
    <div className="page ov-page">
      <PageHeader title={t('nav.overview')} actions={<PeriodSwitch />} />

      {!windowPlan.ok ? (
        <p className="ov-notice">{t('badWindow')}</p>
      ) : (
        <SlotOutlet name="overview:hero" props={{ windowSearch }} />
      )}

      <SlotOutlet name="overview:pulse" props={{ windowSearch }} />

      {leftItems.length > 0 || rightItems.length > 0 ? (
        <div className={leftItems.length > 0 && rightItems.length > 0 ? 'ov-lower' : 'ov-lower is-single'}>
          {leftItems.length > 0 ? (
            <section className="ov-lower__left" aria-label={t('lowerTabs')}>
              <SlotOutlet name="overview:left" props={{ windowSearch }} />
            </section>
          ) : null}
          {rightItems.length > 0 ? (
            <div className="ov-lower__right">
              <SlotOutlet name="overview:right" props={{ windowSearch }} />
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}
