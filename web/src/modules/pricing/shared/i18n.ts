import { definePageMessages } from '../../../i18n/pages'

const zh = {
  section: '价格',
  spend: '花费',
  listSpend: '参考花费',
  atLeast: '<q>至少</q> {{amount}}',
  lessThan: '<q>少于</q> {{amount}}',
  unpriced: '没有价格',
  noRecord: '没有可用记录',
  cacheHit: '缓存命中，不计费',
  directKey: '自带 key，不计费',
  noUsage: '没有用量',
  gap: {
    unpriced_calls_one: '{{n}} 个调用没有价格',
    unpriced_calls_other: '{{n}} 个调用没有价格',
    list_unpriced_calls_one: '{{n}} 个调用没有参考价',
    list_unpriced_calls_other: '{{n}} 个调用没有参考价',
    cost_missing_calls_one: '{{n}} 个调用没有可用记录，不在合计内',
    cost_missing_calls_other: '{{n}} 个调用没有可用记录，不在合计内',
  },
  source: {
    account_model: '该账号对此模型的配置价',
    account_default: '该账号的统一配置价',
    model_default: '此模型的配置价',
    catalog: '官方目录价',
    highest_known: '其他账号对此模型的最高配置价',
  },
  note: {
    admin: '金额为估算',
    plan: '套餐账号按官方 API 价折算，不是套餐实付',
    member: '按官方价估算，不是账单',
    rate: '按 1 {{from}} = {{rate}} {{to}} 折算，汇率更新于 {{date}}',
    rateUndated: '按 1 {{from}} = {{rate}} {{to}} 折算',
    fixed: '按配置的固定汇率折算',
    stale: '汇率可能已过时',
    ecb: '<a>由欧洲央行欧元参考汇率换算</a>为美元基准',
  },
}

const en: typeof zh = {
  section: 'Pricing',
  spend: 'Spend',
  listSpend: 'List-price spend',
  atLeast: '<q>At least</q> {{amount}}',
  lessThan: '<q>Less than</q> {{amount}}',
  unpriced: 'No price',
  noRecord: 'No usable record',
  cacheHit: 'Cache hit, not billed',
  directKey: 'Own key, not billed',
  noUsage: 'No usage',
  gap: {
    unpriced_calls_one: '{{n}} call has no price',
    unpriced_calls_other: '{{n}} calls have no price',
    list_unpriced_calls_one: '{{n}} call has no list price',
    list_unpriced_calls_other: '{{n}} calls have no list price',
    cost_missing_calls_one: '{{n}} call has no usable record and is not in the total',
    cost_missing_calls_other: '{{n}} calls have no usable record and are not in the total',
  },
  source: {
    account_model: 'Configured for this model on this account',
    account_default: 'Configured for every model on this account',
    model_default: 'Configured for this model',
    catalog: 'Official list price',
    highest_known: 'Highest configured price for this model on other accounts',
  },
  note: {
    admin: 'Amounts are estimates',
    plan: 'Plan accounts are valued at official API prices, not at what the plan costs',
    member: 'Estimated at official prices, not a bill',
    rate: 'Converted at 1 {{from}} = {{rate}} {{to}}, rate updated {{date}}',
    rateUndated: 'Converted at 1 {{from}} = {{rate}} {{to}}',
    fixed: 'Converted at the fixed rate in the config',
    stale: 'The rate may be out of date',
    ecb: '<a>Derived from European Central Bank euro reference rates</a>, converted to USD base',
  },
}

export const NS_PRICING = definePageMessages('pricing', zh, en)
