import i18n from '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallDetail } from '../../data'
import { injectBackend } from '../../data/backend'
import { backend as fake } from '../../data/fake'
import { ensureSession } from '../../data/session'
import { createWorld } from '../../mock/contract/world'
import { ProcessTags } from '../data/Process'
import { TooltipProvider } from '../ui/tooltip'
import { RescueDrawerHost } from './RescueDrawer'
import { closeRescueDrawer, openRescueDrawer } from './rescueHost'

afterEach(async () => {
  closeRescueDrawer()
  cleanup()
  injectBackend(null)
  vi.restoreAllMocks()
  if (i18n.language !== 'zh-CN') await i18n.changeLanguage('zh-CN')
})

const world = createWorld()
const sample = await world.call('100007')

async function mountWithCall(detail: CallDetail) {
  injectBackend({ ...fake, ...world, call: async () => detail })
  await ensureSession('/')
  const root = createRootRoute({
    component: () => (
      <>
        <button
          type="button"
          onClick={(e) =>
            openRescueDrawer({
              id: detail.id,
              processStart: detail.process_start,
              model: detail.model ?? undefined,
              project: detail.project,
              sourceEl: e.currentTarget,
            })
          }
        >
          打开抽屉
        </button>
        <ProcessTags call={detail} />
        <RescueDrawerHost />
        <Outlet />
      </>
    ),
  })
  const index = createRoute({ getParentRoute: () => root, path: '/', component: () => null })
  const callRoute = createRoute({ getParentRoute: () => root, path: '/calls/$id', component: () => null })
  const router = createRouter({
    routeTree: root.addChildren([index, callRoute]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await act(() => router.load())
  const trigger = await screen.findByRole('button', { name: '打开抽屉' })
  trigger.focus()
  fireEvent.click(trigger)
  const dialog = await screen.findByRole('dialog')
  await waitFor(() => expect(dialog.querySelectorAll('.rescue-step')).toHaveLength(3))
  return { dialog, trigger }
}

test('RescueDrawer classifies all 7 outcomes and running phases cleanly without leaking raw codes', async () => {
  const cases: Array<{
    name: string
    patch: Partial<CallDetail>
    wantStep3: string
    forbidStep3: RegExp
    wantTone: 'ok' | 'bad' | 'neutral'
    wantStep1Detail?: string
    wantStep2Detail?: string
  }> = [
    {
      name: 'running-queued',
      patch: { outcome: null, segment: null, phase: 'queued', code: null, reason: null, stop: null, status: null, attempt_records: [] },
      wantStep3: '进行中 · 排队中',
      forbidStep3: /未救回|queued|failed/,
      wantTone: 'neutral',
    },
    {
      name: 'running-waiting-after-failed-first-attempt',
      patch: {
        outcome: null,
        segment: null,
        phase: 'waiting',
        code: null,
        reason: null,
        stop: null,
        status: null,
        attempt_records: [{ ...(sample.attempt_records ?? [])[0], account: 'glm-spare', status: 503, category: 'transient', next: 'new_round' }],
      },
      wantStep3: '进行中 · 在等',
      forbidStep3: /未救回|waiting|failed/,
      wantTone: 'neutral',
      wantStep1Detail: '等待后续尝试',
    },
    {
      name: 'running-detail-unavailable',
      patch: {
        outcome: null,
        segment: null,
        phase: 'attempting',
        detail_available: false,
        attempt_records: [],
        attempts: 3,
        switches: 2,
        code: null,
        reason: null,
        stop: null,
        status: null,
      },
      wantStep3: '进行中 · 等待上游回答',
      forbidStep3: /未救回|attempting|failed/,
      wantTone: 'neutral',
      wantStep1Detail: '已发往上游（未记录逐次账号明细）',
    },
    {
      name: 'running-attempting',
      patch: { outcome: null, segment: null, phase: 'attempting', code: null, reason: null, stop: null, status: null },
      wantStep3: '进行中 · 等待上游回答',
      forbidStep3: /未救回|attempting|failed/,
      wantTone: 'neutral',
    },
    {
      name: 'refused',
      patch: { outcome: 'refused', segment: 'other', code: 'project_not_allowed', reason: null, stop: null, attempt_records: [], attempts: 0, switches: 0, waits: [], queued_ms: 0, waited_ms: 0 },
      wantStep3: '被拒',
      forbidStep3: /未救回/,
      wantTone: 'neutral',
      wantStep2Detail: '未进入上游路由',
    },
    {
      name: 'canceled',
      patch: { outcome: 'canceled', segment: 'other', code: null, reason: null, stop: null },
      wantStep3: '其他结局',
      forbidStep3: /未救回/,
      wantTone: 'neutral',
    },
    {
      name: 'undetermined',
      patch: { outcome: 'success', segment: 'undetermined', code: null, reason: null, stop: null },
      wantStep3: '不可判定',
      forbidStep3: /未救回/,
      wantTone: 'neutral',
    },
    {
      name: 'not_recovered',
      patch: { outcome: 'exhausted', segment: 'not_recovered', reason: 'retry_exhausted', code: 'retry_exhausted', stop: 'failure_limit' },
      wantStep3: '没救回来 · 重试到上限',
      forbidStep3: /retry_exhausted/,
      wantTone: 'bad',
    },
    {
      name: 'first_try',
      patch: { outcome: 'success', segment: 'first_try', reason: null, code: null, stop: null },
      wantStep3: '已交付',
      forbidStep3: /没救回来/,
      wantTone: 'ok',
    },
    {
      name: 'recovered',
      patch: { outcome: 'success', segment: 'recovered', reason: null, code: null, stop: null },
      wantStep3: '已交付',
      forbidStep3: /没救回来/,
      wantTone: 'ok',
    },
  ]

  for (const c of cases) {
    const { dialog } = await mountWithCall({ ...sample, ...c.patch })
    const steps = [...dialog.querySelectorAll('.rescue-step')]
    expect(steps[2].classList.contains(`rescue-step--${c.wantTone}`), c.name).toBe(true)
    const step3Text = steps[2].querySelector('.rescue-step__body')?.textContent ?? ''
    expect(step3Text, c.name).toContain(c.wantStep3)
    expect(step3Text, c.name).not.toMatch(c.forbidStep3)
    if (c.wantStep1Detail) {
      expect(steps[0].querySelector('.rescue-step__detail')?.textContent, c.name).toContain(c.wantStep1Detail)
    }
    if (c.wantStep2Detail) {
      expect(steps[1].querySelector('.rescue-step__detail')?.textContent, c.name).toContain(c.wantStep2Detail)
    }
    expect(dialog.querySelectorAll('.rescue-step__node')).toHaveLength(3)
    closeRescueDrawer()
    cleanup()
  }
})

test('RescueDrawer returns focus with preventScroll to its triggering button on Esc (both direct button and Peek popover entry)', async () => {
  const { dialog, trigger } = await mountWithCall({ ...sample, outcome: 'success', segment: 'recovered' })
  const focusSpy = vi.spyOn(trigger, 'focus')
  fireEvent.keyDown(dialog, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(document.activeElement).toBe(trigger)
  expect(focusSpy).toHaveBeenCalledWith({ preventScroll: true })
  cleanup()

  // Also test opening via ProcessTags Peek (.tip) popover and closing via Esc -> focus returns to Peek trigger
  const switched: CallDetail = { ...sample, outcome: 'success', segment: 'recovered', attempts: 2, switches: 1 }
  injectBackend({ ...fake, ...world, call: async () => switched })
  await ensureSession('/')
  const root = createRootRoute({
    component: () => (
      <>
        <ProcessTags call={switched} />
        <RescueDrawerHost />
        <Outlet />
      </>
    ),
  })
  const index = createRoute({ getParentRoute: () => root, path: '/', component: () => null })
  const callRoute = createRoute({ getParentRoute: () => root, path: '/calls/$id', component: () => null })
  const router = createRouter({
    routeTree: root.addChildren([index, callRoute]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await act(() => router.load())
  const peekBtn = document.querySelector('button.peek.proc') as HTMLButtonElement
  expect(peekBtn).not.toBeNull()
  fireEvent.click(peekBtn)
  const openBtn = await screen.findByRole('button', { name: '查看 3 步救回路径' })
  fireEvent.click(openBtn)
  const sheet = await screen.findByRole('dialog', { name: /调用路径预览/ })
  fireEvent.keyDown(sheet, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog', { name: /调用路径预览/ })).toBeNull())
  expect(document.activeElement).toBe(peekBtn)
})

test('RescueDrawer distinguishes ended waits, running cooldown waits, detail_available:false queued calls, and English singular/plural', async () => {
  const waitEntry = { stage: 'admission' as const, account: null, seq: 1, start: '2026-12-17T08:00:00Z', duration_ms: 1200 }
  const endedCases: Array<{ name: string; patch: Partial<CallDetail> }> = [
    {
      name: 'refused-after-queue-timeout-429',
      patch: {
        outcome: 'refused',
        segment: 'other',
        code: 'project_full',
        reason: null,
        stop: null,
        status: 429,
        attempts: 0,
        switches: 0,
        attempt_records: [],
        waits: [waitEntry],
        queued_ms: 1200,
      },
    },
    {
      name: 'canceled-while-queued-499',
      patch: {
        outcome: 'canceled',
        segment: 'other',
        code: 'client_canceled',
        reason: null,
        stop: null,
        status: 499,
        attempts: 0,
        switches: 0,
        attempt_records: [],
        waits: [waitEntry],
        queued_ms: 2500,
      },
    },
    {
      name: 'deadline-while-queued-504',
      patch: {
        outcome: 'exhausted',
        segment: 'not_recovered',
        code: 'deadline_exceeded',
        reason: null,
        stop: 'deadline',
        status: 504,
        attempts: 0,
        switches: 0,
        attempt_records: [],
        waits: [waitEntry],
        queued_ms: 2000,
      },
    },
  ]

  for (const c of endedCases) {
    const { dialog } = await mountWithCall({ ...sample, ...c.patch })
    const step2 = dialog.querySelectorAll('.rescue-step')[1]
    expect(step2.classList.contains('rescue-step--neutral'), c.name).toBe(true)
    expect(step2.querySelector('.rescue-step__detail')?.textContent, c.name).toBe('等待期间未发往上游')
    expect(step2.textContent, c.name).not.toContain('正在排队')
    closeRescueDrawer()
    cleanup()
  }

  // Running queued call with 0 attempts and 1 wait shows queue wording
  const { dialog: qDlg } = await mountWithCall({
    ...sample,
    outcome: null,
    segment: null,
    phase: 'queued',
    status: null,
    attempts: 0,
    switches: 0,
    attempt_records: [],
    waits: [waitEntry],
    queued_ms: 800,
  })
  expect(qDlg.querySelectorAll('.rescue-step')[1].querySelector('.rescue-step__detail')?.textContent).toBe('正在排队等待进入上游')
  closeRescueDrawer()
  cleanup()

  // Running cooldown/recovery wait with 0 attempts does NOT claim queuing
  const { dialog: wDlg } = await mountWithCall({
    ...sample,
    outcome: null,
    segment: null,
    phase: 'waiting',
    status: null,
    attempts: 0,
    switches: 0,
    attempt_records: [],
    waits: [{ stage: 'round' as const, account: null, seq: 1, start: '2026-12-17T08:00:00Z', duration_ms: 1000 }],
    waited_ms: 1000,
  })
  expect(wDlg.querySelectorAll('.rescue-step')[1].querySelector('.rescue-step__detail')?.textContent).toBe('正在等待可用账号进入上游')
  expect(wDlg.querySelectorAll('.rescue-step')[1].textContent).not.toContain('正在排队')
  closeRescueDrawer()
  cleanup()

  // detail_available: false with 0 attempts and 0 wait records (queued_ms > 0) still has a non-empty step 2 body
  const { dialog: noDetDlg } = await mountWithCall({
    ...sample,
    outcome: null,
    segment: null,
    phase: 'queued',
    detail_available: false,
    status: null,
    attempts: 0,
    switches: 0,
    attempt_records: [],
    waits: [],
    queued_ms: 1500,
  })
  const noDetStep2 = noDetDlg.querySelectorAll('.rescue-step')[1]
  expect(noDetStep2.querySelector('.rescue-step__body')?.textContent?.trim()).not.toBe('')
  expect(noDetStep2.querySelector('.rescue-step__detail')?.textContent).toBe('未记录逐次账号明细')
  closeRescueDrawer()
  cleanup()

  // Ended detail_available: false with 0 attempts and 0 wait records (queued_ms > 0) shows past wait duration
  const { dialog: noDetEndedDlg } = await mountWithCall({
    ...sample,
    outcome: 'canceled',
    segment: 'other',
    code: 'client_canceled',
    detail_available: false,
    status: 499,
    attempts: 0,
    switches: 0,
    attempt_records: [],
    waits: [],
    queued_ms: 1500,
    waited_ms: 0,
  })
  const noDetEndedStep2 = noDetEndedDlg.querySelectorAll('.rescue-step')[1]
  expect(noDetEndedStep2.querySelector('.rescue-step__body')?.textContent).toContain('曾等待')
  expect(noDetEndedStep2.querySelector('.rescue-step__detail')?.textContent).toBe('未记录逐次账号明细')
  closeRescueDrawer()
  cleanup()

  // English singular/plural & ended queued wording (and zero CJK)
  await act(async () => {
    await i18n.changeLanguage('en')
  })
  const { dialog: enSingular } = await mountWithCall({
    ...sample,
    outcome: 'success',
    segment: 'recovered',
    attempts: 2,
    switches: 1,
    waits: [waitEntry],
  })
  expect(enSingular.querySelectorAll('.rescue-step')[1].querySelector('.rescue-step__body')?.textContent).toBe('2 attempts · 1 switch · 1 wait')
  expect(enSingular.textContent).not.toMatch(/[\u4e00-\u9fff]/)
  closeRescueDrawer()
  cleanup()

  const { dialog: enEndedWait } = await mountWithCall({
    ...sample,
    outcome: 'refused',
    segment: 'other',
    code: 'project_full',
    status: 429,
    attempts: 0,
    switches: 0,
    attempt_records: [],
    waits: [waitEntry],
    queued_ms: 1200,
  })
  expect(enEndedWait.querySelectorAll('.rescue-step')[1].querySelector('.rescue-step__detail')?.textContent).toBe('Not sent upstream while waiting')
  expect(enEndedWait.textContent).not.toContain('Waiting in queue')
  expect(enEndedWait.textContent).not.toMatch(/[\u4e00-\u9fff]/)
  closeRescueDrawer()
  cleanup()

  // Omitted attempts gap renders explicitly in both zh-CN and en
  const firstRec = { ...(sample.attempt_records ?? [])[0], seq: 1, account: 'acct-first', status: 429, category: 'transient' as const, next: 'next_candidate' as const }
  const lastRec = { ...(sample.attempt_records ?? [])[0], seq: 65, account: 'acct-last', status: 200, category: null, next: 'answered' as const }
  const omittedPatch: Partial<CallDetail> = {
    outcome: 'success',
    segment: 'recovered',
    attempts: 65,
    switches: 64,
    omitted_attempts: 63,
    attempt_records: [firstRec, lastRec],
  }
  const { dialog: enOmitted } = await mountWithCall({ ...sample, ...omittedPatch })
  expect(enOmitted.querySelectorAll('.rescue-step')[1].querySelector('.rescue-step__detail')?.textContent).toBe('acct-first → … 63 omitted … → acct-last')
  expect(enOmitted.textContent).not.toMatch(/[\u4e00-\u9fff]/)
  closeRescueDrawer()
  cleanup()

  await act(async () => {
    await i18n.changeLanguage('zh-CN')
  })
  const { dialog: zhOmitted } = await mountWithCall({ ...sample, ...omittedPatch })
  expect(zhOmitted.querySelectorAll('.rescue-step')[1].querySelector('.rescue-step__detail')?.textContent).toBe('acct-first → … 另有 63 次 … → acct-last')
})
