import type { ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { RuleLine, RuleLines } from '../../components/blocks/RuleLines'
import { AccountName } from '../../components/data/names'
import { AppLinkTo } from '../../components/ui/app-link'
import { Hint } from '../../components/ui/hint'
import { Tooltip } from '../../components/ui/tooltip'
import { fmtDur } from '../../lib/format'
import { settingsLink, teamLink, withHash } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useAccounts, useConfig, useTeamProjects, type TeamProject } from '../../data'
import { isPersonalProject, projectRules, type ProjectRules } from '../../data/views/rules'
import { Joined } from '../../components/ui/joined'
import { useHasFeature, useHasPermission } from '../../runtime'
import { NS } from './i18n'
import { KeyWord } from './KeyWord'

type RuleName = 'accounts' | 'models' | 'concurrency' | 'byok' | 'policy' | 'deadline' | 'keys' | 'origin' | 'members'
/** The rules that something other than the project's own fields decides as well; what it is stands behind their name. */
const SHARED: ReadonlySet<RuleName> = new Set(['policy', 'deadline', 'keys'])

/** One rule under its name; one the project left out is the default it gets, muted, with no snippet. */
function Rule({ rule, snippet, muted, children }: { rule: RuleName; snippet?: string; muted?: boolean; children: ReactNode }) {
  const { t } = useTranslation(NS)
  const name = t(`rules.name.${rule}`)
  return (
    <RuleLine name={SHARED.has(rule) ? <Hint text={<Trans t={t} i18nKey={`rules.why.${rule}`} components={{ h: <span className="mono rules__header" /> }} />}>{name}</Hint> : name} snippet={snippet} muted={muted}>
      {children}
    </RuleLine>
  )
}

const ModeLink = ({ mode, children }: { mode: string; children?: ReactNode }) => (
  <AppLinkTo link={withHash(settingsLink('policies'), `policy-${mode}`)} className={[monoClass(mode), 'id-link'].filter(Boolean).join(' ')}>
    {children ?? mode}
  </AppLinkTo>
)

function Accounts({ rules, known }: { rules: ProjectRules; known: ReadonlySet<string> | null }) {
  const { t } = useTranslation(NS)
  if (!rules.accounts) return <Rule rule="accounts" muted>{t('rules.accountsAll')}</Rule>
  const items = rules.accounts.ids.map((id) =>
    known === null || known.has(id) ? (
      <AccountName key={id} id={id} />
    ) : (
      <Tooltip key={id} content={t('rules.accountMissing')}>
        <span className={[monoClass(id), 'rule__missing'].filter(Boolean).join(' ')} tabIndex={0}>
          {id}
        </span>
      </Tooltip>
    ),
  )
  return (
    <Rule rule="accounts" snippet={rules.accounts.snippet}>
      {t('rules.accounts')}
      <Joined items={items} />
    </Rule>
  )
}

function Concurrency({ rules }: { rules: ProjectRules }) {
  const { t } = useTranslation(NS)
  const { t: tc } = useTranslation()
  const c = rules.concurrency
  if (c.snippet === null) return <Rule rule="concurrency" muted>{t('rules.concurrencyAll')}</Rule>
  if (!c.max) return <Rule rule="concurrency" snippet={c.snippet}>{t('rules.concurrencyZero')}</Rule>
  const limit = c.limit ? t('rules.queueLimit', { n: c.limit }) : t('rules.queueLimitAny')
  const wait = c.waitS ? t('rules.queueWait', { v: fmtDur(c.waitS * 1000, tc, true) }) : t('rules.queueWaitAny')
  const modes = <Joined items={c.exempt.map((m) => <ModeLink key={m} mode={m} />)} />
  return (
    <Rule rule="concurrency" snippet={c.snippet}>
      {t('rules.concurrency', { n: c.max })}
      {c.allExempt ? <Trans t={t} i18nKey="rules.queueExemptAll" components={{ m: modes }} /> : t('rules.queue', { limit, wait })}
      {c.exempt.length > 0 && !c.allExempt ? <Trans t={t} i18nKey="rules.queueExemptSome" components={{ m: modes }} /> : null}
    </Rule>
  )
}

function Policy({ rules }: { rules: ProjectRules }) {
  const { t } = useTranslation(NS)
  const { t: tc } = useTranslation()
  const p = rules.policy
  if (!p.written) {
    return (
      <Rule rule="policy" muted>
        {t('rules.policyAll')}
        <Joined items={p.modes.map((m) => <ModeLink key={m} mode={m} />)} />
      </Rule>
    )
  }
  const { full, stallMs, coolMs } = p.patience
  const dur = (ms: number) => fmtDur(ms, tc, true)
  const values = {
    full: full === 'wait' ? t('rules.fullWait', { stall: dur(stallMs) }) : t('rules.fullEnd'),
    cool: coolMs === null ? t('rules.coolKind', { stall: dur(stallMs) }) : coolMs === 0 ? t('rules.coolNone') : t('rules.cool', { v: dur(coolMs) }),
    mode: p.name,
  }
  return (
    <Rule rule="policy" snippet={p.snippet}>
      <Trans t={t} i18nKey="rules.patience" values={values} components={{ l: <ModeLink mode={p.name} /> }} />
      {p.refused.length > 0 ? <Trans t={t} i18nKey="rules.policyRefused" components={{ n: <Joined items={p.refused.map((m) => <span key={m} className={monoClass(m)}>{m}</span>)} /> }} /> : null}
    </Rule>
  )
}

