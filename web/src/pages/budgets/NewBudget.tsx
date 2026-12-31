import { useTranslation } from 'react-i18next'
import { Note } from '../../components/ui/note'
import { Sheet } from '../../components/ui/sheet'
import type { BudgetsAnswer } from '../../data'
import { BudgetForm, type BudgetTargets } from '../../modules/budgets/shared/BudgetForm'
import type { BudgetTarget } from '../../modules/budgets/shared/form'
import { NS_BUDGETS } from '../../modules/budgets/shared/i18n'
import { NS } from './i18n'
import { useCatalog, useTargets } from './roster'

const withLabelled = (list: BudgetTargets['users'], id: string | undefined): BudgetTargets['users'] => (id === undefined || list.some((x) => x.id === id) ? list : [...list, { id, label: id }])

const including = ({ project, user, key }: BudgetTarget, { projects, users, keys }: BudgetTargets): BudgetTargets => ({
  projects: project === undefined || projects.includes(project) ? projects : [...projects, project],
  users: withLabelled(users, user),
  keys: withLabelled(keys, key),
})

export function NewBudget({ settings, start, onDone, onClose, returnFocus }: { settings: BudgetsAnswer; start: BudgetTarget; onDone: (id: string) => void; onClose: () => void; returnFocus: () => HTMLElement | null }) {
  const { t } = useTranslation(NS)
  const { t: b } = useTranslation(NS_BUDGETS)
  const { targets, isShort } = useTargets()
  const { catalog, isShort: isAliasShort } = useCatalog()
  return (
    <Sheet open onOpenChange={(open) => (open ? undefined : onClose())} keepOpenOn={() => true} returnFocus={returnFocus} className="sheet sheet--floating budg-sheet" title={b('form.title.create')} description={t('create.sub')}>
      {isShort ? <Note>{t('create.shortLists')}</Note> : null}
      {isAliasShort ? <Note>{t('create.shortAliases')}</Note> : null}
      <BudgetForm audience="admin" settings={settings} start={start} targets={including(start, targets)} catalog={catalog} onDone={(saved) => onDone(saved.id)} onCancel={onClose} />
    </Sheet>
  )
}
