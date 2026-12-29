import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { AdminToken } from '../../data/contract'
import { closeConsole, openConsole, PASSWORD, PLAINTEXT, refused, type GatewayState } from '../../mock/authGateway'

const NEW = 'TEST-ONLY-pass-2'
const TOKENS: AdminToken[] = [
  { id: 'tok_gone', prefix: 'gwa_gone0001', name: '旧脚本', permissions: ['gateway.read'], created_at: '2026-01-02T00:00:00Z', expires_at: '2026-02-02T00:00:00Z', status: 'expired' },
  { id: 'tok_ci', prefix: 'gwa_ci000001', name: 'ci-runner', permissions: ['accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'], created_at: '2026-01-02T00:00:00Z', expires_at: null, status: 'active' },
]

beforeEach(() => {
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.scrollIntoView ??= () => undefined
})
afterEach(closeConsole)

const trigger = () => screen.getByRole('button', { name: /身份与偏好|Identity & preferences/ })
async function openMenu(start: Partial<GatewayState> = {}, path = '/projects') {
  const t = await openConsole(path, start)
  await screen.findByRole('navigation')
  await act(async () => void fireEvent.keyDown(trigger(), { key: 'Enter' }))
  await screen.findByRole('menu')
  return t
}
const choose = async (name: string) => {
  await act(async () => void fireEvent.click(screen.getByRole('menuitem', { name })))
  await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
}
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
const press = (name: string | RegExp, from: HTMLElement = document.body) => act(async () => void fireEvent.click(within(from).getByRole('button', { name })))
async function openTokens(start: Partial<GatewayState> = {}) {
  const t = await openMenu({ tokens: TOKENS, ...start })
  await choose('管理 API Token')
  const sheet = await screen.findByRole('dialog', { name: '个人 API Token' })
  await within(sheet).findByText('我的 Token')
  await waitFor(() => expect(sheet.querySelector('.late')).toBeNull())
  return { ...t, sheet }
}
async function issue(sheet: HTMLElement) {
  await press('新建 Token', sheet)
  type('名称', ' deploy ')
  await press('创建 Token', sheet)
  await screen.findByText(PLAINTEXT)
}
const holdsPlaintext = (t: { client: { getQueryCache(): { getAll(): { state: unknown }[] } } }) =>
  document.documentElement.outerHTML.includes(PLAINTEXT) || JSON.stringify(t.client.getQueryCache().getAll().map((q) => q.state)).includes(PLAINTEXT) || JSON.stringify({ ...localStorage, ...sessionStorage }).includes(PLAINTEXT)

test.each([
  ['zh-CN', 'admin', 'root管理员'],
  ['zh-CN', 'member', 'root成员'],
  ['en', 'admin', 'rootAdmin'],
  ['en', 'member', 'rootMember'],
] as const)('the identity row names the user and the role in %s (%s)', async (lang, role, text) => {
  await openConsole('/projects', { role })
  await screen.findByRole('navigation')
  const { default: i18n } = await import('../../i18n')
  await act(() => i18n.changeLanguage(lang))
  expect(trigger().textContent).toBe(text)
  expect(trigger().getAttribute('aria-label')).toContain('root')
})

test('each entry of the menu follows its own permission, not the role', async () => {
  for (const [permissions, role, want] of [
    [['gateway.read', 'auth.change_own_password', 'auth.manage_own_tokens'], 'member', ['修改密码', '管理 API Token']],
    [['gateway.read', 'auth.manage_own_tokens'], 'admin', ['管理 API Token']],
    [['gateway.read', 'auth.change_own_password'], 'admin', ['修改密码']],
    [['gateway.read'], 'admin', []],
  ] as const) {
    await openMenu({ permissions, role })
    expect(screen.getAllByRole('menuitem').map((i) => i.textContent)).toEqual([...want, '退出登录'])
    closeConsole()
  }
})

