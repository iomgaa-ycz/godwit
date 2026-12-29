import { describe, expect, test } from 'vitest'
import { insideOf, parseNetwork } from './network'
import { accountsInScope, boundsOf, draftOf, fieldsOf, linesOf, narrowingOf, problemsOf, type KeyChoices, type KeyDraft, type KeyItem, type KeyMode } from './scope'

const NOW = Date.UTC(2026, 11, 17, 8)
const DAY = 86_400_000
const key = (rest: Partial<KeyItem> = {}): KeyItem => ({
  id: 'k', name: 'k', owner_id: 'u', parent_id: null, origin: 'store', bound_project: null, projects: [], no_project: rest.bound_project ? null : 'reject', model_access: null, source_access: null,
  allowed_cidrs: [], status: 'active', created_at: '2026-12-01T00:00:00.000Z', expires_at: null, archived_at: null, ...rest,
})
const CHOICES: KeyChoices = {
  projects: ['~lin', 'alpha', 'beta', 'gamma'],
  models: ['m1', 'm2', 'm3'],
  source_tags: ['cn', 'shared'],
  accounts: [{ id: 'a1', source_tags: ['cn'] }, { id: 'a2', source_tags: ['shared'] }, { id: 'a3', source_tags: [] }],
}

describe('addresses and ranges', () => {
  test.each(['10.0.0.1', '10.0.0.0/8', '0.0.0.0/0', '::1', '2001:db8::/32', 'fe80::1:2', '::ffff:10.0.0.1', '1:2:3:4:5:6:7:8', '::'])('%s is one', (text) => expect(parseNetwork(text)).not.toBeNull())
  test.each(['', '10.0.0', '10.0.0.256', '010.0.0.1', '10.0.0.0/33', '10.0.0.0/08', '10.0.0.0/8/8', '::1/129', '1:2:3', '1::2::3', '12345::', 'fe80::1%eth0', 'host', '::ffff:10.0.0.1/8', '1.2.3.4::'])('%j is none', (text) => expect(parseNetwork(text)).toBeNull())
  test.each<[string, string[], boolean]>([
    ['10.1.2.3', ['10.0.0.0/8'], true],
    ['10.0.0.0/8', ['10.0.0.0/8'], true],
    ['10.0.0.0/7', ['10.0.0.0/8'], false],
    ['11.0.0.1', ['10.0.0.0/8', '11.0.0.0/24'], true],
    ['::ffff:10.0.0.1', ['10.0.0.0/8'], true],
    ['2001:db8:1::/48', ['2001:db8::/32'], true],
    ['2001:db9::1', ['2001:db8::/32'], false],
    ['::1', ['0.0.0.0/0'], false],
    ['8.8.8.8', [], true],
  ])('%s within %j: %s', (inner, outer, inside) => expect(insideOf(inner, outer)).toBe(inside))
  test('the field takes one a line, without blanks and repeats', () => expect(linesOf(' 10.0.0.1 \n\n10.0.0.1, ::1\n')).toEqual(['10.0.0.1', '::1']))
})

