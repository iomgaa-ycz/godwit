import { definePageMessages } from '../../i18n/pages'

const zh = {
  meter: { unread: '还没有读数' },
  check: { failed: '核对没有读到结果，现状仍然未知。' },
}
const en: typeof zh = {
  meter: { unread: 'No reading yet' },
  check: { failed: 'The check could not read the current state; it is still unknown.' },
}
export const NS_DATA = definePageMessages('accountData', zh, en)