test('changing the password: a modal dialog that keeps a wrong current password to itself and returns focus to the menu button', async () => {
  const t = await openMenu()
  await choose('修改密码')
  const dialog = await screen.findByRole('dialog', { name: '修改密码' })
  expect(document.querySelector('.dialog-overlay')).not.toBeNull()
  expect(dialog.textContent).toContain('仅限当前浏览器登录会话')
  await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText('当前密码')))
  type('当前密码', 'wrong-one')
  type('新密码', NEW)
  type('确认新密码', NEW)
  await press('修改密码', dialog)
  expect((await within(dialog).findByRole('alert')).textContent).toContain('当前密码不对')
  expect(t.where()).toBe('/admin/projects')
  expect(t.data.sessionSnapshot()).toMatchObject({ phase: 'in', expired: false })
  await press('取消', dialog)
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  await waitFor(() => expect(document.activeElement).toBe(trigger()))
})

test('the password form carries the signed-in username in a hidden readonly field for password managers', async () => {
  await openMenu()
  await choose('修改密码')
  const dialog = await screen.findByRole('dialog', { name: '修改密码' })
  const names = dialog.querySelectorAll<HTMLInputElement>('input[name="username"][autocomplete="username"]')
  expect(names).toHaveLength(1)
  const [name] = names
  expect([name?.type, name?.value, name?.readOnly, name?.hidden]).toEqual(['text', 'root', true, true])
})

test('a ban on the password form is the form’s own: the pages behind keep reading', async () => {
  const t = await openMenu()
  await choose('修改密码')
  const dialog = await screen.findByRole('dialog', { name: '修改密码' })
  t.next.set('POST my/password', refused(403, 'banned', { 'Retry-After': '900' }))
  type('当前密码', PASSWORD)
  type('新密码', NEW)
  type('确认新密码', NEW)
  await press('修改密码', dialog)
  expect((await within(dialog).findByRole('alert')).textContent).toContain('请在 15 分钟 后再试')
  expect(document.querySelector('.page--banner')).toBeNull()
  t.next.set('POST my/password', new TypeError('offline'))
  await press('修改密码', dialog)
  await waitFor(() => expect(within(dialog).getByRole('alert').textContent).toContain('密码可能已经改了'))
})

test('a changed password closes the dialog, ends the session and says so on the sign-in page', async () => {
  const t = await openMenu()
  await choose('修改密码')
  const dialog = await screen.findByRole('dialog', { name: '修改密码' })
  type('当前密码', PASSWORD)
  type('新密码', NEW)
  type('确认新密码', NEW)
  await press('修改密码', dialog)
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(t.where()).toBe('/admin/sign-in')
  expect(screen.getByRole('note').textContent).toBe('密码已修改，请用新密码重新登录')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(document.documentElement.outerHTML).not.toContain(NEW)
})

test('the token sheet is not modal and lists what the gateway tells, with nothing made up', async () => {
  const { sheet, sent } = await openTokens()
  expect(sheet.className).toContain('sheet--floating')
  expect(document.querySelector('.dialog-overlay')).toBeNull()
  expect(sheet.getAttribute('aria-modal')).not.toBe('true')
  expect(document.querySelector('.rail')?.closest('[aria-hidden="true"]')).toBeNull()
  await waitFor(() => expect(sheet.contains(document.activeElement)).toBe(true))
  const rows = within(sheet).getAllByRole('listitem')
  expect(rows).toHaveLength(2)
  const [live, over] = rows as [HTMLElement, HTMLElement]
  for (const words of ['ci-runner', '有效', 'gwa_ci000001', 'tok_ci', '永不过期', 'accounts.read_all', '另外 2 项']) expect(live.textContent).toContain(words)
  for (const words of ['旧脚本', '已过期', '2026-02-0']) expect(over.textContent).toContain(words)
  for (const id of ['gwa_ci000001', 'tok_ci']) expect(within(live).getByText(id).className).toContain('mono')
  expect(within(over).getByText('旧脚本').className).not.toContain('mono')
  expect(within(over).queryByRole('button', { name: /吊销/ })).toBeNull()
  expect(sheet.textContent).not.toMatch(/最近使用|last used/i)
  await press('另外 2 项', live)
  expect(live.textContent).toContain('projects.read_all')
  expect(sent.filter((s) => s.url === '/admin/v1/my/tokens')).toHaveLength(1)
})

