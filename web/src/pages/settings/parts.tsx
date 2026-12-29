import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ProjectName } from '../../components/data/names'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { Joined } from '../../components/ui/joined'
import { pagesProvided } from '../../data'
import { NS } from './i18n'

export { Joined }

const PROJECTS = 3

export function SectionHead({ id, title, sub }: { id: string; title: ReactNode; sub?: ReactNode }) {
  return (
    <header className="set-sec__head">
      <h2 id={id} className="set-sec__title">
        {title}
      </h2>
      {sub ? <p className="set-sec__sub">{sub}</p> : null}
    </header>
  )
}

export function Projects({ names }: { names: readonly string[] }) {
  const { t } = useTranslation(NS)
  const [all, setAll] = useState(false)
  const shown = all || names.length <= PROJECTS + 1 ? names : names.slice(0, PROJECTS)
  const open = shown.length < names.length
  return (
    <span className="set-projects">
      <span>
        <Joined open={open} items={shown.map((p) => <ProjectName key={p} project={p} link={pagesProvided.project} />)} />
      </span>
      {open ? (
        <Button variant="tertiary" size="xs" onClick={() => setAll(true)}>
          {t('moreProjects', { n: names.length - shown.length })}
        </Button>
      ) : null}
    </span>
  )
}

export const State = ({ on, children }: { on: boolean; children: ReactNode }) => (
  <Badge size="md" tone={on ? 'green' : 'gray'}>
    {children}
  </Badge>
)

export function Card({ id, title, sub, actions, children }: { id: string; title: ReactNode; sub?: ReactNode; actions?: ReactNode; children?: ReactNode }) {
  return (
    <section className={children ? 'panel' : 'panel is-collapsed'} aria-labelledby={id}>
      <header className={sub && actions ? 'panel__head panel__head--two' : 'panel__head'}>
        <div className="panel__title">
          <h3 id={id}>{title}</h3>
          {sub}
        </div>
        {actions ? <div className="panel__actions">{actions}</div> : null}
      </header>
      {children}
    </section>
  )
}

export function Row({ label, note, children }: { label: ReactNode; note?: ReactNode; children: ReactNode }) {
  return (
    <div className="set-row">
      <div className="set-row__label">
        <span>{label}</span>
        {note ? <span className="set-row__note">{note}</span> : null}
      </div>
      <div className="set-row__value">{children}</div>
    </div>
  )
}
