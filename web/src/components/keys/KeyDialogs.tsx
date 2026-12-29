import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { disableKey, disableMyKey, rotateKey, rotateMyKey, useTeamWrite, type DisableKeyResult, type IssuedKey, type IssuedMyKey } from '../../data'
import { BrowserOnly } from '../account/BrowserOnly'
import { AlertDialog, Dialog } from '../ui/dialog'
import { Note } from '../ui/note'
import { NS_KEYS } from './i18n'
import { KeySecretCard } from './KeySecretCard'
import { keyProblem } from './problem'
import type { KeyItem } from './scope'

interface KeyDialogProps {
  /** Whose routes do it: the team's, or the signed-in user's own. */
  scope: 'admin' | 'member'
  /** The key asked about; null while nothing is. */
  target: Pick<KeyItem, 'id' | 'name' | 'parent_id'> | null
  onClose: () => void
  /** Where focus goes when the button that opened it is gone. */
  returnFocus?: () => HTMLElement | null
}

/** Disabling archives a key for good and takes those derived from it along. A management token may do it too, so it is not marked as the browser's alone. */
export function KeyDisableDialog({ scope, target, onClose, returnFocus, activeChildren = 0, onDisabled }: KeyDialogProps & { /** The derived keys that still work. */ activeChildren?: number; onDisabled?: (id: string) => void }) {
  const { t } = useTranslation(NS_KEYS)
  const [run, state, reset] = useTeamWrite<[string], DisableKeyResult>(scope === 'admin' ? 'team_key' : 'my_key', scope === 'admin' ? disableKey : disableMyKey)
  const close = () => {
    reset()
    onClose()
  }
  const confirm = async () => {
    if (target === null || (await run(target.id)) === null) return
    onDisabled?.(target.id)
    close()
  }
  const failed = keyProblem(t, state, 'failed.disableUnknown')
  return (
    <AlertDialog
      open={target !== null}
      onOpenChange={(open) => {
        if (!open && !state.pending) close()
      }}
      title={t('disable.title', { name: target?.name ?? '' })}
      description={t('disable.warn')}
      cancelLabel={t('cancel')}
      confirmLabel={t('disable.confirm')}
      pending={state.pending}
      returnFocus={returnFocus}
      onConfirm={() => void confirm()}
    >
      {activeChildren > 0 && target?.parent_id === null ? <Note tone="warning">{t('disable.children', { count: activeChildren, n: activeChildren })}</Note> : null}
      {failed ? <Note tone="error">{failed}</Note> : null}
    </AlertDialog>
  )
}

/** Rotating asks first, then shows the new plaintext once. Closing the card drops it from the write that got it. */
export function KeyRotateDialog({ scope, target, onClose, returnFocus }: KeyDialogProps) {
  const { t } = useTranslation(NS_KEYS)
  const [run, state, reset] = useTeamWrite<[string], IssuedKey | IssuedMyKey>(scope === 'admin' ? 'team_key' : 'my_key', scope === 'admin' ? rotateKey : rotateMyKey)
  /** The key the answer belongs to: a card never stands under another key's name. */
  const [asked, setAsked] = useState<string | null>(null)
  const card = useRef<HTMLDivElement | null>(null)
  const issued = target !== null && asked === target.id ? state.result : null
  const close = () => {
    reset()
    setAsked(null)
    onClose()
  }
  const failed = target !== null && asked === target.id ? keyProblem(t, state, 'failed.rotateUnknown') : null
  return (
    <>
      <AlertDialog
        open={target !== null && issued === null}
        onOpenChange={(open) => {
          if (!open && !state.pending) close()
        }}
        title={t('rotate.title', { name: target?.name ?? '' })}
        description={t('rotate.warn')}
        cancelLabel={t('cancel')}
        confirmLabel={t('rotate.confirm')}
        pending={state.pending}
        returnFocus={() => card.current ?? returnFocus?.() ?? null}
        onConfirm={() => {
          if (target === null) return
          setAsked(target.id)
          void run(target.id)
        }}
      >
        <BrowserOnly>{t('browserOnly')}</BrowserOnly>
        {failed ? <Note tone="error">{failed}</Note> : null}
      </AlertDialog>
      <Dialog
        open={issued !== null}
        persistent
        onOpenChange={(open) => {
          if (!open) close()
        }}
        title={t('rotate.done')}
        returnFocus={returnFocus}
      >
        {issued ? <KeySecretCard cardRef={card} rotated name={issued.item.name} secret={issued.key} onDismiss={close} /> : null}
      </Dialog>
    </>
  )
}
