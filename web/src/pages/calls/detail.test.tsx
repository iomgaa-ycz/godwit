import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallDetail } from '../../data/api'
import { callAnswer } from '../../mock/contract/calls'
import { router } from '../../app/router'
import { entries, leaveApp, main, mountApp, queries, search, settled, where } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const PROCESS = callAnswer('100000').process_start
const call = (over: Partial<CallDetail> = {}) => async () => ({ ...callAnswer('100007'), ...over })
const asks = () => queries('call') as unknown as string[]

test('a call opens by its id, and the page rewrites the address once with the process start the record gave', async () => {
  await mountApp('/calls/100007')
  await settled()
  await waitFor(() => expect(search()).toMatchObject({ process: PROCESS }))
  expect(entries()).toBe(1)
  expect(asks()[0]).toBe('100007')
})

test('an address with a process start asks for that exact process, character for character', async () => {
  await mountApp(`/calls/100007?process=${PROCESS}`)
  await settled()
  expect(asks()[0]).toBe(`100007@${PROCESS}`)
})

test('a process key that is present but empty or "null" is refused locally and nothing is asked', async () => {
  for (const path of ['/calls/100007?process=', '/calls/100007?process=null', '/calls/100007?process=2026-12-16T01:00:00.123Z']) {
    await mountApp(path)
    expect(await screen.findByText('链接里的进程标识无效')).toBeTruthy()
    expect(asks(), path).toEqual([])
    expect(search(), path).toHaveProperty('process')
    expect(entries(), path).toBe(1)
    await leaveApp()
  }
})

test('a first empty process key is refused and a first valid one is used, whatever follows', async () => {
  await mountApp(`/calls/100007?process=&process=${PROCESS}`)
  expect(await screen.findByText('链接里的进程标识无效')).toBeTruthy()
  expect(asks()).toEqual([])
  await leaveApp()
  await mountApp(`/calls/100007?process=${PROCESS}&process=`)
  await settled()
  expect(asks()[0]).toBe(`100007@${PROCESS}`)
})

test('a call id that is not digits is refused locally', async () => {
  await mountApp('/calls/abc')
  expect(await screen.findByText('调用 ID 只含数字')).toBeTruthy()
  expect(asks()).toEqual([])
})

test('a call the gateway does not know says so and is asked for once', async () => {
  await mountApp('/calls/999999')
  await settled()
  await waitFor(() => expect(main().textContent).toMatch(/没找到|不存在|没有这次调用/))
  expect(asks()).toHaveLength(1)
})

test('the upstream error shown is the one of the highest sequence number, as plain text and whole', async () => {
  const base = callAnswer('100007').attempt_records?.[0]
  if (!base) throw new Error('the sample call has no attempts')
  const markup = '<b>bold</b> <script>x</script> &amp; ' + 'z'.repeat(400)
  await mountApp('/calls/100007', { call: call({ attempt_records: [{ ...base, seq: 3, end: 'failure', error: markup }, { ...base, seq: 1, end: 'failure', error: 'first' }, { ...base, seq: 2, end: 'failure', error: 'second' }] }) })
  await settled()
  const shown = main().querySelector('.calls-code')
  expect(shown?.textContent).toBe(markup)
  expect(main().querySelector('script')).toBeNull()
  expect(main().querySelector('b')).toBeNull()
})

test('no upstream error is shown when the last attempt got none', async () => {
  const base = callAnswer('100007').attempt_records?.[0]
  if (!base) throw new Error('the sample call has no attempts')
  await mountApp('/calls/100007', { call: call({ attempt_records: [{ ...base, seq: 1, end: 'failure', error: 'early' }, { ...base, seq: 2, end: 'failure', error: null }] }) })
  await settled()
  expect(main().textContent).not.toContain('上游的错误')
})

test('the deadline is told as the record has it: three kinds of missing seconds read differently, and none borrows a default', async () => {
  const texts: string[] = []
  for (const [deadline_s, deadline_source] of [[null, 'policy'], [null, 'kind'], [null, null], [null, 'header']] as const) {
    await mountApp('/calls/100007', { call: call({ deadline_s, deadline_source, policy: null, policy_source: null }) })
    await settled()
    texts.push((main().querySelector('.calls-why li:nth-child(2)') as HTMLElement).textContent ?? '')
    await leaveApp()
  }
  expect(texts[0]).toContain('明确没有截止时间')
  expect(texts[1]).toContain('按调用类型的默认')
  expect(texts[2]).toBe('截止时间未记录')
  expect(texts[3]).toContain('请求头')
  expect(new Set(texts).size).toBe(4)
})

