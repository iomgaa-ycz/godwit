import type { TestEvent } from 'node:test/reporters'

import { ADMIN_REASON_CODES } from '../dist/index.js'
import { type Route, ROUTES } from '../dist/routes.js'

const NAME = /^shared (case|scenario) (\S+)$/

/**
 * A node:test reporter that writes the report for tools/sdkparity. The runner
 * feeds it the events of every test file, so an id is reported only when its
 * test really ran and passed.
 */
export default async function* parity(source: AsyncIterable<TestEvent>): AsyncGenerator<string> {
  const passed = { case: new Set<string>(), scenario: new Set<string>() }
  const failed = new Set<string>()
  const skipped: Record<string, string> = {}
  for await (const event of source) {
    if (event.type !== 'test:pass' && event.type !== 'test:fail') continue
    const [, kind, id] = NAME.exec(event.data.name) ?? []
    if ((kind !== 'case' && kind !== 'scenario') || id === undefined) continue
    const why = event.data.skip ?? event.data.todo
    if (why !== undefined && why !== false) skipped[id] = typeof why === 'string' && why ? why : 'skipped'
    else if (event.type === 'test:pass') passed[kind].add(id)
    else failed.add(id)
  }
  const ran = (ids: Set<string>): string[] => [...ids].filter((id) => !failed.has(id) && !(id in skipped))
  const report = {
    language: 'js',
    operations: Object.fromEntries(
      Object.entries<Route>(ROUTES).map(([id, { method, path, query = [] }]) => [
        id,
        { method, path, query: query.toSorted() },
      ]),
    ),
    reason_codes: ADMIN_REASON_CODES,
    passed: ran(passed.case),
    scenarios: ran(passed.scenario),
    skipped,
  }
  yield `${JSON.stringify(report, null, 2)}\n`
}
