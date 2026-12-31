import { definePageMessages } from '../../../i18n/pages'

const zh = {
  none: '没有设额度',
  broken_one: '{{n}} 条不能计量',
  broken_other: '{{n}} 条不能计量',
  full_one: '{{n}} 条已满',
  full_other: '{{n}} 条已满',
  near_one: '{{n}} 条快满了',
  near_other: '{{n}} 条快满了',
  more_one: '还有 {{n}} 条',
  more_other: '还有 {{n}} 条',
  less: '收起',
}

const en: typeof zh = {
  none: 'No budget set',
  broken_one: '{{n}} cannot count',
  broken_other: '{{n}} cannot count',
  full_one: '{{n}} used up',
  full_other: '{{n}} used up',
  near_one: '{{n}} nearly used up',
  near_other: '{{n}} nearly used up',
  more_one: '{{n}} more',
  more_other: '{{n}} more',
  less: 'Show fewer',
}

export const NS_BUDGETS_PROJECTS = definePageMessages('budgets-projects', zh, en)
