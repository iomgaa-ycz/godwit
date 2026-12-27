import { expect, test } from 'vitest'
import type { AccountRow } from '../contract'
import { groupAccounts, modelKey } from './accounts'

const row = (id: string, models: string[], callable: boolean): AccountRow => ({ id, models, callable, auto_models: false, discovery: null }) as unknown as AccountRow

test('the key follows Go simple folding classes, not JS case mapping', () => {
  expect(modelKey('I')).toBe('I')
  expect(modelKey('ı')).toBe('ı')
  expect(modelKey('i')).toBe('I')
  expect(modelKey('K')).toBe(modelKey('k'))
  expect(modelKey('ſ')).toBe(modelKey('S'))
  expect(new Set(['µ', 'μ', 'Μ'].map(modelKey)).size).toBe(1)
  expect(modelKey(' GLM-5 ')).toBe(modelKey('glm-5'))
})

test('two models Go keeps apart stay two groups with their own availability', () => {
  const groups = groupAccounts([row('a', ['I'], false), row('b', ['ı'], true)], ['I', 'ı'])
  expect(groups.map((g) => [g.key, g.callable, g.rows.length])).toEqual([['I', 0, 1], ['ı', 1, 1]])
})

test('the unnamed groups stay apart from a model named like them', () => {
  const groups = groupAccounts([row('a', ['none'], true), row('b', [], true)], [])
  expect(groups.map((g) => g.kind).sort()).toEqual(['model', 'none'])
})