test('a new token asks for what the form says: every permission by default, a chosen part, and an expiry in UTC', async () => {
  const { sheet, asked, state } = await openTokens()
  await press('新建 Token', sheet)
  expect(sheet.textContent).toContain('创建仅限当前浏览器登录会话')
  const boxes = within(sheet).getAllByRole('checkbox') as HTMLInputElement[]
  expect(boxes).toHaveLength(state.permissions.length)
  expect(boxes.every((b) => b.checked)).toBe(true)
  const create = within(sheet).getByRole('button', { name: '创建 Token' }) as HTMLButtonElement
  expect(create.disabled).toBe(true)
  type('名称', 'deploy')
  expect(create.disabled).toBe(false)
  await press('全不选', sheet)
  expect(create.disabled).toBe(true)
  fireEvent.click(within(sheet).getByRole('checkbox', { name: /gateway\.read$/ }))
  type('有效期', 'custom')
  expect(create.disabled).toBe(true)
  type('到期时刻', '2020-01-01T00:00')
  await press('创建 Token', sheet)
  expect(within(sheet).getByRole('alert').textContent).toContain('到期时刻要晚于现在')
  expect(asked('my/tokens')).toHaveLength(0)
  type('到期时刻', '2090-03-05T09:08')
  await press('创建 Token', sheet)
  await screen.findByText(PLAINTEXT)
  expect(asked('my/tokens').map((s) => s.body)).toEqual([{ name: 'deploy', permissions: ['gateway.read'], expires_at: new Date('2090-03-05T09:08').toISOString().replace('.000Z', 'Z') }])
})

test('the plaintext is shown once: with a copy button and a warning, held against a press outside, and gone for good once dismissed', async () => {
  const t = await openTokens()
  await issue(t.sheet)
  expect(t.asked('my/tokens').map((s) => s.body)).toEqual([{ name: 'deploy', permissions: t.state.permissions, expires_at: null }])
  const card = within(t.sheet).getByRole('group', { name: '“deploy”已创建' })
  expect(document.activeElement).toBe(card)
  expect(card.textContent).toContain('关闭后无法再次查看完整明文，请立即妥善保存')
  expect(within(card).getByText(PLAINTEXT).className).toContain('mono')
  const write = vi.fn(async () => undefined)
  vi.stubGlobal('isSecureContext', true)
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: write } })
  await press('复制 Token', card)
  expect(write).toHaveBeenCalledWith(PLAINTEXT)
  Reflect.deleteProperty(navigator, 'clipboard')
  await act(async () => {
    fireEvent.pointerDown(document.querySelector('main')!)
    fireEvent.click(document.querySelector('main')!)
  })
  expect(screen.getByText(PLAINTEXT)).toBeTruthy()
  await press('我已保存，关闭', card)
  expect(holdsPlaintext(t)).toBe(false)
  expect(t.sheet.contains(document.activeElement)).toBe(true)
  await waitFor(() => expect(within(t.sheet).getAllByRole('listitem')).toHaveLength(3))
})

test.each([
  ['the close button', async (sheet: HTMLElement) => press('关闭', sheet)],
  ['Escape', async (sheet: HTMLElement) => act(async () => void fireEvent.keyDown(sheet, { key: 'Escape' }))],
])('the plaintext goes with the sheet (%s), and a sheet opened again does not have it', async (_name, close) => {
  const t = await openTokens()
  await issue(t.sheet)
  await close(t.sheet)
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(holdsPlaintext(t)).toBe(false)
  await waitFor(() => expect(document.activeElement).toBe(trigger()))
  await act(async () => void fireEvent.keyDown(trigger(), { key: 'Enter' }))
  await choose('管理 API Token')
  await screen.findByRole('dialog', { name: '个人 API Token' })
  expect(holdsPlaintext(t)).toBe(false)
})

