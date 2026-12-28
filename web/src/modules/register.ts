import type { Context } from '@deepseek-ai/cordis'
import { accountsModule } from './accounts/plugin'
import { callsModule } from './calls/plugin'
import { overviewModule } from './overview/plugin'
import { projectsModule } from './projects/plugin'
import { settingsModule } from './settings/plugin'

export function registerConsoleModules(ctx: Context): void {
  overviewModule(ctx)
  callsModule(ctx)
  accountsModule(ctx)
  projectsModule(ctx)
  settingsModule(ctx)
}
