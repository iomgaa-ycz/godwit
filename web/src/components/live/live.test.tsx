import '../../i18n'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { AdminApi, EventBytes } from '../../data/api'
import type { Capabilities } from '../../data/contract'
import { countBuckets } from '../../data/views/accounts'
import { asked, leaveApp, main, MEMBER_CAPABILITIES, mountApp, queries, settled, TEAM_ADMIN_CAPABILITIES, where } from '../../mock/harness'
import { createWorld } from '../../mock/contract/world'
import { Dot, type Shape } from './Dot'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  await leaveApp()
})

const PULSE = { started: 0, released: 0, switched: 0, ended: 0, recovered: 0, not_recovered: 0 }
const RECENT = { window_s: 10, ended: 0, recovered: 0, not_recovered: 0 }
function feed() {
  const links: ReadableStreamDefaultController<Uint8Array>[] = []
  let second = 0
  const open = async (): Promise<EventBytes> => new ReadableStream({ start: (to) => void links.push(to) })
  const write = (text: string) => act(async () => links.at(-1)?.enqueue(new TextEncoder().encode(text)))
  const send = async (flows: object[], over: object = {}) => {
    const sum = (key: string) => flows.reduce((n, f) => n + ((f as Record<string, number>)[key] ?? 0), 0)
    const counts = Object.fromEntries(['queued', 'waiting', 'attempting', 'streaming', 'retrying'].map((key) => [key, sum(key)]))
    const frame = { snapshot_at: new Date(Date.UTC(2026, 11, 17) + 1000 * second++).toISOString(), ...counts, in_flight: sum('waiting') + sum('attempting'), pulse: PULSE, recent: RECENT, flows, omitted: { flows: 0, calls: 0 }, ...over }
    await write(`event: frame\ndata: ${JSON.stringify(frame)}\n\n`)
  }
  return { open, write, send }
}
const refusing = (status: number, code: string) => () => Promise.reject({ code, status })
const without = (caps: Capabilities, permission: string): Capabilities => ({ ...caps, permissions: caps.permissions.filter((p) => p !== permission) })

const live = () => within(main()).getByRole('region', { name: /^实时流量$|^我的实时请求$/ })
const figures = () => [...live().querySelectorAll('.ov-inst__num')].map((e) => e.textContent)
const nodes = (side: string) => within(within(live()).getByRole('list', { name: side })).getAllByRole('link')
const labels = (side: string) => nodes(side).map((a) => a.textContent)
const shapes = (side: string) => nodes(side).map((a) => a.querySelector('svg')?.getAttribute('data-shape'))
const flows = () => within(within(live()).getByRole('list', { name: '调用最多的走向' })).getAllByRole('listitem').map((li) => li.textContent)

test('every shape of a dot is its own drawing, so none needs its colour to be told', () => {
  const all: Shape[] = ['idle', 'normal', 'quota_tight', 'cooling', 'breaker_open', 'half_open', 'quota_exhausted', 'locked', 'low_balance', 'balance_exhausted']
  const drawn = all.map((shape) => render(<Dot shape={shape} />).container.querySelector('svg')?.innerHTML)
  expect(new Set(drawn).size).toBe(all.length)
  cleanup()
})

