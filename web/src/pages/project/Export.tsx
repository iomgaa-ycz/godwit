import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../../components/ui/button'
import { copyText } from '../../components/ui/copy-button'
import { Dialog } from '../../components/ui/dialog'
import { snapshotNow } from '../../data'
import { exportReaders } from '../../data/actions'
import { blockKey } from '../../data/errors'
import { exportLedger, type ExportResult } from '../../data/views/export'
import type { WindowKeys } from '../../data/views/window'
import { NS } from './i18n'

type Phase = { kind: 'idle' } | { kind: 'running' } | { kind: 'done'; result: ExportResult; copied: boolean }

/** How long a saved file's address stays valid: the download starts well inside it, and engines that read the blob late still find it. */
const SAVE_GRACE_MS = 10_000

/** The browser's save: the JSON as a download, named by the export. The link sits in the page while it is clicked, and the address is released only after the download had time to start. */
export function save(name: string, json: string): void {
  const url = URL.createObjectURL(new Blob([json], { type: 'application/json' }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.hidden = true
  document.body.append(a)
  try {
    a.click()
  } finally {
    a.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), SAVE_GRACE_MS)
  }
}

/** The export button of a project and its dialog: the four reads start when the person clicks, the files are made from one object. */
export function ExportButton({ project, address, disabled }: { project: string; address: WindowKeys; disabled: boolean }) {
  const { t, i18n } = useTranslation(NS)
  const [open, setOpen] = useState(false)
  const [phase, setPhase] = useState<Phase>({ kind: 'idle' })
  const abort = useRef<AbortController | null>(null)
  useEffect(() => () => abort.current?.abort(), [])

  const close = (): void => {
    abort.current?.abort()
    setOpen(false)
    setPhase({ kind: 'idle' })
  }
  const run = async (): Promise<void> => {
    abort.current?.abort()
    const controller = new AbortController()
    abort.current = controller
    setPhase({ kind: 'running' })
    const result = await exportLedger({ project, address, now: snapshotNow(), lang: i18n.language.startsWith('zh') ? 'zh' : 'en', deps: exportReaders, signal: controller.signal })
    if (controller.signal.aborted) return
    let copied = false
    if (result.kind === 'ok') {
      try {
        save(result.filename, result.json)
        copied = await copyText(result.markdown)
      } catch (error) {
        setPhase({ kind: 'done', result: { kind: 'failed', error }, copied: false })
        return
      }
      if (controller.signal.aborted) return
    }
    setPhase({ kind: 'done', result, copied })
  }
  const message = (p: Phase): string | null => {
    if (p.kind !== 'done') return p.kind === 'running' ? t('exporting') : null
    const r = p.result
    if (r.kind === 'ok') return t(p.copied ? 'exportDone' : 'exportDoneNoCopy', { file: r.filename })
    if (r.kind === 'empty') return t('exportEmpty')
    if (r.kind === 'aborted') return t('exportAborted')
    if (r.kind === 'credential') return t('exportCredential')
    if (r.kind === 'unsafe_number') return t('exportNumber')
    return t('exportFailed', { reason: t(blockKey(r.error), { ns: 'translation' }) })
  }
  const saved = phase.kind === 'done' && phase.result.kind === 'ok' ? phase.result : null
  return (
    <>
      <Button variant="secondary" size="sm" disabled={disabled} onClick={() => setOpen(true)}>
        {t('export')}
      </Button>
      <Dialog
        open={open}
        onOpenChange={(o) => (o ? setOpen(true) : close())}
        title={t('exportTitle')}
        description={t('exportNote')}
        actions={
          <>
            <Button variant="tertiary" size="sm" onClick={close}>
              {t('exportClose')}
            </Button>
            <Button size="sm" disabled={phase.kind === 'running'} onClick={() => void run()}>
              {t('exportStart')}
            </Button>
          </>
        }
      >
        <p role="status">{message(phase)}</p>
        {phase.kind === 'done' && phase.result.kind === 'ok' && !phase.copied ? <textarea className="proj-report" readOnly rows={8} value={phase.result.markdown} aria-label={t('exportReport')} /> : null}
        {saved?.gatewayMissing ? <p className="muted">{t('exportGateway')}</p> : null}
      </Dialog>
    </>
  )
}
