import '../../i18n'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'
import type { AdminApi } from '../../data/api'
import { SINGLE_ADMIN_CAPABILITIES, type AccountRow, type ResetBreaker } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { asked, comeBack, leaveApp, main, mountApp, settled } from '../../mock/harness'

afterEach(leaveApp)

const ID = 'qwen.backup'
const OTHERS = ['解除冷却', '恢复额度']
const world = createWorld()
const button = () => screen.queryByRole('button', { name: '解除熔断' })

const list = (over: Partial<AccountRow>): Partial<AdminApi> => ({
  accounts: async () => {
    const answer = await world.accounts()
    return { ...answer, accounts: answer.accounts.filter((a) => a.id === ID).map((a) => ({ ...a, ...over })) }
  },
})
const open = async (over: Partial<AdminApi> = {}, caps = SINGLE_ADMIN_CAPABILITIES) => {
  await mountApp('/accounts', over, caps)
  await settled()
  await waitFor(() => expect(main().textContent).toContain(ID))
}
const answered = async (reset: boolean, state: ResetBreaker['breaker']['state']): Promise<Partial<AdminApi>> => {
  const { breaker } = await world.resetBreaker({ account: ID })
  return { resetBreaker: async ({ account }) => ({ account, reset, breaker: { ...breaker, state } }) }
}

test.each([
  [true, 'open', '已解除熔断，进入试探：下一次调用先试这个账号'],
  [false, 'half_open', '这个账号已经在试探'],
  [false, 'closed', '这个账号没有熔断'],
] as const)('one press resets an open breaker without asking, and reset %s with a breaker now %s is told apart', async (reset, state, words) => {
  await open({ ...list({}), ...(await answered(reset, state)) })
  fireEvent.click(button() as HTMLElement)
  await waitFor(() => expect(screen.getByText(words).className).toBe('acct-action__note'))
  expect(asked.resetBreaker).toEqual([{ account: ID }])
  expect(asked.clearCooldown ?? asked.restore).toBeUndefined()
})

test('while a reset is on its way the button is off, and a double press sends one', async () => {
  let arrive: (answer: ResetBreaker) => void = () => {}
  await open({ ...list({}), resetBreaker: () => new Promise((done) => (arrive = done)) })
  const press = button() as HTMLButtonElement
  fireEvent.click(press, { detail: 1 })
  await waitFor(() => expect(press.disabled).toBe(true))
  fireEvent.click(press, { detail: 2 })
  expect(asked.resetBreaker).toEqual([{ account: ID }])
  arrive(await world.resetBreaker({ account: ID }))
  await waitFor(() => expect(main().textContent).toContain('已解除熔断，进入试探'))
  expect(asked.resetBreaker).toHaveLength(1)
})

test('a quota is restored only after a yes that names what it costs', async () => {
  await open({ ...list({ state: 'quota_exhausted', can_restore_quota: true }), restore: async ({ account }) => ({ account, result: 'restored' as const, quota: null }) })
  const ask = async () => {
    fireEvent.click(screen.getByRole('button', { name: '恢复额度' }))
    return within(await screen.findByRole('alertdialog', { name: `恢复 ${ID} 的额度？` }))
  }
  const first = await ask()
  expect(first.getByText('会消耗该账号一次官方重置次数（次数有限，用完无法退回），其他账号不受影响。')).toBeTruthy()
  fireEvent.click(first.getByRole('button', { name: '取消' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(asked.restore).toBeUndefined()
  const again = await ask()
  fireEvent.click(again.getByRole('button', { name: '确认恢复' }), { detail: 2 })
  expect(screen.queryByRole('alertdialog')).toBeTruthy()
  expect(asked.restore).toBeUndefined()
  fireEvent.click(again.getByRole('button', { name: '确认恢复' }), { detail: 1 })
  await waitFor(() => expect(main().textContent).toContain('额度已恢复'))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(asked.restore).toEqual([{ account: ID }])
})

test('a restore prompt closes and stays shut if the account changes state while it is open', async () => {
  let state: AccountRow['state'] = 'quota_exhausted'
  let canRestore = true
  await open({
    accounts: async () => {
      const answer = await world.accounts()
      return { ...answer, accounts: answer.accounts.filter((a) => a.id === ID).map((a) => ({ ...a, state, can_restore_quota: canRestore })) }
    },
  })
  fireEvent.click(screen.getByRole('button', { name: '恢复额度' }))
  await screen.findByRole('alertdialog')
  state = 'cooling'
  canRestore = false
  await comeBack()
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(asked.clearCooldown ?? asked.restore).toBeUndefined()
  state = 'quota_exhausted'
  canRestore = true
  await comeBack()
  await waitFor(() => expect(screen.getByRole('button', { name: '恢复额度' })).toBeTruthy())
  expect(screen.queryByRole('alertdialog')).toBeNull()
})

test('a reset the gateway does not confirm, or refuses, never reads as done', async () => {
  await open({ ...list({}), resetBreaker: () => Promise.reject({ code: 'network_error', status: 0 }) })
  fireEvent.click(button() as HTMLElement)
  await waitFor(() => expect(screen.getByRole('button', { name: '核对' })).toBeTruthy())
  expect(main().textContent).toContain('网关没有确认是否已生效')
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(main().textContent).not.toContain('网关没有确认是否已生效'))
  await leaveApp()
  await open({ ...list({}), resetBreaker: () => Promise.reject({ code: 'template_account', status: 400 }) })
  fireEvent.click(button() as HTMLElement)
  await waitFor(() => expect(screen.getByText('模板账号不能这样操作').className).toBe('acct-action__err'))
})

test('the button is there only for an open breaker and only for who may manage accounts', async () => {
  await open(list({}))
  expect(button()).not.toBeNull()
  for (const name of OTHERS) expect(screen.queryByRole('button', { name }), name).toBeNull()
  for (const state of ['half_open', 'cooling', 'locked', 'normal'] as const) {
    await leaveApp()
    await open(list({ state }))
    expect(button(), state).toBeNull()
  }
  await leaveApp()
  await open(list({}), { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'accounts.manage') })
  expect(button()).toBeNull()
})

test('an account that also needs a top-up gets the button beside its manual entry among what needs attention', async () => {
  await open(list({ needs_person: true }))
  await waitFor(() => expect(main().querySelectorAll('.attn__row')).toHaveLength(1))
  const row = main().querySelector('.attn__row') as HTMLElement
  expect([...row.querySelectorAll('.acct-action button, .acct-action a')].map((e) => e.textContent)).toContain('解除熔断')
  fireEvent.click(button() as HTMLElement)
  await waitFor(() => expect(row.textContent).toContain('已解除熔断，进入试探：下一次调用先试这个账号'))
})
