import { useMemo, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState } from '../../components/blocks/DataState'
import { isUnlimited } from '../../components/keys/scope'
import { AppLinkTo } from '../../components/ui/app-link'
import { CopyButton } from '../../components/ui/copy-button'
import { Field, Select, useFieldId } from '../../components/ui/field'
import { Note } from '../../components/ui/note'
import { Tabs, TabsContent } from '../../components/ui/tabs'
import { useMyKeys, type MyKeyDetail, type MySource } from '../../data'
import { modelKey } from '../../data/views/accounts'
import { myKeysLink } from '../../lib/links'
import { useHasFeature } from '../../runtime'
import { NS } from './i18n'
import { BlockHead } from './parts'

const TOOLS = ['claude', 'openai', 'curl'] as const
type Tool = (typeof TOOLS)[number]

/** Stands where the secret goes: a key is shown once, when it is made, and never again. */
export const KEY_HOLDER = '<YOUR_GWK_KEY>'

const sh = (text: string): string => `'${text.replaceAll("'", `'\\''`)}'`
const quoted = (text: string): string => JSON.stringify(text)
/** Python's HTTP client takes a header in other letters as bytes only, and Claude Code takes none. */
const beyondAscii = (text: string): boolean => /[^\x20-\x7e]/.test(text)

/** What to paste into a tool so that it calls through the gateway. */
export function snippetOf(tool: Tool, base: string, model: string, project: string | null): string {
  if (tool === 'claude') {
    return [
      `export ANTHROPIC_BASE_URL=${sh(base)}`,
      `export ANTHROPIC_AUTH_TOKEN=${sh(KEY_HOLDER)}`,
      `export ANTHROPIC_MODEL=${sh(model)}`,
      ...(project === null ? [] : [`export ANTHROPIC_CUSTOM_HEADERS=${sh(`X-Godwit-Project: ${project}`)}`]),
      'claude',
    ].join('\n')
  }
  if (tool === 'openai') {
    return [
      'from openai import OpenAI',
      '',
      'client = OpenAI(',
      `    base_url=${quoted(`${base}/v1`)},`,
      `    api_key=${quoted(KEY_HOLDER)},`,
      ...(project === null ? [] : [`    default_headers={"X-Godwit-Project": ${quoted(project)}${beyondAscii(project) ? '.encode()' : ''}},`]),
      ')',
      '',
      'response = client.chat.completions.create(',
      `    model=${quoted(model)},`,
      '    messages=[{"role": "user", "content": "Hello"}],',
      ')',
      'print(response.choices[0].message.content)',
    ].join('\n')
  }
  return [
    `curl ${sh(`${base}/v1/chat/completions`)} \\`,
    `  -H ${sh(`Authorization: Bearer ${KEY_HOLDER}`)} \\`,
    ...(project === null ? [] : [`  -H ${sh(`X-Godwit-Project: ${project}`)} \\`]),
    `  -H ${sh('Content-Type: application/json')} \\`,
    `  -d ${sh(JSON.stringify({ model, messages: [{ role: 'user', content: 'Hello' }] }))}`,
  ].join('\n')
}

/** The models a key may call: what its owner's accounts serve, within its own limits and those of the key above it. */
export function modelsOf(key: MyKeyDetail, keys: readonly MyKeyDetail[], sources: readonly MySource[]): string[] {
  const above = key.parent_id === null ? undefined : keys.find((k) => k.id === key.parent_id)
  const limits = above ? [key, above] : [key]
  const served = new Map<string, string>()
  for (const s of sources) {
    const reached = limits.every(({ source_access: a }) => a === null || isUnlimited(a) || (a.accounts ?? []).includes(s.id) || (a.source_tags ?? []).some((tag) => s.matched_source_tags.includes(tag)))
    if (!reached) continue
    for (const m of s.models) {
      const at = modelKey(m)
      if (!served.has(at) && limits.every(({ model_access: a }) => a === null || isUnlimited(a) || (a.models ?? []).some((x) => modelKey(x) === at))) served.set(at, m)
    }
  }
  return [...served.values()].sort((a, b) => a.localeCompare(b, 'en'))
}

/** 接入你的工具: a key, a model and a project give the lines to paste into a tool. */
export function Connect({ sources }: { sources: readonly MySource[] }) {
  const { t } = useTranslation(NS)
  const canIssue = useHasFeature('team')
  const keys = useMyKeys({ include_archived: false })
  const [tool, setTool] = useState<Tool>('claude')
  const [keyId, setKeyId] = useState<string | null>(null)
  const [model, setModel] = useState<string | null>(null)
  const [project, setProject] = useState<string | null>(null)
  const ids = { key: useFieldId('my-key'), model: useFieldId('my-model'), project: useFieldId('my-project') }
  const all = keys.data?.keys
  const active = useMemo(() => (all ?? []).filter((k) => k.status === 'active').sort((a, b) => Number(a.parent_id !== null) - Number(b.parent_id !== null)), [all])
  const key = active.find((k) => k.id === keyId) ?? active[0]
  const models = useMemo(() => (key ? modelsOf(key, active, sources) : [...new Set(sources.flatMap((s) => s.models))].sort()), [key, active, sources])
  const picked = model !== null && models.includes(model) ? model : (models[0] ?? '')
  // A bound key already says its project; one that may name several says it in a header, and has to where a call without one is refused.
  const names = key === undefined || key.bound_project !== null ? [] : key.projects
  const must = key?.no_project === 'reject'
  const named = project !== null && names.includes(project) ? project : must ? (names[0] ?? null) : null
  const base = window.location.origin
  const code = snippetOf(tool, base, picked, named)

  return (
    <section className="my-connect" aria-label={t('connect.title')}>
      <BlockHead title={t('connect.title')} />
      {canIssue ? null : <Note>{t('connect.storeOff')}</Note>}
      <Tabs<Tool> label={t('connect.tools')} value={tool} onChange={setTool} items={TOOLS.map((v) => ({ value: v, label: t(`connect.tool.${v}`) }))}>
        <TabsContent value={tool} className="my-connect__body">
          {all === undefined ? (
            <DataState query={keys} />
          ) : (
            <div className="my-connect__pick">
              {key === undefined ? (
                <p className="my-note">
                  {t('connect.noKey')}
                  {canIssue ? (
                    <>
                      {' · '}
                      <AppLinkTo link={myKeysLink()} state={{ create: true }} className="link">
                        {t('connect.issue')}
                      </AppLinkTo>
                    </>
                  ) : null}
                </p>
              ) : (
                <Field label={t('connect.key')} htmlFor={ids.key}>
                  <Select id={ids.key} value={key.id} onChange={(e) => setKeyId(e.target.value)}>
                    {active.map((k) => (
                      <option key={k.id} value={k.id}>
                        {k.name}
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
              {models.length > 0 ? (
                <Field label={t('connect.model')} htmlFor={ids.model}>
                  <Select id={ids.model} value={picked} onChange={(e) => setModel(e.target.value)}>
                    {models.map((m) => (
                      <option key={m} value={m}>
                        {m}
                      </option>
                    ))}
                  </Select>
                </Field>
              ) : null}
              {names.length > 0 ? (
                <Field label={t('connect.project')} htmlFor={ids.project}>
                  <Select id={ids.project} value={named ?? ''} onChange={(e) => setProject(e.target.value === '' ? null : e.target.value)}>
                    {must ? null : <option value="">{t('connect.noProject')}</option>}
                    {names.map((p) => (
                      <option key={p} value={p}>
                        {p}
                      </option>
                    ))}
                  </Select>
                </Field>
              ) : null}
            </div>
          )}
          {models.length === 0 ? (
            <p className="my-note">{t('connect.noModel')}</p>
          ) : (
            <>
              <p className="my-connect__base">
                <span className="my-note">{t('connect.base')}</span>
                <span className="mono">{tool === 'claude' ? base : `${base}/v1`}</span>
                <CopyButton text={tool === 'claude' ? base : `${base}/v1`} />
              </p>
              <div className="my-code">
                <pre className="my-code__text" aria-label={t('connect.code')} tabIndex={0}>
                  <code>{code}</code>
                </pre>
                <div className="my-code__copy">
                  <CopyButton text={code} label={t('connect.copyCode')} showLabel variant="secondary" size="sm" />
                </div>
              </div>
              {tool === 'claude' && named !== null && beyondAscii(named) ? <Note>{t('connect.asciiOnly', { name: named })}</Note> : null}
              <p className="my-note">
                <Trans t={t} i18nKey="connect.placeholder" values={{ holder: KEY_HOLDER }} components={{ c: <span className="mono" /> }} />
              </p>
            </>
          )}
        </TabsContent>
      </Tabs>
    </section>
  )
}
