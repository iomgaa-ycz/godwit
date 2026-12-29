import '../i18n'
import { screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { leaveApp, main, mountApp } from '../mock/harness'
import { router } from './router'

/** The file of this page is missing, as after an upgrade of the gateway under an open tab. */
vi.mock('../pages/kit', () => {
  throw new Error('no such file')
})
afterEach(leaveApp)

const paths = [...new Set(Object.values(router.routesById).map((r) => r.fullPath))].sort()

test('the console is mounted under /admin', () => {
  expect(router.options.basepath).toBe('/admin')
})

test('the route set is the page table plus the component gallery and the edit form', () => {
  expect(paths).toEqual(
    [
      '/',
      '/accounts',
      '/accounts/$id',
      '/accounts/$id/detail',
      '/accounts/$id/edit',
      '/accounts/new',
      '/bootstrap',
      '/calls',
      '/calls/$id',
      '/calls/refused',
      '/change-password',
      '/keys',
      '/kit',
      '/my',
      '/my/calls',
      '/my/calls/$id',
      '/my/keys',
      '/my/projects',
      '/my/projects/$name',
      '/my/projects/by-name',
      '/projects',
      '/projects/$name',
      '/projects/by-name',
      '/settings',
      '/sign-in',
      '/team',
    ].sort(),
  )
})

test('every page that shows something comes with the console; the forms of an account and the component gallery are files read on the way to them', () => {
  const later = Object.values(router.routesById)
    .filter((r) => typeof (r.options.component as { preload?: unknown } | undefined)?.preload === 'function')
    .map((r) => r.fullPath)
  expect(later.sort()).toEqual(['/accounts/$id/edit', '/accounts/new', '/kit'])
})

test('a page whose file cannot be read says so inside the shell and offers to load the console again', async () => {
  const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
  await mountApp('/kit')
  expect(await screen.findByText('这一页没有加载出来')).toBeTruthy()
  expect(main().querySelector('button')?.textContent).toBe('重新加载')
  expect(document.querySelector('.rail')).not.toBeNull()
  quiet.mockRestore()
})

test('no route redirects an old path', () => {
  for (const old of ['/modes', '/plugins', '/no-project', '/requests', '/requests/$id', '/usage', '/routing', '/models']) {
    expect(paths).not.toContain(old)
  }
})