test('a deadline with a length says where it came from behind its words', async () => {
  for (const [deadline_source, from] of [['header', '来源：请求头'], ['project', '来源：项目'], [null, '来源：不详']] as const) {
    await mountApp('/calls/100007', { call: call({ deadline_s: 3600, deadline_source }) })
    await settled()
    fireEvent.click(within(main()).getByRole('button', { name: '截止时间 1 小时' }))
    expect(screen.getByRole('dialog').textContent, String(deadline_source)).toBe(from)
    await leaveApp()
  }
})

test('the policy of the record is shown as recorded, and a missing one is said to be unrecorded', async () => {
  await mountApp('/calls/100007', { call: call({ policy: null, policy_source: null }) })
  await settled()
  const policy = [...main().querySelectorAll('.summary__item')].find((el) => el.querySelector('dt')?.textContent === '失败模式')
  expect(policy?.querySelector('dd')?.textContent).toBe('未记录')
})

test.each([
  ['openai-chat', 'OpenAI Chat', false],
  ['typesafe-systemone', 'typesafe-systemone', true],
])('the entry %s is named %s: an entry without a name here shows its identifier', async (ingress, shown, mono) => {
  await mountApp('/calls/100007', { call: call({ ingress }) })
  await settled()
  expect(within(main()).getByText(shown).classList.contains('mono')).toBe(mono)
})

test('what the record left out is reported even when the summaries are missing', async () => {
  await mountApp('/calls/100007', { call: call({ summaries: null, omitted_attempts: 4, omitted_waits: 0, omitted_skips: 2 }) })
  await settled()
  expect(main().textContent).toContain('另有 4 次尝试、0 次等待、2 次跳过没有保留明细')
})

test('a call without detail says so and has no timeline', async () => {
  await mountApp('/calls/100007', { call: call({ detail_available: false, attempt_path: null }) })
  await settled()
  expect(main().textContent).toContain('这次调用的过程明细不可得')
})

test('the received tab holds the reason code', async () => {
  await mountApp(`/calls/100007?process=${PROCESS}&tab=received`)
  await settled()
  expect(screen.getByText('原因码')).toBeTruthy()
})

test('the received tab tells the stream, the error body, the release time and the headers sent, each as the record has it', async () => {
  await mountApp(`/calls/100007?process=${PROCESS}&tab=received`, { call: call({ stream: true, upstream_error_body: false, released_at: '2026-12-16T01:00:05.000Z', sent_headers: { 'X-Godwit-Account': 'glm-main' }, keepalives: 3, retry_after_s: 7 }) })
  await settled()
  const text = main().textContent ?? ''
  expect([...main().querySelectorAll('.calls-hdrs > div > *')].map((el) => el.textContent)).toEqual(['X-Godwit-Account', 'glm-main'])
  expect(text).toContain('等待期间发了 3 个空事件')
  expect(text).toContain('建议 7 秒后重试')
  expect(text).toContain('流式是')
})

test('the raw tab holds the record as it came', async () => {
  await mountApp(`/calls/100007?process=${PROCESS}&tab=raw`)
  await settled()
  await waitFor(() => expect(main().querySelector('.calls-raw')).not.toBeNull())
  expect(JSON.parse(main().querySelector('.calls-raw')?.textContent ?? '{}')).toMatchObject({ id: '100007', process_start: PROCESS })
})

test('the process page shows no reason code', async () => {
  await mountApp('/calls/100007')
  await settled()
  expect(screen.queryByText('原因码')).toBeNull()
})

test('a running call has no end and no event area', async () => {
  await mountApp('/calls/100081')
  await settled()
  expect(main().textContent).toContain('进行中')
  expect(main().textContent).not.toMatch(/events|事件/)
  expect(where()).toContain('/calls/100081')
})

const ids = Array.from({ length: 120 }, (_, i) => String(100_000 + i))
const answers = ids.flatMap((id) => {
  try {
    return [callAnswer(id)]
  } catch {
    return []
  }
})
const withBrief = answers.find((a) => a.summaries !== null && a.ended_at !== null)
const single = answers.find((a) => a.attempt_path?.length === 1 && a.attempt_path[0].kind === 'attempt' && a.attempt_path[0].count === 1 && a.attempt_records?.length === 1)

const tally = async (title: string): Promise<HTMLElement> => (await screen.findByText(title)).closest('section') as HTMLElement
const whole: Partial<CallDetail> = { detail_available: true, summaries: null, omitted_attempts: 0, omitted_waits: 0, omitted_skips: 0 }

