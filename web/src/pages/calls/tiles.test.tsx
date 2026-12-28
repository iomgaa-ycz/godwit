import '../../i18n'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallRow } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries, search } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()
const all = (await world.calls({ period: '7d', limit: 500 })).rows
const pick = (match: (r: CallRow) => boolean, n = 1): CallRow[] => all.filter(match).slice(0, n)
const running = (await world.calls({ segment: 'running', limit: 5 })).rows.slice(0, 1)
const tile = (name: RegExp) => within(main()).getByRole('link', { name })
const bars = () => [...main().querySelectorAll('.obars__col')].reduce((n, col) => n + Number(/(\d+)$/.exec(col.getAttribute('aria-label') ?? '')?.[1] ?? 0), 0)
const listed = () => main().querySelectorAll('tbody tr').length

/** The count the other outcomes share, and the lines of the menu it opens: words, count, chosen or not. */
const others = () => main().querySelector<HTMLButtonElement>('button.scount--rest')
const open = async () => {
  fireEvent.pointerDown(others() as HTMLElement, { button: 0, ctrlKey: false, pointerType: 'mouse' })
  return screen.findAllByRole('menuitemradio')
}
const said = (lines: HTMLElement[]) => lines.map((l) => [l.textContent, l.getAttribute('aria-checked')])
const lit = () => [...main().querySelectorAll('.scounts .is-on')].map((el) => el.textContent)

/** A ledger of exactly these ended rows and these running ones: every answer is counted from them, the way the gateway counts. */
function ledger(ended: CallRow[], now: CallRow[]) {
  const keep = (rows: CallRow[], q: Record<string, unknown>) => rows.filter((r) => (q.outcome === undefined || r.outcome === q.outcome) && (q.segment === undefined || q.segment === 'running' || r.segment === q.segment))
  return {
    calls: async (q: Record<string, unknown>) => {
      const rows = q.segment === 'running' ? now : keep(ended, q)
      return { ...(await world.calls(q as never)), rows, total: rows.length }
    },
    callsStats: async (q: Record<string, unknown>) => {
      const base = await world.callsStats({ ...q, outcome: undefined, segment: undefined } as never)
      if (q.dimension !== undefined) return { ...base, groups: [] }
      const rows = keep(ended, q)
      const segments = { first_try: 0, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 }
      const outcomes: Record<string, number> = {}
      for (const r of rows) {
        if (r.segment) segments[r.segment]++
        if (r.outcome) outcomes[r.outcome] = (outcomes[r.outcome] ?? 0) + 1
      }
      const bucket = { ...base.buckets[0], calls: rows.length, segments }
      return { ...base, total: { ...base.total, calls: rows.length, segments, outcomes }, buckets: rows.length > 0 ? [bucket] : [] }
    },
  }
}

const refused = pick((r) => r.outcome === 'refused')
const ended = (outcome: CallRow['outcome'], from: number, n: number) => all.filter((r) => r.outcome === 'success' && r.segment === 'first_try').slice(from, from + n).map((r): CallRow => ({ ...r, outcome, segment: 'other' }))
const cancelled = ended('canceled', 0, 2)
const rejected = ended('request_rejected', 2, 3)
const lost = pick((r) => r.segment === 'not_recovered')
const good = pick((r) => r.segment === 'first_try', 2)

test('the title counts and the chart are counted at one moment: the refused tile narrows the chart and the list, never the title', async () => {
  await mountApp('/calls', ledger([...refused, ...cancelled], []) as never)
  await waitFor(() => expect(listed()).toBe(3))
  expect(tile(/^全部/).textContent).toContain('3')
  expect(tile(/^被拒/).textContent).toContain('1')
  await waitFor(() => expect(bars()).toBe(2))
  expect(main().querySelector('.legend')?.textContent).toContain('其他结局')
  expect(others()?.textContent, 'the two cancelled calls complete the total; the refused one has a count of its own').toBe('其他结局2')

  fireEvent.click(tile(/^被拒/))
  await waitFor(() => expect(listed()).toBe(1))
  await waitFor(() => expect(bars()).toBe(1))
  expect(search()).toMatchObject({ outcome: 'refused' })
  expect(tile(/^全部/).textContent).toContain('3')
  expect(tile(/^被拒/).textContent).toContain('1')
  expect(tile(/^被拒/).classList.contains('is-on')).toBe(true)

  fireEvent.click(tile(/^全部/))
  await waitFor(() => expect(listed()).toBe(3))
  await waitFor(() => expect(bars()).toBe(2))
  expect(search()).not.toHaveProperty('outcome')
  expect(tile(/^全部/).classList.contains('is-on')).toBe(true)
})

