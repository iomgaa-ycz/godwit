import { Fragment, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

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
