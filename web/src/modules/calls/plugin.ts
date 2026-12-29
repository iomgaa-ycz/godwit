import type { Context } from '@deepseek-ai/cordis'
import { ListTree } from 'lucide-react'
import { createElement } from 'react'
import { RescueDrawerHost } from '../../components/blocks/RescueDrawer'
import { registerSlot, whenCapability } from '../../runtime'

export function callsModule(ctx: Context): void {
  whenCapability(ctx, { name: 'calls:nav', role: 'admin', feature: 'ledger', permission: 'calls.read_all' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'calls',
      group: 'runtime',
      order: 20,
      to: '/calls',
      labelKey: 'nav.calls',
      icon: ListTree,
      prefetchKey: 'calls',
      match: (path) => path === '/calls' || path.startsWith('/calls/'),
    })
    registerSlot(sub, 'drawers', {
      id: 'calls-rescue-drawer',
      order: 20,
      render: () => createElement(RescueDrawerHost),
    })
  })
}