test('a frame fills the bar, the ring, its key and the list for a screen reader, and every figure leads to its calls', async () => {
  const { open, send } = feed()
  await mountApp('/', { liveStream: open })
  await settled()
  await send(
    [
      { project: 'alpha', model: 'glm-5.3', account: 'glm-main', attempting: 3, streaming: 2 },
      { project: null, model: 'glm-5.3', account: 'glm-spare', waiting: 1, attempting: 1, retrying: 1, pulse: { switched: 1 } },
      { project: 'alpha', model: 'glm-5.3', account: null, queued: 2 },
    ],
    { recent: { window_s: 10, ended: 25, recovered: 3, not_recovered: 1 }, omitted: { flows: 1, calls: 4 } },
  )
  const accounts = (await createWorld().accounts()).accounts
  const buckets = countBuckets(accounts)
  expect(figures()).toEqual(['5', '2', '2.5/s', `${buckets.normal} / ${accounts.length}`])
  expect([...live().querySelectorAll('.ov-inst__flag')].map((a) => a.textContent)).toEqual([`${buckets.resting} 恢复中`, `${buckets.attention} 要处理`])
  expect(buckets.normal + buckets.resting + buckets.attention).toBe(accounts.length)
  expect([...live().querySelectorAll('.ov-inst__num a')].map((a) => a.getAttribute('href'))).toEqual(['/admin/calls?result=running', '/admin/calls?result=running&phase=queued', '/admin/accounts'])
  expect([...live().querySelectorAll('.lkey')].map((li) => li.textContent)).toEqual(['等待首字 2', '流式输出 2', '等待下一轮 1', '含排队的共 1 个正在重试'])
  expect(live().textContent).toContain('最近 10 秒：完成 25，救回 3，没救回来 1 · 另有 4 个在途未画出')
  const alpha = nodes('项目').find((a) => a.textContent === 'alpha') as HTMLElement
  expect(labels('项目').at(-1)).toBe('未报项目')
  expect([alpha, nodes('项目').at(-1)].map((a) => [a?.getAttribute('href'), a?.querySelector('svg')?.getAttribute('data-shape')])).toEqual([['/admin/calls?result=running&project=alpha', 'project'], ['/admin/calls?result=running&project=none', 'project']])
  expect(nodes('账号')).toHaveLength(accounts.length)
  expect(nodes('账号').every((a) => a.getAttribute('href')?.startsWith('/admin/accounts/'))).toBe(true)
  expect(flows()).toEqual(['alpha 到 glm-main：在途 3、排队 0、等待首字 1、流式输出 2', '未报项目 到 glm-spare：在途 2、排队 0、等待首字 1、流式输出 0、等待下一轮 1、其中 1 个正在重试', 'alpha 到 还没选定：在途 0、排队 2、等待首字 0、流式输出 0'])
  fireEvent.focus(alpha)
  const card = (await screen.findAllByText('去向最多', { exact: false }))[0].closest('.lcard') as HTMLElement
  expect([...card.querySelectorAll('dd')].map((e) => e.textContent)).toEqual(['3', '2', '1', '2'])
  expect(card.textContent).toContain('glm-main 3、还没选定 2')
})

test('with no stream the figures of the last poll stay and the page says it is reconnecting, or that it may not watch', async () => {
  const world = createWorld()
  const [status, { accounts }] = [await world.status(), await world.accounts()]
  const polled = [String(status.in_flight), String(status.queued), '–', `${countBuckets(accounts).normal} / ${accounts.length}`]
  for (const [over, caps, words, tries] of [
    [{ liveStream: refusing(503, 'live_unavailable') }, TEAM_ADMIN_CAPABILITIES, '实时连接暂停，正在重连 · 数字每 15 秒更新', 1],
    [{ liveStream: refusing(403, 'permission_denied') }, TEAM_ADMIN_CAPABILITIES, '没有查看实时流量的权限 · 数字每 15 秒更新', 1],
    [{}, without(TEAM_ADMIN_CAPABILITIES, 'calls.read_all'), '没有查看实时流量的权限 · 数字每 15 秒更新', 0],
  ] as [Partial<AdminApi>, Capabilities, string, number][]) {
    await mountApp('/', over, caps)
    await settled()
    await waitFor(() => expect(figures()).toEqual(polled))
    expect(within(live()).getByRole('status').textContent).toBe(words)
    expect(live().querySelector('.lkeys')).toBeNull()
    expect(shapes('账号')).not.toContain('idle')
    expect(shapes('账号')).toContain('normal')
    expect(live().querySelector('.lring.is-dim')).not.toBeNull()
    expect(asked.liveStream ?? []).toHaveLength(tries)
    await leaveApp()
  }
})

