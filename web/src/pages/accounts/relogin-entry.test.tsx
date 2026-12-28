import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { closeCodexLogin } from '../../components/data/loginHost'
import type { AccountDetailView } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries, settled } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
afterEach(async () => {
  act(() => closeCodexLogin())
  await leaveApp()
  vi.useRealTimers()
})

const world = createWorld()
const calm = async (id: string): Promise<AccountDetailView> => ({ ...(await world.account('codex-a')), id, credential_locked: false, needs_person: false, callable: true, state: 'normal', state_reason: null })
const reloginButtons = () => screen.queryAllByRole('button', { name: '重新登录' })
const poll = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))

test('a locked Codex account has one main sign-in-again button in its header; it opens the dialog, signs in over the development gateway and the button turns into the quiet one', async () => {
  await mountApp('/accounts/codex-a')
  const [button, ...others] = await screen.findAllByRole('button', { name: '重新登录' })
  expect(others).toEqual([])
  expect(button.className).toContain('btn--primary')
  fireEvent.click(button)
  expect(await screen.findByRole('dialog', { name: '重新登录 codex-a' })).toBeTruthy()
  expect(screen.getByText('在浏览器里登录这个账号原来的 OpenAI 账号。登录成功后只换凭据，账号的设置不变。')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  for (let i = 0; i < 4; i++) await poll(1_600)
  expect(await screen.findByText('已重新登录。账号的设置没有改动。')).toBeTruthy()
  expect(screen.queryByText('模型列表正在重新获取，片刻后恢复。')).toBeNull()
  expect(queries('startCodexRelogin')).toEqual([{ account: 'codex-a' }])
  expect(queries('startCodexLogin')).toEqual([])
  expect(queries('updateAccount')).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: '关闭' }))
  await waitFor(() => expect(reloginButtons()[0]?.className).toContain('btn--secondary'))
  expect(reloginButtons()).toHaveLength(1)
})

test('a Codex account that is not locked has the quiet sign-in-again button before Edit, and nothing else of the kind', async () => {
  await mountApp('/accounts/codex-b', { account: calm })
  const [button, ...others] = await screen.findAllByRole('button', { name: '重新登录' })
  expect(others).toEqual([])
  expect(button.className).toContain('btn--secondary')
  const edit = screen.getByRole('link', { name: '编辑' })
  expect(button.compareDocumentPosition(edit) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  fireEvent.click(button)
  expect(await screen.findByRole('dialog', { name: '重新登录 codex-b' })).toBeTruthy()
})

test.each([
  ['a key account that is not locked', {}],
  ['a key account whose credential is locked', { credential_locked: true, needs_person: true, state: 'locked', state_reason: 'credential_locked' }],
] as const)('%s has no sign-in-again button', async (_, over) => {
  await mountApp('/accounts/glm-main', { account: async (id) => ({ ...(await world.account('glm-main')), id, ...over }) })
  await screen.findByText('预设与适配器', { selector: 'dt' })
  expect(reloginButtons()).toEqual([])
  expect(screen.getAllByRole('link', { name: '编辑' }).length).toBeGreaterThan(0)
})

test.each(['/accounts', '/'])('on %s the locked Codex account has its sign-in-again button in the needs-you card (secondary per single-primary-CTA rule), and no row of a table has another', async (path) => {
  await mountApp(path)
  await waitFor(() => expect(within(main()).getAllByRole('button', { name: '重新登录' })).toHaveLength(1))
  const row = within(main()).getByRole('button', { name: '重新登录' }).closest('li') as HTMLElement
  expect(row.textContent).toContain('codex-a')
  expect(within(main()).getByRole('button', { name: '重新登录' }).className).toContain('btn--secondary')
  fireEvent.click(within(main()).getByRole('button', { name: '重新登录' }))
  expect(await screen.findByRole('dialog', { name: '重新登录 codex-a' })).toBeTruthy()
})

test.each(['/accounts', '/'])('on %s a Codex account that needs a person but is not credential-locked has no sign-in-again button at all', async (path) => {
  const rows = await world.accounts()
  await mountApp(path, {
    accounts: async () => ({ ...rows, accounts: rows.accounts.map((a) => ({ ...a, credential_locked: false, needs_person: true, state: 'normal', state_reason: null })) }),
  })
  await settled()
  await screen.findAllByText('codex-a')
  expect(reloginButtons()).toEqual([])
})

test('an account that fetches its own model list says the list is being fetched again once the sign-in is done', async () => {
  await mountApp('/accounts/codex-a', { account: async (id) => ({ ...(await calm(id)), auto_models: true }) })
  fireEvent.click(await screen.findByRole('button', { name: '重新登录' }))
  fireEvent.click(await screen.findByRole('button', { name: '开始登录' }))
  await screen.findByText('等你在浏览器里确认…')
  for (let i = 0; i < 4; i++) await poll(1_600)
  expect(await screen.findByText('已重新登录。账号的设置没有改动。')).toBeTruthy()
  expect(screen.getByText('模型列表正在重新获取，片刻后恢复。')).toBeTruthy()
})
