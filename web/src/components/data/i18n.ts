import { definePageMessages } from '../../i18n/pages'

const zh = {
  meter: { unread: '还没有读数' },
  check: { failed: '核对没有读到结果，现状仍然未知。' },
  restore: {
    title: '恢复 {{account}} 的额度？',
    text: '会消耗该账号一次官方重置次数（次数有限，用完无法退回），其他账号不受影响。',
    cancel: '取消',
    confirm: '确认恢复',
  },
}
const en: typeof zh = {
  meter: { unread: 'No reading yet' },
  check: { failed: 'The check could not read the current state; it is still unknown.' },
  restore: {
    title: 'Restore the quota of {{account}}?',
    text: 'This uses up one of the official resets of this account. Resets are limited and cannot be returned. Other accounts are not affected.',
    cancel: 'Cancel',
    confirm: 'Restore quota',
  },
}
export const NS_DATA = definePageMessages('accountData', zh, en)
