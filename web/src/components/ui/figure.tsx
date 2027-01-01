import type { ReactNode } from 'react'
import { Peek } from './peek'

export interface FigureRow {
  name: ReactNode
  value: ReactNode
}

interface FigureCardProps {
  title: ReactNode
  rows?: readonly FigureRow[]
  notes?: readonly ReactNode[]
}

function FigureCard({ title, rows = [], notes = [] }: FigureCardProps) {
  return (
    <div className="figcard">
      <strong>{title}</strong>
      {rows.length === 0 ? null : (
        <dl className="figcard__rows">
          {rows.map(({ name, value }, i) => (
            <div key={i}>
              <dt>{name}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      )}
      {notes.length === 0 ? null : (
        <ul className="figcard__notes">
          {notes.map((note, i) => (
            <li key={i}>{note}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

export function FigurePeek({ children, ...card }: FigureCardProps & { children: ReactNode }) {
  return (
    <Peek card content={<FigureCard {...card} />}>
      <button type="button" className="peek figure">
        {children}
        <i className="figure__dot" aria-hidden="true" />
      </button>
    </Peek>
  )
}
