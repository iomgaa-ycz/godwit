import { useNavigate } from '@tanstack/react-router'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import type { MouseEvent, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { fmtInt } from '../../lib/format'
import { hrefOf, type AppLink } from '../../lib/links'
import { AppLinkTo } from '../ui/app-link'
import { buttonClass } from '../ui/button'
import { rowPress } from '../ui/row-press'
import { ScrollX } from '../ui/scroll-x'

export interface Column<T> {
  key: string
  header: ReactNode
  cell: (row: T) => ReactNode
  /** Right-aligned tabular figures. */
  num?: boolean
  /** The row's identity: L1 500. At most one. */
  primary?: boolean
  /** The one answer column: L1 400. At most one. */
  answer?: boolean
  /** Under the identity's link and outside it: what a narrow row keeps there that has a button of its own. */
  under?: (row: T) => ReactNode
  width?: number | string
  className?: string
}

/** Rows under one name (the accounts of a model), opened and closed by its band. */
export interface TableGroup<T> {
  key: string
  /** The address of the group on the page, to scroll to it. */
  id: string
  label: ReactNode
  /** Beside the name, open or closed: how many can take calls, and what is wrong, so a closed group hides no problem. */
  meta?: ReactNode
  rows: T[]
  open: boolean
  onToggle: () => void
}

/**
 * The table (6–8 columns), always inside a flush panel. Rows open their
 * detail when `rowLink` is given: the whole row is clickable, and the primary
 * cell holds a real link for keyboard and middle-click. An empty table keeps
 * its header and says why in one line (`empty`). `groups` splits the body
 * under bands that open and close (the account table by model).
 * `resetScroll={false}` is for rows that open a panel over the page rather than
 * another page; with `rowId` that panel can give the focus back (`rowLinkOf`).
 */
export function DataTable<T>({
  columns,
  rows,
  rowKey,
  rowLink,
  rowClass,
  rowId,
  resetScroll = true,
  empty,
  groups,
  label,
}: {
  columns: Column<T>[]
  rows?: T[]
  rowKey: (row: T) => string
  rowLink?: (row: T) => AppLink
  rowClass?: (row: T) => string | undefined
  /** Marks each row with what it is about, for `rowLinkOf`. */
  rowId?: (row: T) => string
  /** False keeps the page where it is scrolled when a row is opened. */
  resetScroll?: boolean
  empty?: ReactNode
  /** Instead of `rows`: groups of rows. */
  groups?: TableGroup<T>[]
  label?: string
}) {
  const navigate = useNavigate()
  const open = (e: MouseEvent, link: AppLink) => {
    if (e.metaKey || e.ctrlKey) {
      window.open(hrefOf(link), '_blank', 'noopener,noreferrer')
      return
    }
    void navigate({ to: link.to, params: link.params, search: link.search, resetScroll } as unknown as Parameters<typeof navigate>[0])
  }
  const body = (list: T[]) =>
    list.map((r) => {
      const link = rowLink?.(r)
      return (
        <tr key={rowKey(r)} data-row-id={rowId?.(r)} className={[link ? 'is-clickable' : '', rowClass?.(r) ?? ''].filter(Boolean).join(' ') || undefined} {...(link ? rowPress((e) => open(e, link)) : {})}>
          {columns.map((c) => (
            <td key={c.key} className={[c.num ? 'num' : '', c.primary ? 'table__primary' : '', c.answer ? 'table__answer' : '', c.className ?? ''].filter(Boolean).join(' ') || undefined}>
              {c.primary && link ? (
                <AppLinkTo link={link} className="row-link" resetScroll={resetScroll}>
                  {c.cell(r)}
                </AppLinkTo>
              ) : (
                c.cell(r)
              )}
              {c.under?.(r)}
            </td>
          ))}
        </tr>
      )
    })
  const none = groups ? groups.every((g) => g.rows.length === 0) : !rows?.length
  return (
    <ScrollX>
      <table className={groups ? 'table table--grouped' : 'table'} aria-label={label}>
        <thead>
          <tr>
            {columns.map((c) => (
              <th key={c.key} scope="col" className={[c.num ? 'num' : '', c.className ?? ''].filter(Boolean).join(' ') || undefined} style={c.width != null ? { width: c.width } : undefined}>
                {c.header}
              </th>
            ))}
          </tr>
        </thead>
        {none ? (
          <tbody>
            <tr className="is-empty">
              <td colSpan={columns.length}>
                <span className="empty-line empty-line--cell">{empty}</span>
              </td>
            </tr>
          </tbody>
        ) : groups ? (
          groups.map((g) => (
            <tbody key={g.key} id={g.id} className="tgroup">
              <tr className="tgroup__head">
                <th colSpan={columns.length} scope="rowgroup">
                  <button type="button" className="tgroup__toggle" aria-expanded={g.open} onClick={g.onToggle}>
                    <ChevronRight size={14} strokeWidth={2} className="tgroup__chev" aria-hidden="true" />
                    <span className="tgroup__name">{g.label}</span>
                    {g.meta}
                  </button>
                </th>
              </tr>
              {g.open ? body(g.rows) : null}
            </tbody>
          ))
        ) : (
          <tbody>{body(rows ?? [])}</tbody>
        )}
      </table>
    </ScrollX>
  )
}

/** The link of the row a table marked with `id` (`rowId`), while it is on the page. */
export const rowLinkOf = (id: string): HTMLElement | null =>
  [...document.querySelectorAll<HTMLElement>('[data-row-id]')].find((row) => row.dataset.rowId === id)?.querySelector<HTMLElement>('.row-link') ?? null

/** Paging under a table: "第 1–50 条，共 18,402 条" and previous / next. */
export function Pager({ page, pages, total, pageSize, linkOf }: { page: number; pages: number; total: number; pageSize: number; linkOf: (page: number) => AppLink }) {
  const { t, i18n } = useTranslation()
  if (total <= pageSize) return null
  const from = (page - 1) * pageSize + 1
  const to = Math.min(total, page * pageSize)
  return (
    <div className="pager">
      <span className="pager__text">{t('common.page', { from: fmtInt(from, i18n.language), to: fmtInt(to, i18n.language), total: fmtInt(total, i18n.language) })}</span>
      <span className="pager__btns">
        {page > 1 ? (
          <AppLinkTo link={linkOf(page - 1)} className={buttonClass('secondary', 'sm', true)} aria-label={t('common.prev')}>
            <ChevronLeft size={16} strokeWidth={2} aria-hidden="true" />
          </AppLinkTo>
        ) : (
          <span className={buttonClass('secondary', 'sm', true, 'is-disabled')} aria-disabled="true">
            <ChevronLeft size={16} strokeWidth={2} aria-hidden="true" />
          </span>
        )}
        {page < pages ? (
          <AppLinkTo link={linkOf(page + 1)} className={buttonClass('secondary', 'sm', true)} aria-label={t('common.next')}>
            <ChevronRight size={16} strokeWidth={2} aria-hidden="true" />
          </AppLinkTo>
        ) : (
          <span className={buttonClass('secondary', 'sm', true, 'is-disabled')} aria-disabled="true">
            <ChevronRight size={16} strokeWidth={2} aria-hidden="true" />
          </span>
        )}
      </span>
    </div>
  )
}