test('the exact tallies are one line with a button that shows the five numbers of the record; a record without them says so on that line', async () => {
  const stats = { failed_attempts: 7, blocked_failures: 5, switches: 3, queued_ms: 2_000, waited_ms: 61_000 }
  await mountApp('/calls/100007', { call: call({ ...whole, stats }) })
  const panel = await tally('精确统计')
  expect([panel.textContent, panel.classList.contains('is-collapsed')]).toEqual(['精确统计展开', true])
  fireEvent.click(within(panel).getByRole('button', { name: '展开' }))
  expect(panel.textContent).toMatch(/失败的尝试7.*被挡下的失败5.*换账号3.*排队2 秒.*等上游1 分/)
  fireEvent.click(within(panel).getByRole('button', { name: '收起' }))
  expect(panel.textContent).toBe('精确统计展开')
  await leaveApp()
  await mountApp('/calls/100007', { call: call({ ...whole, stats: null }) })
  expect((await tally('精确统计')).textContent).toBe('精确统计这条记录没有精确统计')
})

test('where the path leaves steps out, only the tallies count them all, and they stand open', async () => {
  for (const over of [{ omitted_waits: 2 }, { detail_available: false, attempt_path: null }]) {
    await mountApp('/calls/100007', { call: call({ ...whole, ...over }) })
    expect((await tally('精确统计')).querySelector('dl'), JSON.stringify(over)).not.toBeNull()
    await leaveApp()
  }
})

test('a call in flight shows its blocked failures as unknown in the tallies', async () => {
  await mountApp('/calls/100007', { call: call({ ...whole, omitted_waits: 1, stats: { failed_attempts: 1, blocked_failures: null, switches: 0, queued_ms: 0, waited_ms: 0 } }) })
  expect((await tally('精确统计')).textContent).toContain('被挡下的失败不详')
})

test('the brief of what was left out is shown when the record has summaries, and only that block goes when it has none', async () => {
  expect(withBrief).toBeDefined()
  await mountApp('/calls/100007', { call: call({ summaries: withBrief?.summaries ?? null, omitted_attempts: 0, omitted_waits: 0, omitted_skips: 0 }) })
  expect((await tally('省略项简报')).textContent).toMatch(/尝试.*次，1 组.*等待1 次，共 1.5 秒.*跳过2.*看门狗触发0/)
  await leaveApp()
  await mountApp('/calls/100007', { call: call({ summaries: null, omitted_attempts: 3, omitted_waits: 0, omitted_skips: 0 }) })
  await screen.findByText('精确统计')
  expect(screen.queryByText('省略项简报')).toBeNull()
  expect(main().textContent).toContain('另有 3 次尝试')
})

test('a single attempt carries its three own durations; an answer sent whole has no first token, and a missing first event is not drawn', async () => {
  expect(single).toBeDefined()
  const rec = single?.attempt_records?.[0]
  await mountApp(`/calls/${single?.id}`, { call: async () => ({ ...(single as CallDetail), attempt_records: [{ ...(rec as NonNullable<typeof rec>), admission_wait_ms: 1_200, first_event_ms: 640, generation_ms: 3_000 }] }) })
  const times = () => [...main().querySelectorAll('.calls-kv > div')].find((el) => el.querySelector('dt')?.textContent === '各段用时')?.querySelector('dd')?.textContent
  await waitFor(() => expect(times()).toBe('排队 1.2 秒 · 首字 640 ms · 生成 3 秒'))
  await leaveApp()
  await mountApp(`/calls/${single?.id}`, { call: async () => ({ ...(single as CallDetail), attempt_records: [{ ...(rec as NonNullable<typeof rec>), admission_wait_ms: 0, first_event_ms: 640, generation_ms: 0 }] }) })
  await waitFor(() => expect(times()).toBe('回答 640 ms'))
  await leaveApp()
  await mountApp(`/calls/${single?.id}`, { call: async () => ({ ...(single as CallDetail), attempt_records: [{ ...(rec as NonNullable<typeof rec>), admission_wait_ms: 0, first_event_ms: null, generation_ms: 3_000 }] }) })
  await waitFor(() => expect(times()).toBe('生成 3 秒'))
})

