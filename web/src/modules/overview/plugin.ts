import type { Context } from '@deepseek-ai/cordis'
import { LayoutDashboard } from 'lucide-react'
import { createElement } from 'react'
import { useAccountsAttention, useRefusedAttention } from '../../pages/home/attention'
import { OverviewAttentionSlot, OverviewHeroSlot, OverviewPulseSlot, OverviewRecentEventsSlot, OverviewRecentProjectsSlot } from '../../pages/home/slots'
import { registerSlot, whenCapability } from '../../runtime'

export function overviewModule(ctx: Context): void {
  whenCapability(ctx, { name: 'overview:nav', role: 'admin', permission: 'gateway.read' }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'overview',
      group: 'runtime',
      order: 10,
      to: '/',
      labelKey: 'nav.overview',
      icon: LayoutDashboard,
      prefetchKey: 'overview',
      match: (path) => path === '/' || path === '',
    })
  })

  whenCapability(ctx, { name: 'overview:hero', feature: 'ledger', permission: 'calls.read_all' }, (sub) => {
    registerSlot(sub, 'overview:hero', {
      id: 'overview-hero',
      order: 10,
      render: (props) => createElement(OverviewHeroSlot, props),
    })
  })

  whenCapability(ctx, { name: 'overview:pulse', permission: 'gateway.read' }, (sub) => {
    registerSlot(sub, 'overview:pulse', {
      id: 'overview-pulse',
      order: 10,
      render: () => createElement(OverviewPulseSlot),
    })
  })

  whenCapability(ctx, { name: 'overview:attention', permission: 'gateway.read' }, (sub) => {
    registerSlot(sub, 'overview:attention', { id: 'accounts', order: 10, useReport: useAccountsAttention })
    registerSlot(sub, 'overview:attention', { id: 'refused', order: 20, useReport: useRefusedAttention })
    registerSlot(sub, 'overview:left', {
      id: 'overview-attention',
      order: 10,
      render: (props) => createElement(OverviewAttentionSlot, props),
    })
  })

  whenCapability(ctx, { name: 'overview:recent-projects', feature: 'ledger', permission: ['projects.read_all', 'calls.read_all'] }, (sub) => {
    registerSlot(sub, 'overview:right', {
      id: 'overview-recent-projects',
      order: 10,
      render: (props) => createElement(OverviewRecentProjectsSlot, props),
    })
  })

  whenCapability(ctx, { name: 'overview:recent-events', feature: 'events', permission: 'accounts.read_all' }, (sub) => {
    registerSlot(sub, 'overview:right', {
      id: 'overview-recent-events',
      order: 20,
      render: (props) => createElement(OverviewRecentEventsSlot, props),
    })
  })
}
