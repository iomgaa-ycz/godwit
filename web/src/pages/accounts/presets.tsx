import { useTranslation } from 'react-i18next'
import { VendorIcon } from '../../components/data/marks'
import { AppLinkTo } from '../../components/ui/app-link'
import type { WirePreset } from '../../data'
import { CUSTOM_ENTRIES, type Entry } from '../../data/views/form'
import { plainLink } from '../../lib/links'
import { presetName } from '../../components/data/names'
import { hostOf } from './bits'
import { NS } from './i18n'

/** The group a preset sits in; one a newer gateway adds is shown after the known three. */
const GROUPS = ['plan', 'payg', 'login'] as const

/** The one line under a name: where it connects, or how it signs in. */
export function presetLine(e: Entry, t: (k: string) => string): string {
  if (e.kind === 'custom') return t(e.adapter === 'anthropic' ? 'presets.anthropicLine' : 'presets.openaiLine')
  if (e.preset.auth === 'device_code') return t('presets.codexLine')
  const base = e.preset.settings.base_url
  return typeof base === 'string' ? hostOf(base) : ''
}

/** The name of an entry in the page's language. */
export const entryName = (e: Entry, t: (k: string) => string): string => (e.kind === 'custom' ? t(e.adapter === 'anthropic' ? 'presets.anthropic' : 'presets.openai') : (presetName(e.preset.id, e.preset, t) ?? e.preset.id))

function Card({ id, entry, title }: { id: string; entry: Entry; title: string }) {
  const { t } = useTranslation(NS)
  const host = entry.kind === 'preset' && entry.preset.auth === 'key'
  return (
    <li>
      <AppLinkTo link={plainLink('/accounts/new', { preset: id })} className="acct-preset">
        <VendorIcon preset={entry.kind === 'preset' ? entry.preset.id : null} size={40} tile />
        <span className="acct-preset__text">
          <span className="acct-preset__name">{title}</span>
          <span className={host ? 'acct-preset__line mono' : 'acct-preset__line'}>{presetLine(entry, t)}</span>
        </span>
      </AppLinkTo>
    </li>
  )
}

/**
 * Step 1 of 添加账号: the gateway's presets as cards by group, then the two
 * custom endpoints. A card is a link to step 2 (`?preset=`).
 */
export function PresetGrid({ presets }: { presets: readonly WirePreset[] }) {
  const { t } = useTranslation(NS)
  const rest = presets.filter((p) => !GROUPS.some((g) => g === p.group))
  const groups = [...GROUPS.map((g) => ({ key: g, title: t(`presetGroup.${g}`), list: presets.filter((p) => p.group === g) })), { key: 'more', title: t('presets.more'), list: rest }].filter((g) => g.list.length > 0)
  return (
    <div className="acct-presets" aria-label={t('presets.groups')}>
      {groups.map((g) => (
        <section key={g.key} className="acct-presets__group" aria-labelledby={`acct-pg-${g.key}`}>
          <h2 id={`acct-pg-${g.key}`} className="acct-presets__title">
            {g.title}
          </h2>
          <ul className="acct-presets__grid">
            {g.list.map((p) => {
              const entry: Entry = { kind: 'preset', preset: p }
              return <Card key={p.id} id={p.id} entry={entry} title={entryName(entry, t)} />
            })}
          </ul>
        </section>
      ))}
      <section className="acct-presets__group" aria-labelledby="acct-pg-custom">
        <h2 id="acct-pg-custom" className="acct-presets__title">
          {t('presets.other')}
        </h2>
        <ul className="acct-presets__grid">
          {CUSTOM_ENTRIES.map((c) => {
            const entry: Entry = { kind: 'custom', adapter: c.adapter }
            return <Card key={c.id} id={c.id} entry={entry} title={entryName(entry, t)} />
          })}
        </ul>
      </section>
    </div>
  )
}