test('a run of merged attempts draws no duration label of its own', async () => {
  const path = single?.attempt_path ?? []
  await mountApp(`/calls/${single?.id}`, { call: async () => ({ ...(single as CallDetail), attempt_path: path.map((p) => (p.kind === 'attempt' ? { ...p, count: 3 } : p)) }) })
  await waitFor(() => expect(main().textContent).toContain('3 次相同的尝试'))
  expect(main().textContent).not.toMatch(/首字|生成 \d/)
})

test('a synthetic wait with no length yet says it is in progress', async () => {
  const base = callAnswer('100007')
  const wait = { kind: 'wait' as const, stage: 'admission' as const, account: base.account, start: base.started_at, duration_ms: null }
  await mountApp('/calls/100007', { call: call({ attempt_path: [wait] }) })
  await waitFor(() => expect(main().textContent).toMatch(/排队等位 · 进行中/))
  expect(main().textContent).not.toContain('时长不详')
})

const outcome = async (): Promise<HTMLElement> => waitFor(() => expect(main().querySelector('.outcome')).not.toBeNull()).then(() => main().querySelector('.outcome') as HTMLElement)

test('an undetermined call carries the hint, and a recovered one does not', async () => {
  await mountApp('/calls/100007', { call: call({ segment: 'undetermined' }) })
  expect((await outcome()).title).toBe('升级前写入的记录无法判定是否重试救回')
  await leaveApp()
  await mountApp('/calls/100007', { call: call({ segment: 'recovered' }) })
  expect((await outcome()).title).toBe('')
})

test('a call that was not recovered says why from its reason, else its outcome, else its stop', async () => {
  const lost = (over: Partial<CallDetail>) => call({ segment: 'not_recovered', reason: null, outcome: 'exhausted', stop: null, ...over })
  const cases: [Partial<CallDetail>, string][] = [
    [{ reason: 'no_sources' }, '没救回来 · 没等到空位'],
    [{ outcome: 'deadline_exceeded' }, '没救回来 · 截止时间到'],
    [{ stop: 'round_limit' }, '没救回来 · 重试到上限'],
    [{}, '没救回来'],
  ]
  for (const [over, text] of cases) {
    await mountApp('/calls/100007', { call: lost(over) })
    expect((await outcome()).textContent?.replace(/\s/g, ' '), JSON.stringify(over)).toBe(text)
    await leaveApp()
  }
})

test('the line under a lost call says why it stopped only when that adds to its headline', async () => {
  const cases: [Partial<CallDetail>, string[]][] = [
    [{ outcome: 'deadline_exceeded', stop: 'deadline' }, ['截止时间 1 小时']],
    [{ outcome: 'stalled', stop: 'stalled' }, ['截止时间 1 小时']],
    [{ outcome: 'exhausted', reason: 'no_sources', stop: 'admission_full' }, ['账号都没有空位', '截止时间 1 小时']],
    [{ outcome: 'exhausted', reason: 'no_sources', stop: 'deadline' }, ['截止时间到了', '截止时间 1 小时']],
  ]
  for (const [over, lines] of cases) {
    await mountApp('/calls/100007', { call: call({ segment: 'not_recovered', reason: null, deadline_s: 3600, deadline_source: 'header', ...over }) })
    await settled()
    expect([...main().querySelectorAll('.calls-why > li')].map((x) => x.textContent), JSON.stringify(over)).toEqual(lines)
    await leaveApp()
  }
})

test('a refused call says which refusal it was, and one without a known code only that the gateway refused it', async () => {
  const cases: [string | null, string][] = [
    ['project_required', '网关拒绝了这个调用：没带项目名'],
    ['project_not_allowed', '网关拒绝了这个调用：报了这个 key 不许报的项目'],
    ['project_full', '网关拒绝了这个调用：项目的并发到了上限'],
    ['model_not_found', '网关拒绝了这个调用：没有账号提供这个模型'],
    ['model_not_allowed', '网关拒绝了这个调用：这个项目不许用这个模型'],
    ['policy_not_allowed', '网关拒绝了这个调用：没有它指定的失败模式，或这个模型不许用'],
    ['budget_exceeded', '网关拒绝了这个调用：团队额度已用满'],
    ['model_unpriced', '网关拒绝了这个调用：有按金额计的团队额度，而这个模型此刻算不出参考花费'],
    ['budget_log_unwritable', '网关拒绝了这个调用：团队额度的计数暂时写不进磁盘'],
    ['a_code_of_later', '网关拒绝了这个调用，没有发给上游'],
    [null, '网关拒绝了这个调用，没有发给上游'],
  ]
  for (const [code, text] of cases) {
    await mountApp('/calls/100007', { call: call({ segment: 'other', outcome: 'refused', reason: null, stop: 'refused', code, attempt_records: [], waits: [], skips: [] }) })
    await settled()
    expect(main().querySelector('.calls-why > li')?.textContent, String(code)).toBe(text)
    await leaveApp()
  }
})

