import '../../i18n'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'
import { closeConsole, CODE, openConsole, PASSWORD, refused } from '../../mock/authGateway'

afterEach(closeConsole)

const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
const press = (name: string) => act(async () => void fireEvent.click(screen.getByRole('button', { name })))
const send = (name: string) => act(async () => void fireEvent.submit(screen.getByRole('button', { name }).closest('form')!))
const shell = () => document.querySelector('.shell, .rail, nav')
const NEW = 'TEST-ONLY-pass-2'

function fillBootstrap(over: Partial<Record<'code' | 'user' | 'password' | 'again', string>> = {}) {
  type('一次性引导码', over.code ?? ` ${CODE}\n`)
  type('管理员用户名', over.user ?? 'root')
  type('初始密码', over.password ?? NEW)
  type('确认密码', over.again ?? over.password ?? NEW)
}
function fillPassword(current: string, next = NEW, again = next) {
  type('当前临时密码', current)
  type('新密码', next)
  type('确认新密码', again)
}

test.each(['/', '/calls?period=7d', '/sign-out-nowhere', '/change-password'])('a gateway without an administrator leads from %s to the set-up page, with one probe and no other request', async (path) => {
  const t = await openConsole(path, { initialized: false, signedIn: false })
  await screen.findByRole('heading', { name: '初始化 Godwit' })
  expect(t.where()).toBe('/admin/bootstrap')
  expect(t.sent.map((s) => s.url)).toEqual(['/admin/v1/capabilities'])
  expect(shell()).toBeNull()
  expect(t.data.sessionSnapshot()).toMatchObject({ phase: 'uninitialized', hasSession: false, capabilities: null, fault: null })
})

test('set-up creates the administrator, says so on the sign-in page, and the new password signs in', async () => {
  const t = await openConsole('/', { initialized: false, signedIn: false })
  await screen.findByRole('heading', { name: '初始化 Godwit' })
  fillBootstrap()
  await send('创建管理员')
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(t.where()).toBe('/admin/sign-in')
  expect(t.asked('bootstrap').map((s) => s.body)).toEqual([{ bootstrap_token: CODE, username: 'root', password: NEW }])
  expect(screen.getByRole('note').textContent).toBe('管理员已创建，请用刚设的密码登录')
  expect((screen.getByLabelText('密码') as HTMLInputElement).value).toBe('')
  type('用户名', 'root')
  type('密码', NEW)
  await send('登录')
  await waitFor(() => expect(t.where()).toBe('/admin/'))
  expect(shell()).not.toBeNull()
  expect(t.data.sessionSnapshot().notice).toBeNull()
})

test('the set-up form checks what the gateway would refuse before anything is sent', async () => {
  const t = await openConsole('/bootstrap', { initialized: false, signedIn: false })
  await screen.findByRole('heading', { name: '初始化 Godwit' })
  const button = screen.getByRole('button', { name: '创建管理员' }) as HTMLButtonElement
  expect(button.disabled).toBe(true)
  expect(document.body.textContent).toContain('0600')
  for (const [over, words] of [
    [{ user: 'Root' }, '3～32 位小写字母'],
    [{ user: 'ab' }, '3～32 位小写字母'],
    [{ user: 'system' }, '这个用户名是保留的'],
    [{ password: 'short' }, '密码要有 8～128 个字符'],
    [{ password: 'x'.repeat(129) }, '密码要有 8～128 个字符'],
    [{ again: 'something-else' }, '两次输入的密码不一样'],
  ] as const) {
    fillBootstrap(over)
    await send('创建管理员')
    expect(screen.getAllByRole('alert').map((a) => a.textContent).join(), JSON.stringify(over)).toContain(words)
  }
  expect(t.asked('bootstrap')).toHaveLength(0)
})

test.each([
  ['a wrong or expired code', refused(401, 'unauthorized'), '引导码不对或已过期'],
  ['a ban that says how long', refused(403, 'banned', { 'Retry-After': '1790' }), '失败次数过多，请在 30 分钟 后再试'],
  ['a ban that does not', refused(403, 'banned'), '失败次数过多，请稍后再试'],
  ['a busy gateway', refused(503, 'auth_busy'), '网关正忙，请稍后再试'],
  ['a refused form', refused(400, 'bad_request'), '网关没有接受这些内容'],
  ['no answer', new TypeError('offline'), '无法连接网关'],
])('set-up stays on its page and words %s', async (_name, reply, words) => {
  const t = await openConsole('/', { initialized: false, signedIn: false })
  await screen.findByRole('heading', { name: '初始化 Godwit' })
  t.next.set('POST bootstrap', reply)
  fillBootstrap()
  await send('创建管理员')
  expect((await screen.findByRole('alert')).textContent).toContain(words)
  expect(t.where()).toBe('/admin/bootstrap')
  expect((screen.getByLabelText('初始密码') as HTMLInputElement).value).toBe(NEW)
})

