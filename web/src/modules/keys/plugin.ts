import type { Context } from '@deepseek-ai/cordis'
import { KeyRound } from 'lucide-react'
import { KEYS_GATE, registerSlot, whenCapability } from '../../runtime'

export function keysModule(ctx: Context): void {
  whenCapability(ctx, { name: 'keys:nav', role: 'admin', ...KEYS_GATE }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'keys',
      group: 'usage',
      order: 44,
      to: '/keys',
      labelKey: 'nav.keys',
      icon: KeyRound,
      prefetchKey: 'keys',
      match: (path) => path === '/keys' || path.startsWith('/keys/'),
    })
  })
}
