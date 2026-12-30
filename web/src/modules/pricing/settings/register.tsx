import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { PricingSection } from './Section'

export function registerPricingSettings(ctx: Context): void {
  registerSlot(ctx, 'settings:sections', { id: 'settings-pricing', section: 'pricing', order: 50, labelKey: 'pricing:section', render: () => <PricingSection /> })
}