test('moving to another call never shows the record of the call left behind while the new one is read', async () => {
  let release: (() => void) | undefined
  const gate = new Promise<void>((resolve) => { release = resolve })
  await mountApp('/calls/100007', {
    call: async (ref) => {
      if (ref.startsWith('100008')) await gate
      return callAnswer(ref.split('@')[0])
    },
  })
  await settled()
  expect(main().textContent).toContain('100007')
  await act(() => router.navigate({ to: '/calls/$id', params: { id: '100008' } } as never))
  expect(main().textContent).not.toContain('100007')
  release?.()
  await waitFor(() => expect(main().textContent).toContain('100008'))
})

test('moving to another process of the same call never shows the record of the process left behind', async () => {
  let release: (() => void) | undefined
  const gate = new Promise<void>((resolve) => { release = resolve })
  const other = `${PROCESS.slice(0, -2)}${PROCESS.endsWith('1Z') ? '2' : '1'}Z`
  expect(other).not.toBe(PROCESS)
  await mountApp(`/calls/100007?process=${PROCESS}`, {
    call: async (ref) => {
      const second = ref.endsWith(`@${other}`)
      if (second) await gate
      return { ...callAnswer('100007'), process_start: second ? other : PROCESS, model: second ? 'model-of-second' : 'model-of-first' }
    },
  })
  await settled()
  expect(main().textContent).toContain('model-of-first')
  await act(() => router.navigate({ to: '/calls/$id', params: { id: '100007' }, search: { process: other } } as never))
  expect(main().textContent).not.toContain('model-of-first')
  release?.()
  await waitFor(() => expect(main().textContent).toContain('model-of-second'))
})

test('the address rewritten with the process start keeps the record on screen while the exact process is read', async () => {
  let release: (() => void) | undefined
  const gate = new Promise<void>((resolve) => { release = resolve })
  await mountApp('/calls/100007', {
    call: async (ref) => {
      if (ref.includes('@')) await gate
      return callAnswer('100007')
    },
  })
  await settled()
  await waitFor(() => expect(search()).toMatchObject({ process: PROCESS }))
  await waitFor(() => expect(asks()).toContain(`100007@${PROCESS}`))
  expect(document.querySelector('.calls-detail')).not.toBeNull()
  release?.()
})

test('the tabs of a call are one group with a name of their own, not the name of the page', async () => {
  await mountApp('/calls/100007')
  await settled()
  const tabs = main().querySelector('[role="tablist"]')
  expect(tabs?.getAttribute('aria-label')).toBe('调用详情')
})

test('a tab pressed halfway down the page leaves the page where it is scrolled', async () => {
  const scrolled = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  try {
    await mountApp('/calls/100007')
    await settled()
    await waitFor(() => expect(search()).toMatchObject({ process: PROCESS }))
    scrolled.mockClear()
    for (const [name, tab] of [['调用方收到的', 'received'], ['原始记录', 'raw'], ['过程', undefined]] as const) {
      fireEvent.mouseDown(within(main()).getByRole('tab', { name }))
      await waitFor(() => expect(search().tab, name).toBe(tab))
      await settled()
      await act(() => new Promise((r) => setTimeout(r, 50)))
      expect(scrolled, name).not.toHaveBeenCalled()
    }
  } finally {
    scrolled.mockRestore()
  }
})

test('the title of the call page is a plain Sans title in every case, while the breadcrumb ID stays mono', async () => {
  const long = '9'.repeat(32)
  const failedRead = async () => Promise.reject({ code: 'ledger_failed', status: 503 })
  for (const [path, over] of [['/calls/100007', {}], [`/calls/${long}`, { call: async () => ({ ...callAnswer('100007'), id: long }) }], ['/calls/abc', {}], ['/calls/100007?process=null', {}], ['/calls/100007', { call: failedRead }]] as const) {
    await mountApp(path, over)
    await settled()
    const title = main().querySelector('.dhead__title')
    expect(title, path).not.toBeNull()
    expect(title?.classList.contains('mono'), path).toBe(false)
    expect(title?.querySelector('.mono'), path).toBeNull()
    expect(main().querySelector('.dhead__crumbs .mono, .crumbs .mono'), path).not.toBeNull()
    await leaveApp()
  }
})
