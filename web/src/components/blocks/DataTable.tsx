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
  tag?: string
  cell: (row: T) => ReactNode
  num?: boolean
  primary?: boolean
  answer?: boolean
  under?: (row: T) => ReactNode
  width?: number | string
  fit?: boolean
  className?: string
}

export interface TableGroup<T> {
  key: string
  id: string
  label: ReactNode
  meta?: ReactNode
  rows: T[]
  open: boolean
  onToggle: () => void
}

const cellClass = <T,>(c: Column<T>, ...more: string[]): string | undefined => [c.num ? 'num' : '', ...more, c.fit ? 'table__fit' : '', c.className ?? ''].filter(Boolean).join(' ') || undefined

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
  rowId?: (row: T) => string
  resetScroll?: boolean
  empty?: ReactNode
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
            <td key={c.key} data-tag={c.tag} className={cellClass(c, c.primary ? 'table__primary' : '', c.answer ? 'table__answer' : '')}>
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
              <th key={c.key} scope="col" className={cellClass(c)} style={c.width != null ? { width: c.width } : undefined}>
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

export const rowLinkOf = (id: string): HTMLElement | null =>
  [...document.querySelectorAll<HTMLElement>('[data-row-id]')].find((row) => row.dataset.rowId === id)?.querySelector<HTMLElement>('.row-link') ?? null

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