test('switching tiles one after another resets the whole result slot each time: refused, succeeded, refused, running, all', async () => {
  await mountApp('/calls', ledger([...refused, ...good, ...lost], running) as never)
  const ended = refused.length + good.length + lost.length
  await waitFor(() => expect(listed()).toBe(ended))
  const step = async (name: RegExp, want: { search: Record<string, unknown>; absent: string[]; rows: number; bars: number | null; lit: RegExp }) => {
    fireEvent.click(tile(name))
    await waitFor(() => expect(listed()).toBe(want.rows))
    expect(search()).toMatchObject(want.search)
    for (const key of want.absent) expect(search(), String(name)).not.toHaveProperty(key)
    if (want.bars === null) expect(main().querySelector('.obars')).toBeNull()
    else await waitFor(() => expect(bars()).toBe(want.bars))
    expect(tile(want.lit).classList.contains('is-on')).toBe(true)
    expect(main().querySelectorAll('.cstat .is-on, .is-on[href]').length).toBe(1)
    expect(tile(/^全部/).textContent).toContain(String(ended))
    expect(tile(/^被拒/).textContent).toContain(String(refused.length))
  }
  await step(/^被拒/, { search: { outcome: 'refused' }, absent: ['result'], rows: refused.length, bars: refused.length, lit: /^被拒/ })
  await step(/^首次即成功/, { search: { result: 'first_try' }, absent: ['outcome'], rows: good.length, bars: good.length, lit: /^首次即成功/ })
  await step(/^被拒/, { search: { outcome: 'refused' }, absent: ['result'], rows: refused.length, bars: refused.length, lit: /^被拒/ })
  await step(/^进行中/, { search: { result: 'running' }, absent: ['outcome', 'code'], rows: running.length, bars: null, lit: /^进行中/ })
  await step(/^全部/, { search: {}, absent: ['result', 'outcome'], rows: ended, bars: ended - refused.length, lit: /^全部/ })
})

test('the other outcomes share one count that opens them, each with its own; a choice narrows the list and the chart, lights that count alone, and 全部 takes it back', async () => {
  await mountApp('/calls', ledger([...refused, ...cancelled, ...rejected, ...good], []) as never)
  await waitFor(() => expect(listed()).toBe(8))
  expect([others()?.textContent, others()?.getAttribute('aria-haspopup'), lit()]).toEqual(['其他结局5', 'menu', ['全部8']])
  const asked = queries('callsStats').length
  const lines = await open()
  expect(screen.getByRole('menu').textContent).toMatch(/^按具体结局筛选/)
  expect(said(lines), 'only what there is, and nothing refused').toEqual([['调用方取消2', 'false'], ['上游拒绝3', 'false']])
  expect(queries('callsStats'), 'the menu asks for nothing').toHaveLength(asked)
  fireEvent.click(lines[1])
  await waitFor(() => expect(listed()).toBe(3))
  await waitFor(() => expect(bars()).toBe(3))
  expect(search()).toEqual({ outcome: 'request_rejected' })
  expect([lit(), others()?.getAttribute('aria-current')]).toEqual([['其他结局5'], 'true'])
  expect(main().querySelector('.fpill.is-on')?.textContent).toBe('结局上游拒绝')
  expect(tile(/^全部/).textContent).toBe('全部8')
  expect(said(await open())).toEqual([['调用方取消2', 'false'], ['上游拒绝3', 'true']])
  fireEvent.click(screen.getAllByRole('menuitemradio')[0])
  await waitFor(() => expect(listed()).toBe(2))
  expect(search()).toEqual({ outcome: 'canceled' })
  fireEvent.click(tile(/^全部/))
  await waitFor(() => expect(listed()).toBe(8))
  expect([search(), lit(), others()?.hasAttribute('aria-current')]).toEqual([{}, ['全部8'], false])
})

