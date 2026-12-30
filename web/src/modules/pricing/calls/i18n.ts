import { definePageMessages } from '../../../i18n/pages'

const zh = {
  total: '合计',
  failed: '失败尝试的花费',
  blocked: '挡下的失败的花费',
  status: '计价',
  statusOf: { priced: '有价格', unpriced: '有尝试没有价格', no_usage: '没有用量', exempt: '不计费', none: '没有可用记录' },
  version: '价格版本',
  source: '价格来源',
}

const en: typeof zh = {
  total: 'Total',
  failed: 'Spend on failed attempts',
  blocked: 'Spend on failures caught',
  status: 'Pricing',
  statusOf: { priced: 'Priced', unpriced: 'Some attempts have no price', no_usage: 'No usage', exempt: 'Not billed', none: 'No usable record' },
  version: 'Price version',
  source: 'Price source',
}

export const NS_PRICING_CALLS = definePageMessages('pricing-calls', zh, en)
