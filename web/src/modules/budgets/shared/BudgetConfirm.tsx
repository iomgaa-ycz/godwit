import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../../components/account/BrowserOnly'
import { AlertDialog } from '../../../components/ui/dialog'
import { Note } from '../../../components/ui/note'
import { deleteBudget, deleteMyBudget, resetBudget, resetMyBudget, useTeamWrite } from '../../../data'
import { NS_BUDGETS } from './i18n'
import { budgetProblem } from './problem'
import type { AnyBudget, Audience } from './rules'

const RUNS = {
  reset: { admin: resetBudget, member: resetMyBudget },
  delete: { admin: deleteBudget, member: deleteMyBudget },
} as const

interface BudgetConfirmProps {
  act: 'reset' | 'delete'
  audience: Audience
  target: Pick<AnyBudget, 'id'> | null
  name: string
  onClose: () => void
  onDone?: (id: string) => void
  returnFocus?: () => HTMLElement | null
}

export function BudgetConfirm({ act, audience, target, name, onClose, onDone, returnFocus }: BudgetConfirmProps) {
  const { t } = useTranslation(NS_BUDGETS)
  const [run, state, reset] = useTeamWrite<[string], unknown>('budget', RUNS[act][audience])
  const close = () => {
    reset()
    onClose()
  }
  const confirm = async () => {
    if (target === null || (await run(target.id)) === null) return
    onDone?.(target.id)
    close()
  }
  const failed = budgetProblem(t, state, act)
  return (
    <AlertDialog
      open={target !== null}
      onOpenChange={(open) => {
        if (!open && !state.pending) close()
      }}
      title={t(`${act}.title`, { name })}
      description={t(`${act}.warn`)}
      cancelLabel={t('cancel')}
      confirmLabel={t(`${act}.confirm`)}
      pending={state.pending}
      returnFocus={returnFocus}
      onConfirm={() => void confirm()}
    >
      <BrowserOnly>{t('browserOnly')}</BrowserOnly>
      {failed ? <Note tone="error">{failed}</Note> : null}
    </AlertDialog>
  )
}
