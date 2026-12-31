import { definePageMessages } from '../../../i18n/pages'

const zh = {
  group: {
    own: { title: '我的额度', hint: '只计你自己的调用' },
    shared: { title: '共用额度', hint: '已用是所有人的合计，不是你一个人的' },
    key: { title: '这把 Key 的额度', hint: '子 Key 的调用也计入' },
    child: { title: '这把 Key 的额度', hint: '只计这把 Key 的调用' },
    parent: { title: '上级 Key 的额度', hint: '上级 Key 和它的全部子 Key 合计' },
    personal: { title: '我的额度', hint: '你的全部 Key 合计' },
  },
  noneOnKey: '这把 Key 还没有单独的额度',
  more_one: '还有 {{n}} 条',
  more_other: '还有 {{n}} 条',
  fewer: '收起',
  edit: '修改',
  actOn: '{{act}}：{{name}}',
  note: '备注：{{note}}',
}

const en: typeof zh = {
  group: {
    own: { title: 'My budgets', hint: 'Only your own calls count' },
    shared: { title: 'Shared budgets', hint: 'Usage is the total of everybody, not yours alone' },
    key: { title: 'Budgets of this key', hint: 'Calls of its derived keys count too' },
    child: { title: 'Budgets of this key', hint: 'Only calls of this key count' },
    parent: { title: 'Budgets of the parent key', hint: 'The total of the parent key and all its derived keys' },
    personal: { title: 'My budgets', hint: 'The total of all of your keys' },
  },
  noneOnKey: 'This key has no budget of its own',
  more_one: '{{n}} more',
  more_other: '{{n}} more',
  fewer: 'Show fewer',
  edit: 'Edit',
  actOn: '{{act}}: {{name}}',
  note: 'Note: {{note}}',
}

export const NS_BUDGETS_MEMBER = definePageMessages('budgetsMember', zh, en)