test('fifty accounts fold into fourteen places, and a fold leads to the accounts in it', async () => {
  const { open, send } = feed()
  await mountApp('/', { liveStream: open }, TEAM_ADMIN_CAPABILITIES, { crowd: true })
  await settled()
  await waitFor(() => expect(nodes('账号').length).toBeGreaterThan(1))
  await send([{ project: 'alpha', model: 'm', account: 'pool-30', attempting: 1 }])
  expect(nodes('账号').length).toBeLessThanOrEqual(14)
  expect(labels('账号')[0]).toBe('pool-30')
  const folds = nodes('账号').filter((a) => a.classList.contains('is-merged'))
  expect(folds.map((a) => a.textContent)).toEqual([expect.stringMatching(/^其余 \d+ 个正常$/), expect.stringMatching(/^\d+ 个恢复中$/), expect.stringMatching(/^\d+ 个要处理$/)])
  expect(folds.map((a) => a.getAttribute('href'))).toEqual(['normal', 'resting', 'attention'].map((b) => `/admin/accounts?bucket=${b}`))
  expect(folds.reduce((n, a) => n + Number(/\d+/.exec(a.textContent ?? '')), 1)).toBe(50)
})

test.each([true, false])('the ring draws its lines at once; a reader who asks for less motion (%s) gets no dot that moves', async (reduce) => {
  const [line, dot] = [vi.fn(), vi.fn()]
  const pen = new Proxy({}, { get: (_, name) => (name === 'quadraticCurveTo' ? line : name === 'arc' ? dot : () => undefined), set: () => true })
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(pen as never)
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(954)
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(225)
  vi.stubGlobal('matchMedia', (media: string) => ({ matches: reduce && media === '(prefers-reduced-motion: reduce)', media, addEventListener() {}, removeEventListener() {} }))
  const { open, send } = feed()
  await mountApp('/', { liveStream: open })
  await settled()
  await send([{ project: 'alpha', model: 'glm-5.3', account: 'glm-main', attempting: 3, streaming: 2 }])
  await waitFor(() => expect(line).toHaveBeenCalled())
  await act(async () => void (await new Promise((done) => setTimeout(done, 60))))
  expect(dot.mock.calls.length > 0).toBe(!reduce)
})

const mine = (project: string | null, model: string, key_id: string, over: object = { attempting: 1 }) => ({ project, model, key_id, ...over })

test('the bar of a member is one line until they call, opens at once, and closes after thirty quiet seconds', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  const pass = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)))
  const { open, send } = feed()
  await mountApp('/my', { myLiveStream: open }, MEMBER_CAPABILITIES)
  await settled()
  expect(live().textContent).toBe('正在连接实时流量')
  await send([])
  expect(live().textContent).toBe('我当前无在途请求')
  const calling = [mine('beta', 'glm-5.3', 'k', { attempting: 2, streaming: 1, retrying: 1 })]
  await send(calling, { recent: { ...RECENT, window_s: 0 } })
  expect(live().querySelector('.my-stream__line')?.textContent).toBe('我的实时请求在途 2排队 0流式输出 1其中 1 个正在重试')
  await send(calling, { recent: { ...RECENT, ended: 4, recovered: 1 } })
  expect(live().querySelector('.my-stream__line')?.textContent).toBe('我的实时请求在途 2排队 0流式输出 1其中 1 个正在重试最近 10 秒：完成 4，救回 1')
  expect([labels('项目'), labels('模型')]).toEqual([['beta'], ['glm-5.3']])
  await send([])
  await pass(20_000)
  await send([mine('beta', 'glm-5.3', 'k', { pulse: { started: 1, ended: 1 } })], { pulse: { ...PULSE, started: 1, ended: 1 } })
  await pass(1_000)
  await send([])
  await pass(20_000)
  await send([])
  await pass(8_000)
  expect(shapes('项目')).toEqual(['idle'])
  await pass(3_000)
  expect(live().textContent).toBe('我当前无在途请求')
})

