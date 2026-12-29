import type { Context } from '@deepseek-ai/cordis'
import { FolderKanban, KeyRound, LayoutDashboard, ListTree } from 'lucide-react'
import { MY_CALLS_GATE, MY_KEYS_GATE, MY_PROJECTS_GATE, registerSlot, whenCapability } from '../../runtime'

/** The four entries of a member: the whole of their navigation, and nobody else's. */
export function myModule(ctx: Context): void {
  whenCapability(ctx, { name: 'my:nav', role: 'member' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'my',
      group: 'member',
      order: 10,
      to: '/my',
      labelKey: 'nav.my',
      icon: LayoutDashboard,
      prefetchKey: 'myHome',
      match: (path) => path === '/my' || path === '/my/',
    })
  })
  whenCapability(ctx, { name: 'my:keys-nav', role: 'member', ...MY_KEYS_GATE }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'myKeys',
      group: 'member',
      order: 20,
      to: '/my/keys',
      labelKey: 'nav.myKeys',
      icon: KeyRound,
      prefetchKey: 'myKeys',
      match: (path) => path === '/my/keys' || path.startsWith('/my/keys/'),
    })
  })
  whenCapability(ctx, { name: 'my:projects-nav', role: 'member', ...MY_PROJECTS_GATE }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'myProjects',
      group: 'member',
      order: 30,
      to: '/my/projects',
      labelKey: 'nav.myProjects',
      icon: FolderKanban,
      prefetchKey: 'myProjects',
      match: (path) => path === '/my/projects' || path.startsWith('/my/projects/'),
    })
  })
  whenCapability(ctx, { name: 'my:calls-nav', role: 'member', ...MY_CALLS_GATE }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'myCalls',
      group: 'member',
      order: 40,
      to: '/my/calls',
      labelKey: 'nav.myCalls',
      icon: ListTree,
      prefetchKey: 'myCalls',
      match: (path) => path === '/my/calls' || path.startsWith('/my/calls/'),
    })
  })
}
