import type { Context } from '@deepseek-ai/cordis'
import { Server } from 'lucide-react'
import { createElement } from 'react'
import { AddAccountAction } from '../../pages/accounts/bits'
import { registerSlot, whenCapability } from '../../runtime'

export function accountsModule(ctx: Context): void {
  whenCapability(ctx, { name: 'accounts:nav', role: 'admin', permission: 'accounts.read_all' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'accounts',
      group: 'supply',
      order: 30,
      to: '/accounts',
      labelKey: 'nav.accounts',
      icon: Server,
      prefetchKey: 'accounts',
      match: (path) => path === '/accounts' || path.startsWith('/accounts/'),
    })
  })

  whenCapability(ctx, { name: 'accounts:actions', permission: 'accounts.manage' }, (sub) => {
    registerSlot(sub, 'page:actions', {
      id: 'accounts-add',
      page: 'accounts',
      order: 10,
      render: () => createElement(AddAccountAction),
    })
  })
}