test('the plaintext goes when the page changes and when the session ends', async () => {
  const t = await openTokens()
  await issue(t.sheet)
  await act(() => t.router.navigate({ to: '/accounts' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(holdsPlaintext(t)).toBe(false)
  closeConsole()
  const u = await openTokens()
  await issue(u.sheet)
  await act(() => u.data.signOut())
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(holdsPlaintext(u)).toBe(false)
})

test('a creation nobody answered says the token may exist and reads the list again; a refusal keeps the form', async () => {
  const t = await openTokens()
  await press('新建 Token', t.sheet)
  type('名称', 'deploy')
  t.next.set('POST my/tokens', refused(400, 'bad_request'))
  await press('创建 Token', t.sheet)
  expect(within(t.sheet).getByRole('alert').textContent).toContain('请检查名称、权限和到期时刻')
  const before = t.asked('my/tokens', 'GET').length
  t.next.set('POST my/tokens', new TypeError('offline'))
  await press('创建 Token', t.sheet)
  await waitFor(() => expect(within(t.sheet).getByRole('alert').textContent).toContain('Token 可能已经建好'))
  await waitFor(() => expect(t.asked('my/tokens', 'GET').length).toBeGreaterThan(before))
  expect((screen.getByLabelText('名称') as HTMLInputElement).value).toBe('deploy')
})

test('revoking asks first, says it cannot be undone, and the list then shows it', async () => {
  const t = await openTokens()
  await press('吊销 ci-runner', t.sheet)
  const ask = await screen.findByRole('alertdialog', { name: '吊销“ci-runner”？' })
  expect(ask.textContent).toContain('不能恢复')
  await press('取消', ask)
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(t.asked('my/tokens/revoke')).toHaveLength(0)
  expect(screen.getByRole('dialog', { name: '个人 API Token' })).toBeTruthy()
  await press('吊销 ci-runner', t.sheet)
  t.next.set('POST my/tokens/revoke', refused(500, 'internal_error'))
  await press('吊销', await screen.findByRole('alertdialog'))
  await waitFor(() => expect(within(screen.getByRole('alertdialog')).getByRole('alert').textContent).toContain('没有收到结果'))
  await press('吊销', screen.getByRole('alertdialog'))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(t.asked('my/tokens/revoke').map((s) => s.body)).toEqual([{ id: 'tok_ci' }, { id: 'tok_ci' }])
  await waitFor(() => expect(within(t.sheet).getByText('已吊销')).toBeTruthy())
  expect(t.sheet.contains(document.activeElement)).toBe(true)
})

test('cancelling the new token form keeps focus inside the sheet', async () => {
  const t = await openTokens()
  await press('新建 Token', t.sheet)
  await press('取消', t.sheet)
  expect(t.sheet.contains(document.activeElement)).toBe(true)
})

test('a permission taken away closes the panel it stood for', async () => {
  const t = await openTokens()
  t.state.permissions = ['gateway.read', 'projects.read_all']
  await act(() => t.data.refreshCapabilities())
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
})

test('the account and sign-in sources write no words of their own: every sentence is in the dictionaries', () => {
  const stripped = (path: string) => readFileSync(path, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '')
  for (const dir of ['components/account', 'pages/sign-in']) {
    const at = join(process.cwd(), 'src', dir)
    for (const file of readdirSync(at).filter((f) => /\.tsx?$/.test(f) && !f.includes('.test.'))) {
      const text = stripped(join(at, file))
      expect(text, file).not.toMatch(/[㐀-鿿]/)
      expect(text, file).not.toMatch(/startsWith\('zh'\)|language === |lang === /)
    }
  }
})
