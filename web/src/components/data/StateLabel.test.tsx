import '../../i18n'
import { cleanup, render } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, expect, test } from 'vitest'
import { reasonBesideState } from '../../data/views/accounts'
import { en } from '../../i18n/en'
import { zhCN } from '../../i18n/zh-CN'
import { StateLabel } from './StateLabel'

afterEach(async () => {
  cleanup()
  await i18n.changeLanguage('zh-CN')
})

const LANGS = [
  ['zh-CN', zhCN],
  ['en', en],
] as const

const RESTATING = [
  ['locked', 'credential_locked'],
  ['breaker_open', 'breaker'],
  ['half_open', 'breaker'],
  ['low_balance', 'balance_low'],
  ['balance_exhausted', 'balance_exhausted'],
  ['quota_tight', 'quota_tight'],
  ['quota_exhausted', 'quota'],
] as const

test.each(LANGS)('%s: a reason that only restates the state is not written a second time', async (lang, words) => {
  await i18n.changeLanguage(lang)
  for (const [state, reason] of RESTATING) {
    const { container, unmount } = render(<StateLabel state={state} reason={reason} />)
    expect(container.querySelector('.state__reason'), `${state} ${reason}`).toBeNull()
    expect(container.querySelector('.state__text')?.textContent, `${state} ${reason}`).toBe(words.state[state])
    unmount()
  }
})

test.each(LANGS)('%s: a reason that tells more stands apart from the state word', async (lang, words) => {
  await i18n.changeLanguage(lang)
  for (const reason of ['quota', 'source_dead', 'translation', 'model_unserved'] as const) {
    const { container, unmount } = render(<StateLabel state="cooling" reason={reason} />)
    const extra = container.querySelector('.state__reason')
    expect(extra?.textContent, reason).toBe(words.acctReason[reason])
    expect(container.querySelector('.state__text')?.textContent).toBe(words.state.cooling + words.acctReason[reason])
    unmount()
  }
  const { container } = render(<StateLabel state="quota_exhausted" reason="quota_window" />)
  expect(container.querySelector('.state__reason')?.textContent).toBe(words.acctReason.quota_window)
})

test.each(LANGS)('%s: a rate-limit cooling reads as its event once it knows when it ends', async (lang, words) => {
  await i18n.changeLanguage(lang)
  const { container, unmount } = render(<StateLabel state="cooling" reason="rate_limit" />)
  expect(container.querySelector('.state__reason')?.textContent).toBe(words.acctReason.rate_limit)
  unmount()
  const limited = render(<StateLabel state="cooling" reason="rate_limit" until="2026-12-17T09:23:00Z" />)
  expect(limited.container.querySelector('.state__reason')).toBeNull()
  expect(limited.container.querySelector('.state__text .mono')).not.toBeNull()
})

test('the reason beside a state: none for a missing one, other and a restating one, the reason itself otherwise', () => {
  expect(reasonBesideState('cooling', null)).toBeNull()
  expect(reasonBesideState('cooling', 'other')).toBeNull()
  expect(reasonBesideState('locked', 'credential_locked')).toBeNull()
  expect(reasonBesideState('cooling', 'quota')).toBe('quota')
  expect(reasonBesideState('locked', 'quota')).toBe('quota')
  expect(reasonBesideState('cooling', 'solar_flare')).toBe('solar_flare')
  expect(reasonBesideState('toString', 'quota')).toBe('quota')
  expect(reasonBesideState('constructor', 'breaker')).toBe('breaker')
})

test('a tight quota keeps its amber word but carries no icon and leaves no empty slot, while the other states that need attention keep theirs', () => {
  const tight = render(<StateLabel state="quota_tight" />)
  expect(tight.container.querySelector('svg')).toBeNull()
  expect(tight.container.querySelector('.state--warn')).not.toBeNull()
  expect(tight.container.querySelector('.state__slot')).toBeNull()
  const aligned = render(<StateLabel state="quota_tight" align />)
  expect(aligned.container.querySelector('.state__slot')).not.toBeNull()
  aligned.unmount()
  tight.unmount()
  for (const state of ['cooling', 'locked', 'breaker_open', 'quota_exhausted'] as const) {
    const { container, unmount } = render(<StateLabel state={state} />)
    expect(container.querySelector('svg'), state).not.toBeNull()
    unmount()
  }
})
