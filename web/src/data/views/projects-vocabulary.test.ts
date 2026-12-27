import i18n from 'i18next'
import { expect, test } from 'vitest'
import '../../i18n'
import '../../pages/calls/i18n'
import '../../pages/settings/i18n'
import { planCalls } from './calls'

const NOW = Date.UTC(2026, 11, 17, 12, 0, 0)

test('the calls page accepts project as a source and refuses an unknown word', () => {
  const ok = planCalls({ policy_source: 'project', deadline_source: 'project' }, NOW)
  expect(ok.list).toMatchObject({ policy_source: 'project', deadline_source: 'project' })
  expect(ok.blocked).toBeNull()
  expect(planCalls({ policy_source: 'projectx' }, NOW).blocked).not.toBeNull()
})

test.each(['zh-CN', 'en'])('the %s texts have words for the project source, the project without a deadline and the projects reload reason', (lng) => {
  for (const [ns, key] of [['calls', 'policySource.project'], ['calls', 'deadlineSource.project'], ['calls', 'deadlineText.none_by_project'], ['settings', 'reload.reason.projects']]) {
    const text = i18n.getResource(lng, ns, key)
    expect(typeof text, `${lng} ${ns}:${key}`).toBe('string')
    expect(text, `${lng} ${ns}:${key}`).not.toBe('')
  }
})
