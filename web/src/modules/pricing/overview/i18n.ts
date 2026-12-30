import { definePageMessages } from '../../../i18n/pages'

const zh = {
  blocked: '其中花在挡下的失败上',
  models_one: '<n>{{n}} 个模型</n>没有价格',
  models_other: '<n>{{n}} 个模型</n>没有价格',
  sub: '<m />：补上价格后，新的调用才算得出花费',
  subMore: '<m />等：补上价格后，新的调用才算得出花费',
  fix: '补价格',
  unread: '价格表没读到',
}

const en: typeof zh = {
  blocked: 'Of which, on failures caught',
  models_one: '<n>{{n}} model</n> has no price',
  models_other: '<n>{{n}} models</n> have no price',
  sub: '<m />: new calls have a spend once the price is added',
  subMore: '<m /> and more: new calls have a spend once the prices are added',
  fix: 'Add prices',
  unread: 'The price table could not be read',
}

export const NS_PRICING_OVERVIEW = definePageMessages('pricing-overview', zh, en)