function Deadline({ rules }: { rules: ProjectRules }) {
  const { t } = useTranslation(NS)
  const { t: tc } = useTranslation()
  const d = rules.deadline
  if (!d.written) return <Rule rule="deadline" muted>{t('rules.deadlineAll')}</Rule>
  return <Rule rule="deadline" snippet={d.snippet}>{d.kind === 'none' ? t('rules.deadlineNone') : t('rules.deadline', { v: fmtDur(d.ms, tc, true) })}</Rule>
}

function Keys({ rules }: { rules: ProjectRules }) {
  const { t } = useTranslation(NS)
  const k = rules.keys
  if (k.kind === 'unlisted') return <Rule rule="keys" muted>{t(`rules.keysUnlisted.${k.error}`)}</Rule>
  const incomplete = k.complete ? '' : t('rules.keysIncomplete')
  if (k.ids.length === 0) return <Rule rule="keys">{t('rules.keysNone') + incomplete}</Rule>
  return (
    <Rule rule="keys" snippet={k.snippet ?? undefined}>
      {t('rules.keys')}
      <Joined
        items={k.ids.map((id) => (
          <KeyWord key={id} id={id} />
        ))}
      />
      {incomplete}
    </Rule>
  )
}

/** Where the project is written down, and the way to where a stored one is changed. */
function Origin({ project, rules }: { project: string; rules: ProjectRules }) {
  const { t } = useTranslation(NS)
  if (rules.origin === null) return null
  if (rules.origin === 'config') return <Rule rule="origin">{t('rules.originConfig')}</Rule>
  return (
    <Rule rule="origin">
      {isPersonalProject(project) ? `${t('rules.originPersonal', { name: project.slice(1) })}${t('rules.originSep')}` : null}
      <Trans t={t} i18nKey="rules.originStore" components={{ l: <AppLinkTo link={teamLink('projects', { project })} className="link">{''}</AppLinkTo> }} />
    </Rule>
  )
}

function Members({ project, of }: { project: string; of: TeamProject | undefined }) {
  const { t } = useTranslation(NS)
  const linked = useHasPermission('team.manage')
  if (of === undefined) return null
  if (of.is_personal) return <Rule rule="members" muted>{t('rules.membersOwn', { name: project.slice(1) })}</Rule>
  if (of.members.length === 0) return <Rule rule="members" muted>{t('rules.membersNone')}</Rule>
  return (
    <Rule rule="members">
      <Joined
        items={of.members.map((m) =>
          linked ? (
            <AppLinkTo key={m.user_id} link={teamLink('members', { user: m.user_id })} className="id-link">
              {m.username}
            </AppLinkTo>
          ) : (
            <span key={m.user_id}>{m.username}</span>
          ),
        )}
      />
    </Rule>
  )
}

/**
 * 规矩: the project's configuration as sentences, each under its name and
 * beside the lines that wrote it; a field the project left out is muted and
 * says what applies instead. Read-only: the foot says where it is changed.
 */
export function RulesTab({ project }: { project: string }) {
  const { t } = useTranslation(NS)
  const canReadGateway = useHasPermission('gateway.read')
  const hasTeam = useHasFeature('team')
  const manages = [useHasPermission('projects.manage'), useHasPermission('team.manage')].includes(true)
  const team = useTeamProjects().data?.projects
  const config = useConfig()
  const accounts = useAccounts({ enabled: config.data?.projects.some((p) => p.name === project && p.accounts !== null) ?? false })
  if (!canReadGateway) {
    return (
      <div className="panel proj-rules">
        <p className="proj-empty" style={{ padding: '16px' }}>
          {t('rulesNoPermission')}
        </p>
      </div>
    )
  }
  if (!config.data) return <DataState query={config} framed />
  const rules = projectRules(project, config.data, team)
  const known = accounts.data ? new Set(accounts.data.accounts.map((a) => a.id)) : null
  return (
    <div className="panel proj-rules">
      <StaleNote query={config} />
      <RuleLines footer={<Trans t={t} i18nKey={rules.origin === 'store' ? 'rules.footStored' : 'rules.foot'} values={{ name: project }} components={{ c: <span className="mono" />, n: <span className={monoClass(project)} /> }} />}>
        <Accounts rules={rules} known={known} />
        {rules.models ? (
          <Rule rule="models" snippet={rules.models.snippet}>
            {t('rules.models')}
            <Joined
              items={rules.models.names.map((m) => (
                <span key={m} className={monoClass(m)}>
                  {m}
                </span>
              ))}
            />
          </Rule>
        ) : (
          <Rule rule="models" muted>{t('rules.modelsAll')}</Rule>
        )}
        <Concurrency rules={rules} />
        {rules.byokExempt ? <Rule rule="byok" muted>{t('rules.byokExempt')}</Rule> : null}
        <Policy rules={rules} />
        <Deadline rules={rules} />
        <Keys rules={rules} />
        {hasTeam ? <Origin project={project} rules={rules} /> : null}
        {hasTeam && manages ? <Members project={project} of={team?.find((p) => p.name === project)} /> : null}
      </RuleLines>
    </div>
  )
}
