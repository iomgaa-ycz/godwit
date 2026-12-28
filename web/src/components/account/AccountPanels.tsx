import { useRouterState } from '@tanstack/react-router'
import { useEffect, useId, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { useStore } from '../../lib/store'
import { useHasPermission } from '../../runtime'
import { accountStore, closeAccountPanel, type AccountPanel } from '../shell/accountHost'
import { Button } from '../ui/button'
import { Dialog } from '../ui/dialog'
import { BrowserOnly } from './BrowserOnly'
import { PasswordFields, usePasswordChange } from './PasswordFields'
import { TokenSheet } from './TokenSheet'
import './account.css'

const openerOf = (panel: AccountPanel) => () => (panel.opener?.isConnected ? panel.opener : null)

function PasswordDialog({ panel }: { panel: AccountPanel }) {
  const { t } = useTranslation()
  const form = usePasswordChange()
  const id = useId()
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !form.state.pending) closeAccountPanel()
      }}
      returnFocus={openerOf(panel) as () => HTMLElement | null}
      width={420}
      title={t('password.title')}
      description={<BrowserOnly>{t('password.browserOnly')}</BrowserOnly>}
      actions={
        <>
          <Button variant="secondary" size="md" disabled={form.state.pending} onClick={closeAccountPanel}>
            {t('password.cancel')}
          </Button>
          <Button type="submit" form={id} variant="primary" size="md" disabled={!form.ready} aria-busy={form.state.pending}>
            {t('password.submit')}
          </Button>
        </>
      }
    >
      <form id={id} className="acct-form" onSubmit={form.submit}>
        <PasswordFields form={form} currentLabel={t('password.current')} size="md" autoFocus />
      </form>
    </Dialog>
  )
}

/**
 * The panels of the identity menu, held by the shell so they outlive the menu.
 * They close when the page changes, the permission goes or the session ends;
 * whatever was typed or shown in them goes with them.
 */
export function AccountPanels() {
  const panel = useStore(accountStore)
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const shownOn = useRef(pathname)
  const canChangePassword = useHasPermission('auth.change_own_password')
  const canManageTokens = useHasPermission('auth.manage_own_tokens')
  const allowed = panel === null || (panel.kind === 'password' ? canChangePassword : canManageTokens)

  useEffect(() => {
    if (shownOn.current === pathname) return
    shownOn.current = pathname
    closeAccountPanel()
  }, [pathname])
  useEffect(() => {
    if (!allowed) closeAccountPanel()
  }, [allowed])
  useEffect(() => closeAccountPanel, [])

  if (panel === null || !allowed) return null
  return panel.kind === 'password' ? <PasswordDialog panel={panel} /> : <TokenSheet onClose={closeAccountPanel} returnFocus={openerOf(panel)} />
}
