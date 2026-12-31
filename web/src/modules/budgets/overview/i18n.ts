import { definePageMessages } from '../../../i18n/pages'

const zh = {
  open: '查看额度',
  unread: '团队额度没读到',
  full: '<r /> 已满',
  over: '<r /> 已超出，只观察，不拒绝调用',
  broken_one: '<n>{{n}} 条额度</n>不能计量',
  broken_other: '<n>{{n}} 条额度</n>不能计量',
  bare_one: '<n>{{n}} 个模型</n>缺少全局参考价，执行中的参考花费额度会拒绝调用',
  bare_other: '<n>{{n}} 个模型</n>缺少全局参考价，执行中的参考花费额度会拒绝调用',
  bareZero_one: '<n>{{n}} 个模型</n>缺少全局参考价，花费按 0 计入额度',
  bareZero_other: '<n>{{n}} 个模型</n>缺少全局参考价，花费按 0 计入额度',
  bareOf: '<m />：上游模型 <u /> 没有参考价，在配置里写 <c />',
  bareMore: '另外 {{n}} 个见团队额度',
  bareDeny: '上游模型全都缺价时才拒绝。补齐全局参考价后，计价与额度同步恢复',
  bareAllow: '调用照常放行。补齐全局参考价后，计价与额度同步恢复',
  fix: '补参考价',
  log: '<l>额度计数</l>写不进记录文件',
  logSub_one: '{{since}} 开始失败，累计 {{n}} 次写入错误。重启后会少计这段用量；若网关配置 on_write_error: deny，命中的新调用会返回 503。请检查额度目录的磁盘空间和写权限',
  logSub_other: '{{since}} 开始失败，累计 {{n}} 次写入错误。重启后会少计这段用量；若网关配置 on_write_error: deny，命中的新调用会返回 503。请检查额度目录的磁盘空间和写权限',
}

const en: typeof zh = {
  open: 'See budget',
  unread: 'Team budgets could not be read',
  full: '<r /> is used up',
  over: '<r /> is over its cap, observing only: no call is refused',
  broken_one: '<n>{{n}} budget</n> cannot count',
  broken_other: '<n>{{n}} budgets</n> cannot count',
  bare_one: '<n>{{n}} model</n> lacks a global list price: enforced list-price budgets refuse calls to it',
  bare_other: '<n>{{n}} models</n> lack a global list price: enforced list-price budgets refuse calls to them',
  bareZero_one: '<n>{{n}} model</n> lacks a global list price: its spend counts as 0',
  bareZero_other: '<n>{{n}} models</n> lack a global list price: their spend counts as 0',
  bareOf: '<m />: upstream model <u /> has no list price; set <c /> in the config',
  bareMore: 'See team budgets for {{n}} more',
  bareDeny: 'Calls are refused only when every upstream model lacks a price. Adding the global list prices restores both pricing and budgets',
  bareAllow: 'Calls still go through. Adding the global list prices restores both pricing and budgets',
  fix: 'Add list prices',
  log: '<l>Budget counts</l> cannot be written to the log',
  logSub_one: 'Failing since {{since}}, {{n}} write error so far. A restart would lose this usage; if the gateway sets on_write_error: deny, new calls a budget covers get a 503. Check the disk space and write permission of the budgets directory',
  logSub_other: 'Failing since {{since}}, {{n}} write errors so far. A restart would lose this usage; if the gateway sets on_write_error: deny, new calls a budget covers get a 503. Check the disk space and write permission of the budgets directory',
}

export const NS_BUDGETS_OVERVIEW = definePageMessages('budgets-overview', zh, en)
