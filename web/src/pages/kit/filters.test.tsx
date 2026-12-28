import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { TooltipProvider } from '../../components/ui/tooltip'
import { injectBackend } from '../../data/backend'
import { backend as fake } from '../../data/fake'
import type { CallsQuery } from '../../data/contract'

const seen: CallsQuery[] = []

// Radix menus need pointer capture and scrolling, which jsdom does not implement.
Element.prototype.hasPointerCapture = () => false
Element.prototype.setPointerCapture = () => {}
Element.prototype.releasePointerCapture = () => {}
Element.prototype.scrollIntoView = () => {}

const mount = async (path = '/kit') => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider delayDuration={300}>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await router.navigate({ to: path } as never)
  await waitFor(() => expect(document.querySelector('.fbar')).toBeTruthy())
}

const pill = (label: string): HTMLElement => {
  const fbar = document.querySelector('.fbar')
  const found = [...(fbar?.querySelectorAll('.fpill__btn') ?? [])].find((button) => button.querySelector('.fpill__label')?.textContent === label)
  if (!found) throw new Error(`no filter pill labelled ${label}`)
  return found as HTMLElement
}

const pillValue = (label: string): string | null => pill(label).querySelector('.fpill__value')?.textContent ?? null

const record = () => {
  injectBackend({
    ...fake,
    calls: async (query) => {
      seen.push(query)
      return fake.calls(query)
    },
  })
}

const openPill = (label: string) => {
  fireEvent.pointerDown(pill(label), { button: 0, ctrlKey: false, pointerType: 'mouse' })
}

// The filter bar drives the page's list query; the running count behind it is
// asked for with a fixed segment and never changes with a filter.
let bound = 0
const interact = () => {
  bound = seen.length
}
const find = (): CallsQuery | undefined => seen.slice(bound).find((candidate) => candidate.segment !== 'running' && candidate.limit === 100)
const listQuery = async (): Promise<CallsQuery> => {
  await waitFor(() => expect(find(), JSON.stringify(seen)).toBeDefined())
  return find() as CallsQuery
}

const start = async () => {
  record()
  await mount()
  await waitFor(() => expect(seen.length).toBeGreaterThan(0))
}

// Waits for the pill to show the choice, so the page has left its loading state.
const pick = async (label: string, name: RegExp) => {
  interact()
  openPill(label)
  fireEvent.click(await screen.findByRole('menuitem', { name }))
  await waitFor(() => expect(pillValue(label)).not.toBeNull())
}

afterEach(() => {
  cleanup()
  injectBackend(null)
  seen.length = 0
  bound = 0
  vi.unstubAllGlobals()
})

test('the kit result filter starts off, can be set, and can be turned off again', async () => {
  await start()
  expect((await listQuery()).segment).toBeUndefined()
  expect(pillValue('结局')).toBeNull()
  await pick('结局', /没救回来/)
  expect((await listQuery()).segment).toBe('not_recovered')
  interact()
  fireEvent.click(screen.getByRole('button', { name: /清除 结局/ }))
  await waitFor(() => expect(pillValue('结局')).toBeNull())
  expect(seen.slice(bound).filter((query) => query.segment !== undefined && query.segment !== 'running')).toEqual([])
})

test('the status counts and the result pill drive one choice, and clearing all drops it', async () => {
  await start()
  await pick('结局', /没救回来/)
  interact()
  fireEvent.click(screen.getByRole('button', { name: /首次即成功/ }))
  await waitFor(() => expect(pillValue('结局')).toBe('首次即成功'))
  expect((await listQuery()).segment).toBe('first_try')
  interact()
  fireEvent.click(screen.getByRole('button', { name: /全部清除/ }))
  await waitFor(() => expect(pillValue('结局')).toBeNull())
  expect(seen.slice(bound).filter((query) => query.segment !== undefined && query.segment !== 'running')).toEqual([])
})

const calls = async (more = 0) => {
  injectBackend({
    ...fake,
    calls: async (query) => {
      seen.push(query)
      const answer = await fake.calls(query)
      return { ...answer, total: answer.total + more }
    },
  })
  await mount('/calls')
  await waitFor(() => expect(seen.length).toBeGreaterThan(0))
}

test('the project filter of the calls list starts off, can be set, and can be turned off again', async () => {
  await calls()
  expect((await listQuery()).project).toBeUndefined()
  expect(pillValue('项目')).toBeNull()
  await pick('项目', /未报项目/)
  expect(pillValue('项目')).toBe('未报项目')
  expect((await listQuery()).project).toBe('none')
  interact()
  fireEvent.click(screen.getByRole('button', { name: /清除 项目/ }))
  await waitFor(() => expect(pillValue('项目')).toBeNull())
  expect(router.state.location.search).not.toHaveProperty('project')
})

test('the pager link of the calls list carries the same filters as its query', async () => {
  await calls(300)
  await waitFor(() => expect(screen.getByRole('link', { name: '下一页' }).getAttribute('href')).not.toContain('project='))
  await pick('项目', /未报项目/)
  await pick('结局', /没救回来/)
  await waitFor(() => expect(screen.getByRole('link', { name: '下一页' }).getAttribute('href')).toContain('project=none'))
  const href = screen.getByRole('link', { name: '下一页' }).getAttribute('href') ?? ''
  expect(href).toContain('outcome=exhausted')
  const query = await listQuery()
  expect(query).toMatchObject({ project: 'none', outcome: 'exhausted' })
})
