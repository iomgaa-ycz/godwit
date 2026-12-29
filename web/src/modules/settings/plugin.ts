import type { Context } from '@deepseek-ai/cordis'
import { Settings } from 'lucide-react'
import { createElement } from 'react'
import { GatewaySection } from '../../pages/settings/Gateway'
import { KeysSection } from '../../pages/settings/Keys'
import { PluginsSection } from '../../pages/settings/Plugins'
import { PoliciesSection } from '../../pages/settings/Policies'
import { registerSlot, whenCapability } from '../../runtime'

export function settingsModule(ctx: Context): void {
  whenCapability(ctx, { name: 'settings:nav', role: 'admin', permission: 'gateway.read' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'settings',
      group: 'footer',
      order: 50,
      to: '/settings',
      labelKey: 'nav.settings',
      icon: Settings,
      prefetchKey: 'settings',
      match: (path) => path === '/settings' || path.startsWith('/settings/'),
    })

    registerSlot(sub, 'settings:sections', {
      id: 'settings-policies',
      section: 'policies',
      order: 10,
      labelKey: 'nav.policies',
      render: () => createElement(PoliciesSection),
    })
    registerSlot(sub, 'settings:sections', {
      id: 'settings-keys',
      section: 'keys',
      order: 20,
      labelKey: 'nav.keys',
      render: () => createElement(KeysSection),
    })
    registerSlot(sub, 'settings:sections', {
      id: 'settings-plugins',
      section: 'plugins',
      order: 30,
      labelKey: 'nav.plugins',
      render: ({ slot }) => createElement(PluginsSection, { slot }),
    })
    registerSlot(sub, 'settings:sections', {
      id: 'settings-gateway',
      section: 'gateway',
      order: 40,
      labelKey: 'nav.gateway',
      render: () => createElement(GatewaySection),
    })
  })
}