describe('what a form may offer', () => {
  test('a new key: all its owner has, and either kind', () => {
    expect(boundsOf('create', CHOICES)).toEqual({ projects: CHOICES.projects, models: CHOICES.models, source_tags: CHOICES.source_tags, accounts: ['a1', 'a2', 'a3'], noProject: ['reject', 'personal', 'allow'], kind: null, modelsStay: false, sourcesStay: false, latest: null, networks: [], inherits: false })
  })

  test('a derived key: what the one above it allows, an account by its tag as well', () => {
    const base = key({ projects: ['alpha', 'beta'], no_project: 'personal', model_access: { all: false, models: ['M1', 'm9'] }, source_access: { all: false, source_tags: ['cn'], accounts: ['a3'] }, expires_at: '2026-12-20T00:00:00.000Z', allowed_cidrs: ['10.0.0.0/8'] })
    expect(boundsOf('derive', CHOICES, base)).toEqual({ projects: ['~lin', 'alpha', 'beta'], models: ['m1'], source_tags: ['cn'], accounts: ['a1', 'a3'], noProject: ['reject', 'personal'], kind: null, modelsStay: false, sourcesStay: false, latest: null, networks: [], inherits: true })
  })

  test('below a key bound to one project there is that project alone', () => {
    expect(boundsOf('derive', CHOICES, key({ bound_project: 'beta' }))).toMatchObject({ projects: ['beta'], kind: 'bound', noProject: ['reject'] })
  })

  test('allow is passed on only by a key that has it', () => {
    expect(boundsOf('derive', CHOICES, key({ projects: ['alpha'], no_project: 'allow' })).noProject).toEqual(['reject', 'allow'])
    expect(boundsOf('derive', CHOICES, key({ projects: ['~lin'] })).noProject).toEqual(['reject', 'personal'])
  })

  test('narrowing: no more than the key has, and its limits stay limits', () => {
    const base = key({ projects: ['alpha', 'gone'], no_project: 'personal', model_access: { all: false, models: ['m1', 'm9'] }, source_access: { all: false, source_tags: ['cn'], accounts: ['a3'] }, expires_at: '2026-12-20T00:00:00.000Z', allowed_cidrs: ['10.0.0.0/8'] })
    expect(boundsOf('narrow', CHOICES, base)).toEqual({ projects: ['~lin', 'alpha', 'gone'], models: ['m1', 'm9'], source_tags: ['cn'], accounts: ['a3'], noProject: ['reject', 'personal'], kind: 'list', modelsStay: true, sourcesStay: true, latest: '2026-12-20T00:00:00.000Z', networks: ['10.0.0.0/8'], inherits: false })
    expect(boundsOf('narrow', CHOICES, key({ projects: ['alpha'] }))).toMatchObject({ models: CHOICES.models, modelsStay: false, sourcesStay: false, noProject: ['reject'] })
  })

  test('adjusting: all its owner has within the key above, and the kind stays', () => {
    const child = key({ parent_id: 'p', bound_project: 'beta' })
    expect(boundsOf('adjust', CHOICES, child, key({ id: 'p', projects: ['alpha', 'beta'], model_access: { all: false, models: ['m2'] } }))).toMatchObject({ projects: ['alpha', 'beta'], models: ['m2'], kind: 'bound', modelsStay: false, inherits: true })
    expect(boundsOf('adjust', CHOICES, key({ projects: ['beta'] }))).toMatchObject({ projects: CHOICES.projects, kind: 'list', noProject: ['reject', 'personal', 'allow'], latest: null })
  })
})

describe('what a form sends', () => {
  const send = (mode: KeyMode, base: KeyItem | null, patch: Partial<KeyDraft> = {}) => {
    const bounds = boundsOf(mode, CHOICES, base)
    const draft = { ...draftOf(mode, bounds, base), ...patch }
    const fields = fieldsOf(mode, draft, base, NOW)
    return { fields, problems: problemsOf(mode, draft, bounds, fields, NOW) }
  }

  test('a new key: what was set, and no word of what was not', () => {
    expect(send('create', null, { name: 'ci', bound: 'beta' })).toEqual({ fields: { bound_project: 'beta' }, problems: {} })
    expect(send('create', null, { name: 'ci', kind: 'list', projects: ['alpha', 'beta'], noProject: 'personal', models: ['m1'], sources: { source_tags: ['cn'], accounts: [] }, life: '30', networks: '10.0.0.0/8' })).toEqual({
      fields: { projects: ['alpha', 'beta'], no_project: 'personal', model_access: { models: ['m1'] }, source_access: { source_tags: ['cn'], accounts: [] }, expires_at: new Date(NOW + 30 * DAY).toISOString(), allowed_cidrs: ['10.0.0.0/8'] },
      problems: {},
    })
  })

  test('a key that is there: what changed, and nothing for nothing', () => {
    const base = key({ projects: ['alpha', 'beta'], model_access: { all: false, models: ['m1', 'm2'] }, expires_at: '2026-12-20T00:00:00.000Z', allowed_cidrs: ['10.0.0.0/8', '::1/128'] })
    for (const mode of ['adjust', 'narrow'] as const) expect(send(mode, base).fields).toEqual({})
    expect(send('adjust', base, { projects: ['beta', 'alpha'], networks: '::1/128\n10.0.0.0/8' }).fields).toEqual({})
    expect(send('adjust', base, { projects: ['beta'], models: null, life: 'never', networks: '' })).toEqual({ fields: { projects: ['beta'], model_access: null, expires_at: null, allowed_cidrs: [] }, problems: {} })
    expect(send('adjust', key({ bound_project: 'beta', model_access: { all: true, models: [] } }), { bound: 'alpha' }).fields).toEqual({ bound_project: 'alpha' })
  })

  test.each<[string, KeyMode, KeyItem | null, Partial<KeyDraft>, object]>([
    ['no name and no project', 'create', null, {}, { name: 'nameMissing', project: 'projectMissing' }],
    ['a name of spaces', 'create', null, { name: '  ', bound: 'beta' }, { name: 'nameMissing' }],
    ['a name too long', 'create', null, { name: '字'.repeat(129), bound: 'beta' }, { name: 'nameLong' }],
    ['a list of nothing whose other calls are refused', 'create', null, { name: 'a', kind: 'list' }, { project: 'projectsMissing' }],
    ['a list of nothing with the personal project', 'create', null, { name: 'a', kind: 'list', noProject: 'personal' }, {}],
    ['limits with nothing in them', 'create', null, { name: 'a', bound: 'beta', models: [], sources: { source_tags: [], accounts: [] } }, { models: 'modelsMissing', sources: 'sourcesMissing' }],
    ['no date yet', 'create', null, { name: 'a', bound: 'beta', life: 'custom' }, { expires: 'untilMissing' }],
    ['a date gone by', 'create', null, { name: 'a', bound: 'beta', life: 'custom', until: '2026-01-01T00:00' }, { expires: 'untilPast' }],
    ['a line that is no address', 'create', null, { name: 'a', bound: 'beta', networks: '10.0.0.0/8\nhome' }, { networks: 'networkBad' }],
    ['a later end when narrowing', 'narrow', key({ projects: ['beta'], expires_at: '2026-12-20T00:00:00.000Z' }), { life: '30' }, { expires: 'untilLater' }],
    ['a wider range when narrowing', 'narrow', key({ projects: ['beta'], allowed_cidrs: ['10.0.0.0/8'] }), { networks: '11.0.0.1' }, { networks: 'networkWider' }],
    ['no range left when narrowing', 'narrow', key({ projects: ['beta'], allowed_cidrs: ['10.0.0.0/8'] }), { networks: '' }, { networks: 'networkWider' }],
    ['a list emptied by a lost grant, left as it is', 'narrow', key({ projects: ['beta'], model_access: { all: false, models: [] }, has_revoked_entries: true }), { networks: '10.0.0.1' }, {}],
  ])('%s', (_what, mode, base, patch, problems) => expect(send(mode, base, patch).problems).toEqual(problems))

  test('a new key starts with the project it was opened for, or the only one there is', () => {
    const all = boundsOf('create', CHOICES)
    expect(draftOf('create', all, null, 'beta')).toMatchObject({ kind: 'bound', bound: 'beta', projects: ['beta'] })
    expect(draftOf('create', all, null, 'not theirs').bound).toBe('')
    expect(draftOf('create', boundsOf('create', { ...CHOICES, projects: ['~lin'] }), null).bound).toBe('~lin')
  })
})