test('a set-up that someone else finished first ends on the sign-in page with a neutral notice, not an error', async () => {
  const t = await openConsole('/', { initialized: false, signedIn: false })
  await screen.findByRole('heading', { name: '初始化 Godwit' })
  t.state.initialized = true
  fillBootstrap()
  await send('创建管理员')
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(screen.getByRole('note').textContent).toBe('网关已经初始化过，请直接登录')
  expect(screen.queryByRole('alert')).toBeNull()
})

test.each([[true, '/bootstrap'], [false, '/bootstrap'], [false, '/change-password'], [false, '/Bootstrap/']])('on a gateway already set up (signed in: %s) %s leads to the sign-in page, which offers no way back to set-up', async (signedIn, path) => {
  const t = await openConsole(path, { signedIn })
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(t.where()).toBe('/admin/sign-in')
  expect(document.querySelector('a')).toBeNull()
  expect(document.body.textContent).not.toContain('初始化')
  expect(screen.queryByRole('note')).toBeNull()
})

test('the sign-in form opened on a gateway without an administrator finds out on submit', async () => {
  const t = await openConsole('/sign-in', { initialized: false, signedIn: false })
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(t.sent).toEqual([])
  type('用户名', 'root')
  type('密码', PASSWORD)
  await send('登录')
  await screen.findByRole('heading', { name: '初始化 Godwit' })
  expect(t.where()).toBe('/admin/bootstrap')
  expect(screen.queryByRole('alert')).toBeNull()
})

test('a session loses its gateway: any answer that says there is no administrator leads to set-up and clears what was read', async () => {
  const t = await openConsole('/projects')
  await screen.findByRole('navigation')
  t.state.initialized = false
  await act(async () => void (await t.data.reloadConfig().catch(() => undefined)))
  await screen.findByRole('heading', { name: '初始化 Godwit' })
  expect(t.where()).toBe('/admin/bootstrap')
  expect(t.client.getQueryCache().getAll()).toEqual([])
})

test('a refused sign-in says how long a ban lasts, and a busy gateway is said as such', async () => {
  const t = await openConsole('/sign-in', { signedIn: false })
  await screen.findByRole('heading', { name: '登录 Godwit' })
  for (const [reply, words] of [
    [refused(403, 'banned', { 'Retry-After': '45' }), '失败次数过多，请在 45 秒 后再试'],
    [refused(503, 'auth_busy'), '网关正忙，请稍后再试'],
  ] as const) {
    t.next.set('POST sign-in', reply)
    type('用户名', 'root')
    type('密码', PASSWORD)
    await send('登录')
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain(words))
  }
})

test('a temporary password signs in to the new-password page alone, and the page asked for first is not kept', async () => {
  const t = await openConsole('/sign-in?next=%2Fcalls', { signedIn: false, mustChange: true })
  await screen.findByRole('heading', { name: '登录 Godwit' })
  type('用户名', 'root')
  type('密码', PASSWORD)
  await send('登录')
  await screen.findByRole('heading', { name: '设置新密码' })
  expect(t.where()).toBe('/admin/change-password')
  expect(shell()).toBeNull()
  expect(t.sent.map((s) => s.url)).toEqual(['/admin/v1/sign-in', '/admin/v1/capabilities'])
})

test('while the password has to change no page of the console mounts or reads anything, wherever the user goes', async () => {
  const t = await openConsole('/calls', { mustChange: true })
  const seen: boolean[] = []
  const watch = new MutationObserver(() => seen.push(shell() !== null))
  watch.observe(document.body, { childList: true, subtree: true })
  await screen.findByRole('heading', { name: '设置新密码' })
  for (const to of ['/', '/settings', '/bootstrap'] as const) {
    await act(() => t.router.navigate({ to }))
    expect(t.where(), to).toBe('/admin/change-password')
  }
  fireEvent.keyDown(window, { key: 'k', metaKey: true })
  expect(document.querySelector('.cmd')).toBeNull()
  watch.disconnect()
  expect(seen).not.toContain(true)
  expect(new Set(t.sent.map((s) => s.url))).toEqual(new Set(['/admin/v1/capabilities']))
})

