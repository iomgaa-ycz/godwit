import { useSearch } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { PageTabs, useRewriteSearch } from '../../components/blocks/PageTabs'
import { PageHeader } from '../../components/ui/page'
import type { TeamTab } from '../../lib/links'
import { TEAM_GATE, useGate, useHasPermission } from '../../runtime'
import type { GroupEdits } from './access'
import { GroupsTab } from './GroupsTab'
import { NS } from './i18n'
import { MembersTab } from './MembersTab'
import { ProjectsTab } from './ProjectsTab'
import '../../components/account/account.css'
import './team.css'

export default function TeamPage() {
  const { t } = useTranslation(NS)
  const team = useGate({ feature: 'team' })
  return (
    <div className="page team-page">
      <PageHeader title={t('nav.team')} />
      {useGate(TEAM_GATE) ? <Team /> : <EmptyLine framed>{t(team ? 'gate.forbidden' : 'gate.teamOff')}</EmptyLine>}
    </div>
  )
}

/** The tab the address opens: the one it names, else the one that shows what it names, else the first the user may see. */
function useTab(may: Record<TeamTab, boolean>): TeamTab | null {
  const { tab, user, project } = useSearch({ from: '/team' })
  return tab ?? (user !== undefined ? 'members' : project !== undefined ? 'projects' : ((Object.keys(may) as TeamTab[]).find((k) => may[k]) ?? null))
}

function Team() {
  const { t } = useTranslation(NS)
  const people = useHasPermission('team.manage')
  const may: Record<TeamTab, boolean> = { groups: people, members: people, projects: useHasPermission('projects.read_all') }
  const tab = useTab(may)
  const rewrite = useRewriteSearch()
  // Kept here, so a look at another tab loses nothing that was ticked.
  const [drafts, setDrafts] = useState<Record<string, GroupEdits>>({})
  const tabs = (Object.keys(may) as TeamTab[]).filter((k) => may[k])
  if (tab === null) return <EmptyLine framed>{t('gate.forbidden')}</EmptyLine>
  return (
    <>
      {tabs.length > 0 ? <PageTabs<TeamTab> label={t('tabs.label')} value={tab} onChange={(next) => rewrite(() => ({ tab: next === tabs[0] ? undefined : next }))} items={tabs.map((value) => ({ value, label: t(`tabs.${value}`) }))} /> : null}
      {!may[tab] ? <EmptyLine framed>{t('gate.forbidden')}</EmptyLine> : tab === 'groups' ? <GroupsTab drafts={drafts} setDrafts={setDrafts} /> : tab === 'members' ? <MembersTab /> : <ProjectsTab />}
    </>
  )
}
