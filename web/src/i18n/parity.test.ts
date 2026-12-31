import { expect, test } from 'vitest'
import type { Fault } from '../data'
import { CAPABILITY_PERMISSIONS } from '../data/contract'
import { en } from './en'
import { zhCN } from './zh-CN'

const keys = (value: unknown, prefix = ''): string[] =>
  typeof value === 'object' && value !== null ? Object.entries(value).flatMap(([k, v]) => keys(v, `${prefix}${k}.`)) : [prefix.slice(0, -1)]

test.each(['signIn', 'session', 'header', 'auth', 'bootstrap', 'password', 'tokens', 'permission', 'nav', 'command', 'block', 'routeNotFound', 'gate', 'origin', 'sourceTags'] as const)('zh-CN and en carry the same keys in %s, and every string is filled', (section) => {
  expect(keys(en[section]).sort()).toEqual(keys(zhCN[section]).sort())
  expect(keys(zhCN[section]).length).toBeGreaterThan(0)
  for (const lang of [zhCN, en]) for (const k of keys(lang[section])) expect(k.split('.').reduce<unknown>((o, p) => (o as Record<string, unknown>)[p], lang[section])).toMatch(/\S/)
})

test.each([['zh-CN', zhCN], ['en', en]] as const)('every permission has a name in %s', (_, lang) => {
  expect(keys(lang.permission).sort()).toEqual([...CAPABILITY_PERMISSIONS].sort())
  for (const p of CAPABILITY_PERMISSIONS) expect(p.split('.').reduce<unknown>((o, part) => (o as Record<string, unknown>)[part], lang.permission), p).toMatch(/\S/)
})

test('the sign-in and session sentences never show a reason code', () => {
  const text = JSON.stringify([zhCN.signIn, zhCN.session, en.signIn, en.session])
  for (const code of ['unauthorized', 'cross_origin', 'remote_disabled', 'insecure_transport', 'banned', 'login_not_effective', 'login_incomplete', 'bad_answer']) expect(text).not.toMatch(new RegExp(`:"[^"]*\\b${code}\\b`))
})

test('every session fault has a sentence in both languages, and nothing else is worded as a fault', () => {
  const faults = ['network_error', 'gateway', 'banned', 'insecure_transport', 'cross_origin', 'remote_disabled'] as const satisfies readonly Fault[]
  const complete: Record<Fault, string> = zhCN.session.fault
  expect(Object.keys(complete).sort()).toEqual([...faults].sort())
  expect(Object.keys(en.session.fault).sort()).toEqual([...faults].sort())
})
