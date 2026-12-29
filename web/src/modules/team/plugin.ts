import type { Context } from '@deepseek-ai/cordis'
import { UsersRound } from 'lucide-react'
import { registerSlot, TEAM_GATE, whenCapability } from '../../runtime'

export function teamModule(ctx: Context): void {
  whenCapability(ctx, { name: 'team:nav', role: 'admin', ...TEAM_GATE }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'team',
      group: 'usage',
      order: 42,
      to: '/team',
      labelKey: 'nav.team',
      icon: UsersRound,
      prefetchKey: 'team',
      match: (path) => path === '/team' || path.startsWith('/team/'),
    })
  })
}
