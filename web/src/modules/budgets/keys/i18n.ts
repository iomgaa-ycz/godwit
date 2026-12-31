import { definePageMessages } from '../../../i18n/pages'

const zh = {
  all: '在团队额度中查看',
  none: '没有作用于这把 Key 的额度',
  inherited: '设在上级 Key 上，两者共用',
}

const en: typeof zh = {
  all: 'See in team budgets',
  none: 'No budget covers this key',
  inherited: 'Set on the parent key and shared with it',
}

export const NS_BUDGETS_KEYS = definePageMessages('budgets-keys', zh, en)
