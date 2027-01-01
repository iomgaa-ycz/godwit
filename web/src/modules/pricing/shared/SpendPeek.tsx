import type { ReactNode } from 'react'
import { useMoneyNotes } from '../../../components/money/RateNote'
import { FigurePeek, type FigureRow } from '../../../components/ui/figure'
import type { RateFields } from '../../../data'
import { GapLink, gapsIn, type Gaps } from './Spend'

interface SpendPeekProps {
  title: string
  rates: RateFields
  audience: 'admin' | 'member'
  plan?: boolean
  rows?: readonly FigureRow[]
  gaps?: Gaps
  children: ReactNode
}

function RatedPeek({ title, rates, audience, plan, rows, gaps, children }: SpendPeekProps) {
  const missing = gaps === undefined ? [] : gapsIn(audience, gaps.counts).map((gap) => <GapLink key={gap.gap} {...gap} audience={audience} search={gaps.search} apart />)
  return (
    <FigurePeek title={title} rows={rows} notes={[...missing, ...useMoneyNotes(rates, audience, plan)]}>
      {children}
    </FigurePeek>
  )
}

export function SpendPeek({ rates, ...rest }: Omit<SpendPeekProps, 'rates'> & { rates: RateFields | undefined }) {
  return rates === undefined || rates.currency === null ? <>{rest.children}</> : <RatedPeek rates={rates} {...rest} />
}
