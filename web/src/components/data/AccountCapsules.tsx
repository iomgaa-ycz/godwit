import { useTranslation } from 'react-i18next'
import type { WireAccount } from '../../data'
import { bucketOf } from '../../data/views/accounts'
import { Tooltip } from '../ui/tooltip'

function capsuleClass(a: WireAccount): string {
  const bucket = bucketOf(a)
  if (bucket === 'attention') return 'capsule pat-locked-hole'
  if (a.state === 'breaker_open' || a.state === 'half_open') return 'capsule pat-breaker-stripe'
  if (bucket === 'resting') return 'capsule pat-cool-stripe'
  if (a.state === 'quota_tight') return 'capsule pat-tight-notch'
  return 'capsule capsule--ok'
}

export function AccountCapsules({ accounts }: { accounts: readonly WireAccount[] }) {
  const { t } = useTranslation()
  if (accounts.length === 0) return null
  const ordered = [...accounts].sort((a, b) => {
    const rank = (x: WireAccount) => {
      const bk = bucketOf(x)
      if (bk === 'normal') return x.state === 'quota_tight' ? 1 : 0
      if (bk === 'resting') return 2
      return 3
    }
    return rank(a) - rank(b) || a.id.localeCompare(b.id)
  })
  return (
    <div className="capsules" aria-label={t('nav.accounts')}>
      {ordered.map((a) => (
        <Tooltip
          key={a.id}
          delay={0}
          content={
            <span>
              <span className="mono">{a.id}</span> · {t(`state.${a.state}`)}
            </span>
          }
        >
          <span className={capsuleClass(a)} tabIndex={0} role="img" aria-label={`${a.id} ${t(`state.${a.state}`)}`} />
        </Tooltip>
      ))}
    </div>
  )
}
