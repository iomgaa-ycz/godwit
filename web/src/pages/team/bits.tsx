import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'
import { Badge } from '../../components/ui/badge'
import type { TeamUser } from '../../data'
import { parseGoDuration } from '../../data/views/settings'
import { fmtDur } from '../../lib/format'
import { NS } from './i18n'

export type UserAct = 'role' | 'password' | 'enable' | 'disable'

export function RoleBadge({ role }: { role: TeamUser['role'] }) {
  const { t } = useTranslation(NS)
  return <Badge tone="gray">{t(`role.${role}`)}</Badge>
}

export function UserStatus({ user }: { user: TeamUser }) {
  const { t } = useTranslation(NS)
  if (user.status === 'disabled') return <span className="team-quiet">{t('members.status.disabled')}</span>
  return user.must_change_password ? <Badge tone="amber">{t('members.change')}</Badge> : <span className="team-soft">{t('members.status.active')}</span>
}

export const actsOf = (user: TeamUser, self: boolean): UserAct[] => (user.status === 'disabled' ? ['enable'] : self ? ['role', 'disable'] : ['role', 'password', 'disable'])

export function deadlineWord(deadline: string, t: TFunction): string {
  const ms = deadline === 'none' ? 0 : parseGoDuration(deadline)
  return ms === null ? deadline : ms === 0 ? t('projects.noDeadline') : fmtDur(ms, t, true)
}
