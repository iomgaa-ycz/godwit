import { useTranslation } from 'react-i18next'
import { Button } from '../../components/ui/button'
import { Note } from '../../components/ui/note'
import type { ActionState, TeamGroup } from '../../data'
import { groupChanges, type Change, type Delta, type GroupDraft } from './access'
import { NS } from './i18n'
import { teamProblem } from './problem'

const signed = ({ add, del }: Delta): string => [add > 0 ? `+${add}` : '', del > 0 ? `−${del}` : ''].filter(Boolean).join(' ')

/** What a save would change, and the page's one primary button. */
export function SaveBar({ group, draft, state, onReset, onSave }: { group: TeamGroup; draft: GroupDraft; state: ActionState<TeamGroup>; onReset: () => void; onSave: () => void }) {
  const { t } = useTranslation(NS)
  const changes = groupChanges(group, draft)
  const problem = teamProblem(t, state)
  const word = (c: Change): string => ('delta' in c ? t(`change.${c.of}`, { delta: signed(c.delta) }) : c.of === 'listedModels' ? t('change.listedModels', { n: c.n }) : t(`change.${c.of}`))
  return (
    <div className="team-save">
      {problem ? <Note tone="error">{problem}</Note> : null}
      <div className="team-save__row">
        <p className="team-save__text" role="status" aria-label={t('change.label')}>
          {changes.length === 0 ? <span className="team-quiet">{t(state.result ? 'change.saved' : 'change.none')}</span> : changes.map((c) => <span key={c.of}>{word(c)}</span>)}
        </p>
        <Button variant="tertiary" size="sm" disabled={changes.length === 0 || state.pending} onClick={onReset}>
          {t('reset')}
        </Button>
        <Button variant="primary" size="sm" disabled={changes.length === 0 || state.pending} aria-busy={state.pending} onClick={onSave}>
          {t('change.save')}
        </Button>
      </div>
    </div>
  )
}
