import { Trans, useTranslation } from 'react-i18next'
import type { RateFields } from '../../data'
import { Na } from '../ui/page'
import { moneyText, shownIn, type Known, type Precision } from './amount'
import { NS_MONEY } from './i18n'
import './money.css'

export function Money({ amount, rates, precision = 'total', lead = false }: { amount: Known; rates: RateFields; precision?: Precision; lead?: boolean }) {
  const { t, i18n } = useTranslation(NS_MONEY)
  const shown = shownIn(rates)
  if (shown === null) return <Na />
  const { text, sign } = moneyText(amount, shown, i18n.language, precision)
  return (
    <span className={lead ? 'spend-lead' : 'tnum'}>
      {sign === 'exact' ? text : <Trans t={t} i18nKey={sign} values={{ amount: text }} components={{ q: <span className="spend-bound" /> }} />}
    </span>
  )
}