test('the bar of a member names their projects, models and keys, five of each, and nothing of accounts or of others', async () => {
  const { open, send } = feed()
  const world = createWorld({ me: 'usr_lin' })
  const [{ keys }, { sources }] = [await world.myKeys({ include_archived: false }), await world.mySources()]
  await mountApp('/my', { myLiveStream: open }, MEMBER_CAPABILITIES)
  await settled()
  await send([mine('beta', 'MiniMax-M3', keys[0].id), mine('beta', 'deepseek-v4-pro', keys[1].id, { attempting: 3 }), mine('beta', 'deepseek-v4-pro', 'key_gone', { waiting: 1 }), mine(null, 'glm-5.3', keys[0].id)])
  expect(labels('模型')).toEqual(['deepseek-v4-pro', 'glm-5.3', 'MiniMax-M3 恢复中'])
  expect(shapes('模型')).toEqual(['normal', 'normal', 'cooling'])
  expect([...nodes('项目'), nodes('模型')[0]].map((a) => a.getAttribute('href'))).toEqual(['/admin/my/calls?result=running&project=beta', '/admin/my/calls?result=running&project=none', '/admin/my/calls?result=running&model=deepseek-v4-pro'])
  fireEvent.focus(nodes('项目')[0])
  const card = (await screen.findAllByText('在途按 Key', { exact: false }))[0].closest('.lcard') as HTMLElement
  expect(card.textContent).toContain(`在途按 Key：${keys[1].name} 3、${keys[0].name} 1、其他 Key 1`)
  const words = `${live().textContent}${live().innerHTML}${card.textContent}`
  expect(words).not.toMatch(/账号|account/)
  for (const { id } of sources) expect(words).not.toContain(id)
  await send(Array.from({ length: 7 }, (_, i) => mine(i === 0 ? '+' : `p${i}`, i === 0 ? '+' : `m${i}`, 'k')))
  expect([labels('项目').at(-1), labels('模型').at(-1)]).toEqual(['其余 4 个项目', '其余 5 个模型'])
  expect([nodes('项目').length, nodes('模型').length]).toEqual([6, 6])
  for (const side of ['项目', '模型']) {
    expect(labels(side), side).toContain('+')
    expect(new Set(nodes(side).map((a) => a.closest('li')?.style.top)).size, side).toBe(6)
  }
  expect(nodes('项目').at(-1)?.getAttribute('href')).toBe('/admin/my/projects')
  for (const route of ['status', 'accounts', 'calls', 'callsStats', 'liveStream']) expect(asked[route] ?? [], route).toEqual([])
  expect(where()).toBe('/admin/my')
})

test('a member whose stream is lost reads how many of their calls run, from their own list, with no ring', async () => {
  const { total } = await createWorld({ me: 'usr_lin' }).myCalls({ segment: 'running', limit: 1 })
  for (const [status, code, words] of [[503, 'live_unavailable', '实时连接暂停，正在重连'], [403, 'permission_denied', '没有查看实时流量的权限']] as const) {
    await mountApp('/my', { myLiveStream: refusing(status, code) }, MEMBER_CAPABILITIES)
    await settled()
    await waitFor(() => expect(live().textContent).toBe(`我的进行中 ${total}${words} · 数字每 15 秒更新`))
    expect(queries('myCalls')).toContainEqual(expect.objectContaining({ segment: 'running' }))
    expect(live().querySelector('.lring')).toBeNull()
    await leaveApp()
  }
  await mountApp('/my', {}, without(MEMBER_CAPABILITIES, 'calls.read_own'))
  await settled()
  expect(within(main()).queryByRole('region', { name: '我的实时请求' })).toBeNull()
  expect(asked.myLiveStream).toBeUndefined()
})
