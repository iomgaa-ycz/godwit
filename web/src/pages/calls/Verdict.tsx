import { useTranslation } from 'react-i18next'
import { OutcomeWord } from '../../components/data/Outcome'
import type { CallDetail } from '../../data'
import { NS } from './i18n'

export function Verdict({ call }: { call: CallDetail }) {
  const { t } = useTranslation(NS)
  const ending = call.segment === 'other' && call.outcome !== null && call.outcome !== 'refused' ? t(`outcome.${call.outcome}`) : null
  return (
    <>
      <OutcomeWord call={call} />
      {ending ? <span className="calls-ending"> · {ending}</span> : null}
    </>
  )
}
