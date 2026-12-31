import type { Context } from '@deepseek-ai/cordis'
import { accountsModule } from './accounts/plugin'
import { budgetsModule } from './budgets/plugin'
import { callsModule } from './calls/plugin'
import { keysModule } from './keys/plugin'
import { myModule } from './my/plugin'
import { overviewModule } from './overview/plugin'
import { pricingModule } from './pricing/plugin'
import { projectsModule } from './projects/plugin'
import { settingsModule } from './settings/plugin'
import { teamModule } from './team/plugin'

export function registerConsoleModules(ctx: Context): void {
  overviewModule(ctx)
  callsModule(ctx)
  accountsModule(ctx)
  projectsModule(ctx)
  teamModule(ctx)
  keysModule(ctx)
  settingsModule(ctx)
  myModule(ctx)
  pricingModule(ctx)
  budgetsModule(ctx)
}