test('a choice in the menu keeps the window and the other filters, and leaves the running calls, a code and the view by reason', async () => {
  for (const address of ['?project=alpha&period=24h&result=running&phase=queued', '?project=alpha&period=24h&outcome=refused&code=project_required&page=3', '?project=alpha&period=24h&result=not_recovered&group=1']) {
    await mountApp(`/calls${address}`, ledger([...cancelled, ...good], running) as never)
    await waitFor(() => expect(others()).not.toBeNull())
    expect(others()?.classList.contains('is-on'), address).toBe(false)
    fireEvent.click((await open())[0])
    await waitFor(() => expect(search(), address).toEqual({ project: 'alpha', period: '24h', outcome: 'canceled' }))
    await waitFor(() => expect(lit()).toEqual(['其他结局2']))
    await leaveApp()
  }
})

test('the link to the running calls leaves the view by reason, as their count does: it opens their list, and nothing says that no call was lost', async () => {
  const base = ledger([...lost, ...good], running)
  const callsStats = async (q: Record<string, unknown>) => {
    const answer = await base.callsStats(q)
    return q.dimension === 'code' ? { ...answer, groups: [{ ...answer.total, key: 'retry_exhausted', calls: lost.length, buckets: [] }] } : answer
  }
  await mountApp('/calls?result=not_recovered&group=1', { ...base, callsStats } as never)
  const link = await within(main()).findByRole('link', { name: '查看进行中' })
  await waitFor(() => expect(main().querySelectorAll('a.lgroup')).toHaveLength(1))
  expect([lit(), main().querySelector('tbody'), main().querySelector('.empty-line')]).toEqual([['没救回来1'], null, null])
  fireEvent.click(link)
  await waitFor(() => expect(search()).toEqual({ result: 'running' }))
  await waitFor(() => expect(listed()).toBe(running.length))
  expect([lit(), screen.getByRole('radio', { name: '逐条' }).getAttribute('aria-checked')]).toEqual([['进行中1'], 'true'])
  expect(main().textContent).not.toContain('这段时间没有没救回来的调用')
})

test('the count is there only for an outcome some call had or the address names, and says a dash until it is read', async () => {
  await mountApp('/calls', ledger([...refused, ...good], []) as never)
  await waitFor(() => expect(listed()).toBe(3))
  expect(others()).toBeNull()
  await leaveApp()
  await mountApp('/calls?outcome=internal_error', ledger([...cancelled], []) as never)
  await waitFor(() => expect(others()?.textContent).toBe('其他结局2'))
  expect([lit(), said(await open())]).toEqual([['其他结局2'], [['调用方取消2', 'false'], ['内部错误0', 'true']]])
  await leaveApp()
  await mountApp('/calls?outcome=canceled', { ...ledger([], []), callsStats: () => new Promise(() => {}) } as never)
  await waitFor(() => expect(others()?.textContent).toBe('其他结局—'))
  expect(said(await open())).toEqual([['调用方取消—', 'true']])
})

test('不可判定 has a count where there are some or it is chosen, never a zero', async () => {
  const names = () => [...main().querySelectorAll('.scounts .scount__label')].map((el) => el.textContent)
  const unknown = ended('success', 0, 1).map((r): CallRow => ({ ...r, segment: 'undetermined' }))
  await mountApp('/calls', ledger(good, []) as never)
  await waitFor(() => expect(listed()).toBe(2))
  expect(names()).toEqual(['全部', '首次即成功', '救回', '没救回来', '被拒', '进行中'])
  await leaveApp()
  await mountApp('/calls', ledger([...good, ...unknown], []) as never)
  await waitFor(() => expect(listed()).toBe(3))
  expect(names()).toEqual(['全部', '首次即成功', '救回', '不可判定', '没救回来', '被拒', '进行中'])
  await leaveApp()
  await mountApp('/calls?result=undetermined', ledger(good, []) as never)
  await waitFor(() => expect(tile(/^不可判定/).classList.contains('is-on')).toBe(true))
  expect(tile(/^不可判定/).textContent).toBe('不可判定0')
})
