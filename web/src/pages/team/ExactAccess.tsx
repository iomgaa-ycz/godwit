import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { PickList } from '../../components/keys/PickList'
import { Disclosure } from '../../components/ui/disclosure'
import { Segmented } from '../../components/ui/segmented'
import type { TeamGroup, TeamUser } from '../../data'
import { poolModels, type PoolAccount } from '../../data/views/rules'
import type { GroupDraft, GroupEdits } from './access'
import { NS } from './i18n'
import '../../components/keys/keys.css'

const join = (a: readonly string[], b: readonly string[]): string[] => [...new Set([...a, ...b])].sort()

/** Under the canvas: the accounts named one by one, every account at once, the models and the members of the group. */
export function ExactAccess({ group, draft, pool, users, onChange }: { group: TeamGroup; draft: GroupDraft; pool: readonly PoolAccount[]; users: TeamUser[] | undefined; onChange: (e: GroupEdits) => void }) {
  const { t } = useTranslation(NS)
  const { sources, models, members } = draft
  const live = { accounts: pool.map((a) => a.id), models: poolModels(pool) }
  const lost = (list: readonly string[]) => (o: string) => (list.includes(o) ? null : t('exact.lost'))
  const mono = (o: string) => <span className="mono">{o}</span>
  // The list ticks usernames, the write names IDs; without the users only those already in the group can be told.
  const people = users ?? group.members.map((m) => ({ id: m.user_id, username: m.username, status: 'active' as const }))
  const known = (id: string): string => people.find((u) => u.id === id)?.username ?? group.members.find((m) => m.user_id === id)?.username ?? id
  const idOf = (name: string): string => people.find((u) => u.username === name)?.id ?? group.members.find((m) => m.username === name)?.user_id ?? name
  const offered = people.filter((u) => u.status === 'active' || members.includes(u.id)).map((u) => u.username)
  const hint = t('exact.hint', {
    accounts: sources.all ? t('exact.accountsAll') : t('exact.accountsN', { n: sources.accounts.length }),
    models: models.all ? t('exact.modelsAll') : t('exact.modelsN', { n: models.models.length }),
    members: t('exact.membersN', { n: members.length }),
  })
  return (
    <Disclosure className="team-exact" summary={t('exact.title')} hint={hint}>
      <div className="team-exact__grid">
        <Part
          title={t('exact.sources')}
          control={
            <Segmented
              label={t('exact.sources')}
              value={sources.all ? 'all' : 'some'}
              onChange={(v) => onChange({ sources: { ...sources, all: v === 'all' } })}
              options={[
                { value: 'some', label: t('exact.byList') },
                { value: 'all', label: t('exact.all') },
              ]}
            />
          }
        >
          {sources.all ? (
            <p className="team-quiet">{t('exact.allOn')}</p>
          ) : (
            <PickList legend={t('canvas.named')} options={join(live.accounts, sources.accounts)} picked={sources.accounts} onChange={(accounts) => onChange({ sources: { ...sources, accounts } })} label={mono} aside={lost(live.accounts)} />
          )}
        </Part>
        <Part
          title={t('exact.models')}
          control={
            <Segmented
              label={t('exact.models')}
              value={models.all ? 'all' : 'some'}
              onChange={(v) => onChange({ models: { ...models, all: v === 'all' } })}
              options={[
                { value: 'all', label: t('exact.allModels') },
                { value: 'some', label: t('exact.some') },
              ]}
            />
          }
        >
          {models.all ? (
            <p className="team-quiet">{t('exact.allModelsOn')}</p>
          ) : (
            <PickList titled legend={t('exact.some')} options={join(live.models, models.models)} picked={models.models} onChange={(picked) => onChange({ models: { ...models, models: picked } })} label={mono} aside={lost(live.models)} />
          )}
        </Part>
        <Part title={t('exact.members')} id="team-members">
          <PickList
            titled
            legend={t('exact.members')}
            options={join(offered, members.map(known))}
            picked={members.map(known)}
            onChange={(names) => onChange({ members: names.map(idOf) })}
            label={(o) => o}
            aside={(o) => (people.find((u) => u.username === o)?.status === 'disabled' ? t('exact.disabled') : null)}
          />
        </Part>
      </div>
    </Disclosure>
  )
}

function Part({ title, control, id, children }: { title: string; control?: ReactNode; id?: string; children: ReactNode }) {
  return (
    <section className="team-exact__part" id={id} aria-label={title}>
      <div className="team-exact__head">
        <h3 className="team-exact__title">{title}</h3>
        {control}
      </div>
      {children}
    </section>
  )
}
