import { Fragment, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ProjectName } from '../../components/data/names'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { pagesProvided } from '../../data'
import { NS } from './i18n'

/** Projects of a list shown before the rest fold. */
const PROJECTS = 3

/** A section's heading: heading-16 title and one L2 sentence. */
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

/** Nodes joined the way the page language lists things: "a、b、c" / "a, b, and c". With `open` the list goes on after them, so none is named as the last. */
export function Joined({ items, open = false }: { items: ReactNode[]; open?: boolean }) {
  const { i18n } = useTranslation()
  const zh = i18n.language.startsWith('zh')
  return (
    <>
      {items.map((x, i) => (
        <Fragment key={i}>
          {i === 0 ? null : zh ? '、' : open || i < items.length - 1 ? ', ' : items.length > 2 ? ', and ' : ' and '}
          {x}
        </Fragment>
      ))}
    </>
  )
}

/** Projects by name, each opening its page; past a few, the rest are one press away. */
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

/** Whether something is on: green when it is, gray when it is not. */
export const State = ({ on, children }: { on: boolean; children: ReactNode }) => (
  <Badge size="md" tone={on ? 'green' : 'gray'}>
    {children}
  </Badge>
)

/** A panel under the section's heading: `sub` says how it stands beside the title, `actions` sit on the right; without a body it is one line. */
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

/** A label and its value on one row; `note` is one line under the label. */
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