test('a wrong current password stays on the page beside its field and keeps the session; only a later 401 unauthorized ends it', async () => {
  const t = await openConsole('/', { mustChange: true })
  await screen.findByRole('heading', { name: '设置新密码' })
  for (let i = 0; i < 5; i++) {
    fillPassword(`wrong-pass-${i}`)
    await send('修改密码')
    expect((await screen.findByRole('alert')).textContent).toContain('当前密码不对')
    expect(screen.getByLabelText('当前临时密码').getAttribute('aria-invalid')).toBe('true')
    expect(t.where()).toBe('/admin/change-password')
    expect(t.data.sessionSnapshot()).toMatchObject({ phase: 'in', hasSession: true, expired: false })
  }
  // An edit takes the gateway's last word away.
  type('当前临时密码', 'x')
  expect(screen.queryByRole('alert')).toBeNull()
  // The fifth one ended the session at the gateway: the next request says so.
  fillPassword(PASSWORD)
  await send('修改密码')
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(t.where()).toBe('/admin/sign-in')
  expect(screen.getByRole('note').textContent).toBe('会话已过期，请重新登录')
})

test('the new password is checked before it is sent, then ends the session and is asked for on the sign-in page', async () => {
  const t = await openConsole('/', { mustChange: true })
  await screen.findByRole('heading', { name: '设置新密码' })
  for (const [next, again, words] of [
    ['short', 'short', '密码要有 8～128 个字符'],
    [PASSWORD, PASSWORD, '新密码不得与当前密码相同'],
    [NEW, `${NEW}x`, '两次输入的密码不一样'],
  ] as const) {
    fillPassword(PASSWORD, next, again)
    await send('修改密码')
    expect(screen.getByRole('alert').textContent).toContain(words)
  }
  expect(t.asked('my/password')).toHaveLength(0)
  fillPassword(PASSWORD)
  await send('修改密码')
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(t.asked('my/password').map((s) => s.body)).toEqual([{ current_password: PASSWORD, new_password: NEW }])
  expect(t.where()).toBe('/admin/sign-in')
  expect(screen.getByRole('note').textContent).toBe('密码已修改，请用新密码重新登录')
  expect(t.data.sessionSnapshot()).toMatchObject({ phase: 'out', hasSession: false, capabilities: null })
  expect(t.client.getQueryCache().getAll()).toEqual([])
  type('用户名', 'root')
  type('密码', NEW)
  await send('登录')
  await waitFor(() => expect(t.where()).toBe('/admin/'))
  await screen.findByRole('navigation')
})

test('the new-password page can be left by signing out', async () => {
  const t = await openConsole('/', { mustChange: true })
  await screen.findByRole('heading', { name: '设置新密码' })
  await press('退出登录')
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(t.asked('sign-out')).toHaveLength(1)
  expect(screen.queryByRole('note')).toBeNull()
})

test('a password reset while the console is open takes the shell away at the first refusal that says so', async () => {
  const t = await openConsole('/projects')
  await screen.findByRole('navigation')
  t.state.mustChange = true
  await act(async () => void (await t.data.reloadConfig().catch(() => undefined)))
  await screen.findByRole('heading', { name: '设置新密码' })
  expect(t.where()).toBe('/admin/change-password')
  expect(shell()).toBeNull()
  expect(t.client.getQueryCache().getAll()).toEqual([])
})

test.each(['/bootstrap', '/change-password'])('%s opened while the gateway cannot be asked stays, says so, and its retry finds the right page', async (path) => {
  const u = await openConsole('/sign-in', { signedIn: false })
  await screen.findByRole('heading', { name: '登录 Godwit' })
  u.next.set('GET capabilities', new TypeError('offline'))
  await act(() => u.router.navigate({ to: path }))
  expect(u.where()).toBe(`/admin${path}`)
  expect(screen.getByRole('alert').textContent).toContain('无法连接网关')
  await press('重试')
  await screen.findByRole('heading', { name: '登录 Godwit' })
  expect(u.where()).toBe('/admin/sign-in')
})