describe('a key beside the one above it', () => {
  test('what it leaves out, and what does nothing any more', () => {
    const parent = key({ id: 'p', projects: ['alpha', 'beta'], no_project: 'personal', model_access: { all: false, models: ['m1', 'm2'] }, source_access: { all: false, source_tags: [], accounts: ['a1', 'a2'] } })
    const child = key({ parent_id: 'p', bound_project: 'beta', model_access: { all: false, models: ['M1', 'm3'] }, source_access: { all: false, source_tags: [], accounts: ['a2', 'a3'] } })
    expect(narrowingOf(child, parent)).toEqual({
      projects: { own: ['beta'], above: ['alpha', 'beta'], left: ['alpha'], idle: [] },
      models: { own: ['M1', 'm3'], above: ['m1', 'm2'], left: ['m2'], idle: ['m3'] },
      source_tags: { own: [], above: [], left: [], idle: [] },
      accounts: { own: ['a2', 'a3'], above: ['a1', 'a2'], left: ['a1'], idle: ['a3'] },
    })
  })

  test('no limit of its own leaves nothing out; the personal project and an account behind a tag are not idle', () => {
    const parent = key({ id: 'p', projects: ['beta'], no_project: 'personal', source_access: { all: false, source_tags: ['cn'], accounts: [] } })
    expect(narrowingOf(key({ projects: ['beta'] }), parent).source_tags).toEqual({ own: null, above: ['cn'], left: [], idle: [] })
    const child = narrowingOf(key({ bound_project: '~lin', source_access: { all: false, source_tags: [], accounts: ['a1'] } }), parent)
    expect([child.projects.idle, child.accounts.idle]).toEqual([[], []])
  })

  test('the accounts both keys allow', () => {
    const child = key({ source_access: { all: false, source_tags: ['shared'], accounts: ['a1'] } })
    expect(accountsInScope(CHOICES.accounts, child).map((a) => a.id)).toEqual(['a1', 'a2'])
    expect(accountsInScope(CHOICES.accounts, child, key({ source_access: { all: false, source_tags: ['cn'], accounts: [] } })).map((a) => a.id)).toEqual(['a1'])
    expect(accountsInScope(CHOICES.accounts, key()).map((a) => a.id)).toEqual(['a1', 'a2', 'a3'])
    expect(accountsInScope(CHOICES.accounts, child, null, new Set(['a2', 'a3'])).map((a) => a.id)).toEqual(['a2'])
  })
})
