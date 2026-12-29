import { useTranslation } from 'react-i18next'
import { fmtClock, fmtDay } from '../../lib/format'
import { accountLink, callLink, projectLink, type Search } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { snapshotNow, type WirePreset } from '../../data'
import { PRESET_NAMES } from '../../data/views/accounts'
import { AppLinkTo } from '../ui/app-link'

const MAX = 32

export function truncateMiddle(name: string, max = MAX): string {
  if (name.length <= max) return name
  const head = Math.ceil((max - 1) / 2)
  const tail = Math.floor((max - 1) / 2)
  return `${name.slice(0, head)}…${name.slice(name.length - tail)}`
}

export function ProjectName({ project, link = true, search, className }: { project: string | null; link?: boolean; search?: Search; className?: string }) {
  const { t } = useTranslation()
  const none = project == null || project === 'none'
  const text = none ? t('common.noProject') : truncateMiddle(project)
  const cls = ['pname', none ? 'pname--none' : undefined, className].filter(Boolean).join(' ')
  const title = !none && project.length > MAX ? project : undefined
  if (!link) return <span className={cls} title={title}>{text}</span>
  return (
    <AppLinkTo link={projectLink(none ? null : project, search)} className={`${cls} id-link`} title={title}>
      {text}
    </AppLinkTo>
  )
}

function endOf(name: string): number {
  const most = Math.min(8, name.length / 2)
  const at = [...name.matchAll(/[-_./@]/g)].map((m) => m.index + 1).find((i) => i < name.length && name.length - i <= most)
  return at ?? name.length - 4
}

export function MidName({ name, className }: { name: string; className?: string }) {
  const cut = name.length > 8 ? endOf(name) : name.length
  return (
    <span className={['midname', monoClass(name), className].filter(Boolean).join(' ')}>
      <span className="midname__head">{name.slice(0, cut)}</span>
      {cut < name.length ? <span className="midname__tail">{name.slice(cut)}</span> : null}
    </span>
  )
}

export function AccountName({ id, link = true, className }: { id: string; link?: boolean; className?: string }) {
  const cls = [monoClass(id), className].filter(Boolean).join(' ')
  if (!link) return <span className={cls}>{id}</span>
  return (
    <AppLinkTo link={accountLink(id)} className={`${cls} id-link`}>
      {id}
    </AppLinkTo>
  )
}

export function presetName(id: string, read: Pick<WirePreset, 'description'> | undefined, t: (key: string) => string): string | null {
  const name = read?.description || PRESET_NAMES.get(id)
  if (!name) return null
  const region = id.endsWith('-intl') || id === 'qwen' ? 'intl' : id === 'qwen-cn' ? 'cn' : null
  return region ? `${name.replace(/\s+(international|china)$/i, '')} ${t(`presetRegion.${region}`)}` : name
}

export function PresetName({ id, read, className }: { id: string; read?: Pick<WirePreset, 'description'>; className?: string }) {
  const { t } = useTranslation()
  const name = presetName(id, read, t)
  return <span className={[name === null ? 'mono' : undefined, className].filter(Boolean).join(' ') || undefined}>{name ?? id}</span>
}

export function CallLink({ id, process, className }: { id: string; process?: string | null; className?: string }) {
  return (
    <AppLinkTo link={callLink(id, process)} className={['mono', 'id-link', className ?? ''].filter(Boolean).join(' ')}>
      {id}
    </AppLinkTo>
  )
}

export function When({ t, seconds = false, inText = false, className }: { t: number; seconds?: boolean; inText?: boolean; className?: string }) {
  const { i18n } = useTranslation()
  return (
    <span className={['when tnum', className ?? ''].filter(Boolean).join(' ')}>
      <span className="when__day">{fmtDay(t, snapshotNow(), i18n.language, inText)}</span> <span>{fmtClock(t, seconds)}</span>
    </span>
  )
}

export function WhenRange({ from, to, inText }: { from: number; to: number; inText?: boolean }) {
  const sameDay = new Date(from).toDateString() === new Date(to).toDateString()
  return (
    <>
      <When t={from} inText={inText} />
      {' – '}
      {sameDay ? <span className="when tnum">{fmtClock(to)}</span> : <When t={to} inText={inText} />}
    </>
  )
}
