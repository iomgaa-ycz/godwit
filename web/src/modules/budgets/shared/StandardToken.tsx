import { useTranslation } from 'react-i18next'
import { Hint } from '../../../components/ui/hint'
import type { TokenWeights } from '../../../data'
import { NS_BUDGETS } from './i18n'
import { useBudgetWords } from './words'

export function StandardToken({ weights }: { weights: TokenWeights }) {
  const { t } = useTranslation(NS_BUDGETS)
  const words = useBudgetWords('admin')
  return (
    <Hint
      text={
        <>
          <span className="term-tip__name">{words.weights(weights)}</span>
          {t('weights.apart')}
        </>
      }
    >
      {t('weights.term')}
    </Hint>
  )
}
