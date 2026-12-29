import type { Context } from '@deepseek-ai/cordis'
import { FolderKanban } from 'lucide-react'
import { registerSlot, whenCapability } from '../../runtime'

export function projectsModule(ctx: Context): void {
  whenCapability(ctx, { name: 'projects:nav', role: 'admin', feature: 'ledger', permission: 'projects.read_all' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'projects',
      group: 'usage',
      order: 40,
      to: '/projects',
      labelKey: 'nav.projects',
      icon: FolderKanban,
      prefetchKey: 'projects',
      match: (path) => path === '/projects' || path.startsWith('/projects/'),
    })
  })
}
