import { expect, test } from 'vitest'
import { browserPreloadIO, installPreloadRecovery, type PreloadIO } from './preload'

const failChunk = (reloaded: boolean, writable = true) => {
  const log: string[] = []
  const io: PreloadIO = {
    reload: () => log.push('reload'),
    reloaded: () => reloaded,
    markReloaded: () => {
      log.push('mark')
      return writable
    },
    report: (message) => log.push(`report:${message}`),
  }
  const target = new EventTarget()
  installPreloadRecovery(target, io)
  const event = new Event('vite:preloadError')
  Object.assign(event, { payload: 'chunk load failed' })
  target.dispatchEvent(event)
  return log
}

test('the first failed chunk reloads the page; a second one is reported instead', () => {
  expect(failChunk(false)).toEqual(['mark', 'reload'])
  expect(failChunk(true)).toEqual(['report:chunk load failed'])
  expect(failChunk(false, false)).toEqual(['mark', 'report:chunk load failed'])
})

test('the reported error lands beside the root React owns, not inside it', () => {
  const root = document.createElement('div')
  root.id = 'root'
  const owned = document.createElement('p')
  root.append(owned)
  document.body.append(root)
  browserPreloadIO().report('chunk load failed')
  expect(root.contains(owned)).toBe(true)
  expect(document.querySelector('[role="alert"]')?.textContent).toBe('chunk load failed')
  root.remove()
})
