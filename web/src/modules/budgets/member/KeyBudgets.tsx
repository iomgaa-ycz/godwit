import { Plus } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../../components/account/BrowserOnly'
import { DataState, StaleNote } from '../../../components/blocks/DataState'
import { Button } from '../../../components/ui/button'
import { isUsableFocusTarget } from '../../../components/ui/overlay'
import { useMyBudgets, useMySources, type MyBudgetsAnswer, type MyOwnBudget } from '../../../data'
import { modelKey } from '../../../data/views/accounts'
import { useHasPermission, type MyKeySlotProps } from '../../../runtime'
import { BudgetConfirm } from '../shared/BudgetConfirm'
import { BudgetForm } from '../shared/BudgetForm'
import { NS_BUDGETS } from '../shared/i18n'
import { withExpiry } from '../shared/rules'
import { useBudgetWords } from '../shared/words'
import { BudgetGroup } from './BudgetGroup'
import { BudgetNotes } from './BudgetNotes'
import { NS_BUDGETS_MEMBER } from './i18n'
import { useOwnKeys } from './keys'
import { pickForKey } from './pick'

const EVERY_MS = 15_000

type Act = 'reset' | 'delete'

function Compose({ keyId, rule = null, name = null, settings, onClose }: { keyId: string; rule?: MyOwnBudget | null; name?: string | null; settings: MyBudgetsAnswer; onClose: () => void }) {
  const { t } = useTranslation(NS_BUDGETS)
  const sources = useMySources({ enabled: rule === null }).data?.sources
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => box.current?.focus({ preventScroll: true }), [])
  const common = { audience: 'member', settings, onDone: onClose, onCancel: onClose } as const
  const models = sources && [...new Map(sources.flatMap((s) => s.models).map((m) => [modelKey(m), m])).values()]
  return (
    <div className="mbud-form" ref={box} tabIndex={-1}>
      <h3 className="mbuds__title">{t(rule ? 'form.title.edit' : 'form.title.create')}</h3>
      {name === null ? null : <p className="mbud__said">{name}</p>}
      {rule ? <BudgetForm {...common} rule={rule} /> : <BudgetForm {...common} start={{ kind: 'key', key: keyId }} targets={null} catalog={models ? { models } : null} />}
    </div>
  )
}

export function KeyBudgets({ item }: MyKeySlotProps) {
  const { t } = useTranslation(NS_BUDGETS)
  const { t: m } = useTranslation(NS_BUDGETS_MEMBER)
  const query = useMyBudgets({ every: EVERY_MS })
  const { keys, names, expired } = useOwnKeys(true)
  const words = useBudgetWords('member', names)
  const canManage = useHasPermission('keys.manage_own')
  const [composing, setComposing] = useState<'create' | { edit: string } | null>(null)
  const [asked, setAsked] = useState<{ act: Act; rule: MyOwnBudget } | null>(null)
  const section = useRef<HTMLElement>(null)
  const opener = useRef<HTMLElement | null>(null)

  const parent = keys?.find((k) => k.id === item.parent_id)
  const live = item.status === 'active' && (parent === undefined || parent.status === 'active')
  if (query.data === undefined) return <DataState query={query} />
  const settings = query.data
  const picked = pickForKey({ ...settings, own: withExpiry(settings.own, expired) }, item, live)
  const rules = [...picked.key, ...picked.parent, ...picked.personal, ...picked.shared]
  if (!live && rules.length === 0) return null

  const canChange = canManage && live
  const isOwn = (rule: MyOwnBudget) => rule.editable && rule.managed_by === 'member'
  const closeForm = () => {
    setComposing(null)
    section.current?.focus({ preventScroll: true })
  }
  const ask = (act: Act, rule: MyOwnBudget, from: HTMLElement) => {
    opener.current = from
    setAsked({ act, rule })
  }
  const acts = (rule: MyOwnBudget) => {
    if (!canManage || !isOwn(rule)) return null
    const label = (act: string) => m('actOn', { act, name: words.name(rule) })
    return (
      <div className="mbud__acts">
        {canChange && !rule.target_missing ? (
          <>
            <Button variant="secondary" size="xs" aria-label={label(m('edit'))} onClick={() => setComposing({ edit: rule.id })}>
              {m('edit')}
            </Button>
            <Button variant="secondary" size="xs" aria-label={label(t('reset.confirm'))} onClick={(e) => ask('reset', rule, e.currentTarget)}>
              {t('reset.confirm')}
            </Button>
          </>
        ) : null}
        <Button variant="tertiary" size="xs" aria-label={label(t('delete.confirm'))} onClick={(e) => ask('delete', rule, e.currentTarget)}>
          {t('delete.confirm')}
        </Button>
      </div>
    )
  }
  const form = (rule: MyOwnBudget) =>
    canChange && isOwn(rule) && !rule.target_missing && typeof composing === 'object' && composing?.edit === rule.id ? (
      <li key={rule.id} className="mbud">
        <Compose keyId={item.id} rule={rule} name={words.name(rule)} settings={settings} onClose={closeForm} />
      </li>
    ) : null
  const group = { settings, names, here: item.id }

  return (
    <section className="mbuds" ref={section} tabIndex={-1} aria-label={t('title')}>
      <div className="mbuds__bar">
        <h3 className="mbuds__title">
          {t('title')} <span className="mbuds__hint tnum">{t('count', { count: rules.length, n: rules.length })}</span>
        </h3>
        {canChange && composing !== 'create' ? (
          <span className="mbuds__new">
            <BrowserOnly>{t('browserOnly')}</BrowserOnly>
            <Button variant="secondary" size="sm" onClick={() => setComposing('create')}>
              <Plus size={14} strokeWidth={2} aria-hidden="true" />
              {t('form.title.create')}
            </Button>
          </span>
        ) : null}
      </div>
      <StaleNote query={query} />
      {canChange && composing === 'create' ? <Compose keyId={item.id} settings={settings} onClose={closeForm} /> : null}
      {picked.key.length === 0 && composing !== 'create' ? <p className="keys-note">{m('noneOnKey')}</p> : null}
      <BudgetGroup {...group} of={item.parent_id === null ? 'key' : 'child'} rules={picked.key} whole acts={acts} instead={form} />
      {live ? null : <p className="keys-note">{t('failed.inactive')}</p>}
      <BudgetGroup {...group} of="parent" rules={picked.parent} />
      <BudgetGroup {...group} of="personal" rules={picked.personal} />
      <BudgetGroup {...group} of="shared" rules={picked.shared} />
      <BudgetNotes rules={rules} settings={settings} />
      {(['reset', 'delete'] as const).map((act) => (
        <BudgetConfirm
          key={act}
          act={act}
          audience="member"
          target={asked?.act === act ? asked.rule : null}
          name={asked ? words.name(asked.rule) : ''}
          onClose={() => setAsked(null)}
          onDone={() => {
            if (act === 'delete') opener.current = section.current
          }}
          returnFocus={() => (opener.current && isUsableFocusTarget(opener.current) ? opener.current : section.current)}
        />
      ))}
    </section>
  )
}
