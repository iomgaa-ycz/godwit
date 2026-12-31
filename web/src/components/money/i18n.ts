import { definePageMessages } from '../../i18n/pages'

const zh = {
  atLeast: '<q>至少</q> {{amount}}',
  lessThan: '<q>少于</q> {{amount}}',
  admin: '金额为估算',
  plan: '套餐账号按官方 API 价折算，不是套餐实付',
  member: '按官方价估算，不是账单',
  rate: '按 1 {{from}} = {{rate}} {{to}} 折算，汇率更新于 {{date}}',
  rateUndated: '按 1 {{from}} = {{rate}} {{to}} 折算',
  fixed: '按配置的固定汇率折算',
  stale: '汇率可能已过时',
  ecb: '<a>由欧洲央行欧元参考汇率换算</a>为美元基准',
}

const en: typeof zh = {
  atLeast: '<q>At least</q> {{amount}}',
  lessThan: '<q>Less than</q> {{amount}}',
  admin: 'Amounts are estimates',
  plan: 'Plan accounts are valued at official API prices, not at what the plan costs',
  member: 'Estimated at official prices, not a bill',
  rate: 'Converted at 1 {{from}} = {{rate}} {{to}}, rate updated {{date}}',
  rateUndated: 'Converted at 1 {{from}} = {{rate}} {{to}}',
  fixed: 'Converted at the fixed rate in the config',
  stale: 'The rate may be out of date',
  ecb: '<a>Derived from European Central Bank euro reference rates</a>, converted to USD base',
}

export const NS_MONEY = definePageMessages('money', zh, en)
