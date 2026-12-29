import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

import type { TestEvent } from 'node:test/reporters'

import { ADMIN_REASON_CODES } from '../dist/index.js'
import parity from './parity-reporter.ts'

const PERMISSIVE = new Set([
  '0BSD',
  'Apache-2.0',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'BlueOak-1.0.0',
  'CC0-1.0',
  'ISC',
  'MIT',
  'Python-2.0',
  'Unlicense',
])

/** "(MIT OR CC0-1.0)" leaves the choice to us. */
const isPermissive = (license: string): boolean =>
  license.replaceAll(/[()]/g, '').split(' OR ').some((choice) => PERMISSIVE.has(choice))

const readJson = (name: string): any => JSON.parse(readFileSync(new URL(`../${name}`, import.meta.url), 'utf8'))

test('the package has no runtime dependencies', () => {
  const manifest = readJson('package.json')
  for (const kind of ['dependencies', 'peerDependencies', 'optionalDependencies', 'bundleDependencies']) {
    assert.equal(manifest[kind], undefined, kind)
  }
})

test('every development package has a permissive license and an integrity hash', () => {
  const { packages } = readJson('package-lock.json') as { packages: Record<string, any> }
  const { '': root, ...installed } = packages
  assert.equal(root.license, 'Apache-2.0')
  assert.ok(Object.keys(installed).length > 0)
  for (const [path, entry] of Object.entries(installed)) {
    assert.ok(isPermissive(entry.license), `${path}: ${entry.license}`)
    assert.ok(entry.dev && entry.integrity && entry.resolved.startsWith('https://registry.npmjs.org/'), path)
  }
})

async function report(...events: object[]): Promise<any> {
  async function* source(): AsyncGenerator<TestEvent> {
    for (const event of events) yield event as TestEvent
  }
  let text = ''
  for await (const part of parity(source())) text += part
  return JSON.parse(text)
}

const finished = (type: string, name: string, extra = {}): object => ({ type, data: { name, ...extra } })

test('the parity report names only shared tests that ran and passed', async () => {
  const result = await report(
    finished('test:pass', 'shared case good'),
    finished('test:pass', 'shared scenario fine'),
    finished('test:pass', 'another test'),
    finished('test:start', 'shared case unfinished'),
    finished('test:fail', 'shared case broken'),
    finished('test:pass', 'shared case unstable'),
    finished('test:fail', 'shared case unstable'),
    finished('test:pass', 'shared scenario later', { skip: 'needs work' }),
    finished('test:pass', 'shared case someday', { todo: true }),
  )
  assert.deepEqual(result.passed, ['good'])
  assert.deepEqual(result.scenarios, ['fine'])
  assert.deepEqual(result.skipped, { later: 'needs work', someday: 'skipped' })
  assert.deepEqual(result.reason_codes, [...ADMIN_REASON_CODES])
  assert.equal(Object.keys(result.operations).length, 54)
  assert.equal(result.language, 'js')
})
