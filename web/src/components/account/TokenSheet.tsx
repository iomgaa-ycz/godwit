import { Plus, TriangleAlert } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { createMyToken, revokeMyToken, useMyTokens, useWrite, type WireAdminToken, type WireNewToken } from '../../data'
import { monoClass } from '../../lib/mono'
import { DataState, StaleNote } from '../blocks/DataState'
import { EmptyLine } from '../blocks/EmptyLine'
import { Badge, Chip } from '../ui/badge'
import { Button } from '../ui/button'
import { CopyButton } from '../ui/copy-button'
import { AlertDialog } from '../ui/dialog'
import { Note } from '../ui/note'
import type { FocusableElement } from '../ui/overlay'
import { Sheet, SheetSection } from '../ui/sheet'
import { problemOf } from './problem'
import { TokenForm } from './TokenForm'

const nobody = () => ''
const CHIPS = 3

/** A token's dates are kept for years, so they are written whole: "2027-03-05 09:08", local time. */
function whole(iso: string): string {
  const d = new Date(iso)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`
}

/**
 * The plaintext of a token just made. This card is the only place it is ever
 * written; it takes focus so that it is not missed.
 */
function IssuedCard({ issued, onDone }: { issued: WireNewToken; onDone: () => void }) {
  const { t } = useTranslation()
  const card = useRef<HTMLDivElement | null>(null)
  useEffect(() => card.current?.focus(), [])
  return (
    <div ref={card} className="acct-issued" role="group" aria-label={t('tokens.issued', { name: issued.item.name })} tabIndex={-1}>
      <p className="acct-issued__title">{t('tokens.issued', { name: issued.item.name })}</p>
      <code className="acct-issued__token mono">{issued.token}</code>
      <p className="acct-issued__warn">
        <TriangleAlert size={14} strokeWidth={2} aria-hidden="true" />
        {t('tokens.once')}
      </p>
      <div className="acct-issued__acts">
        <CopyButton text={issued.token} label={t('tokens.copy')} showLabel variant="primary" size="sm" />
        <Button variant="secondary" size="sm" onClick={onDone}>
          {t('tokens.saved')}
        </Button>
      </div>
    </div>
  )
}

function Permissions({ list }: { list: readonly string[] }) {
  const { t } = useTranslation()
  const [all, setAll] = useState(false)
  const rest = list.length - CHIPS
  const folded = rest > 1
  return (
    <div className="acct-token__perms">
      {(all || !folded ? list : list.slice(0, CHIPS)).map((p) => (
        <Chip key={p}>{p}</Chip>
      ))}
      {folded ? (
        <Button variant="ghost" size="xs" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? t('common.fold') : t('tokens.more', { count: rest, n: rest })}
        </Button>
      ) : null}
    </div>
  )
}

function TokenRow({ token, onRevoke }: { token: WireAdminToken; onRevoke: () => void }) {
  const { t } = useTranslation()
  return (
    <li className="acct-token" data-over={token.status !== 'active' || undefined}>
      <div className="acct-token__head">
        <span className={['acct-token__name', monoClass(token.name)].filter(Boolean).join(' ')} title={token.name}>
          {token.name}
        </span>
        <Badge>{t(`tokens.status.${token.status}`)}</Badge>
        {token.status === 'active' ? (
          <Button variant="ghost" size="xs" className="acct-token__revoke" aria-label={t('tokens.revokeOf', { name: token.name })} onClick={onRevoke}>
            {t('tokens.revoke')}
          </Button>
        ) : null}
      </div>
      <dl className="acct-token__facts">
        <dt>{t('tokens.prefix')}</dt>
        <dd className="mono">{token.prefix}</dd>
        <dt>{t('tokens.id')}</dt>
        <dd className="mono">{token.id}</dd>
        <dt>{t('tokens.created')}</dt>
        <dd className="tnum">{whole(token.created_at)}</dd>
        <dt>{t('tokens.expires')}</dt>
        <dd className="tnum">{token.expires_at === null ? t('tokens.never') : whole(token.expires_at)}</dd>
      </dl>
      <Permissions list={token.permissions} />
    </li>
  )
}

/**
 * The user's own management tokens: make one, read its plaintext once, revoke.
 * The plaintext lives in this component's state alone and goes when its card or
 * the sheet does. While it is shown, a form is open or a revocation is asked
 * about, a press on the page behind does not close the sheet.
 */
export function TokenSheet({ onClose, returnFocus }: { onClose: () => void; returnFocus: () => FocusableElement | null }) {
  const { t } = useTranslation()
  const sheet = useRef<HTMLDivElement | null>(null)
  /** The button that asked for the revocation goes with it, so focus returns to the sheet instead. */
  const revoked = useRef(false)
  const query = useMyTokens()
  const [making, setMaking] = useState(false)
  const [issued, setIssued] = useState<WireNewToken | null>(null)
  const [target, setTarget] = useState<WireAdminToken | null>(null)
  const [create, creating, resetCreate] = useWrite<Parameters<typeof createMyToken>, WireNewToken>('my_token', nobody, createMyToken)
  const [revoke, revoking, resetRevoke] = useWrite<Parameters<typeof revokeMyToken>, unknown>('my_token', nobody, revokeMyToken)

  const make = useCallback(
    async (body: Parameters<typeof createMyToken>[0]) => {
      const made = await create(body)
      if (made === null) return
      resetCreate()
      setMaking(false)
      setIssued(made)
    },
    [create, resetCreate],
  )
  const confirm = async () => {
    if (target === null) return
    const gone = await revoke(target.id)
    if (gone === null) return
    revoked.current = true
    setTarget(null)
  }
  const failed = revoking.cls === 'U' ? t('tokens.revokeUnknown') : problemOf(t, revoking, { not_found: 'tokens.gone' }, 'tokens.revokeFailed')
  const tokens = [...(query.data?.tokens ?? [])].sort((a, b) => Number(b.status === 'active') - Number(a.status === 'active'))

  return (
    <>
      <Sheet
        ref={sheet}
        open
        onOpenChange={(open) => {
          if (open || creating.pending) return
          setIssued(null)
          onClose()
        }}
        keepOpenOn={() => issued !== null || making || target !== null}
        returnFocus={returnFocus}
        className="sheet sheet--floating acct-sheet"
        title={t('tokens.title')}
        description={t('tokens.about')}
      >
        {issued ? (
          <IssuedCard
            issued={issued}
            onDone={() => {
              setIssued(null)
              sheet.current?.focus({ preventScroll: true })
            }}
          />
        ) : making ? (
          <TokenForm
            state={creating}
            onSubmit={(body) => void make(body)}
            onCancel={() => {
              resetCreate()
              setMaking(false)
              sheet.current?.focus({ preventScroll: true })
            }}
          />
        ) : (
          <Button variant="secondary" size="sm" className="acct-new" onClick={() => setMaking(true)}>
            <Plus size={14} strokeWidth={2} aria-hidden="true" />
            {t('tokens.new')}
          </Button>
        )}
        <SheetSection title={t('tokens.mine')} aside={query.data ? <span className="tnum">{tokens.length}</span> : undefined}>
          <StaleNote query={query} />
          {!query.data ? (
            <DataState query={query} />
          ) : tokens.length === 0 ? (
            <EmptyLine>{t('tokens.none')}</EmptyLine>
          ) : (
            <ul className="acct-tokens">
              {tokens.map((token) => (
                <TokenRow
                  key={token.id}
                  token={token}
                  onRevoke={() => {
                    resetRevoke()
                    revoked.current = false
                    setTarget(token)
                  }}
                />
              ))}
            </ul>
          )}
        </SheetSection>
      </Sheet>
      <AlertDialog
        open={target !== null}
        onOpenChange={(open) => {
          if (!open && !revoking.pending) setTarget(null)
        }}
        title={t('tokens.revokeTitle', { name: target?.name ?? '' })}
        description={t('tokens.revokeWarn')}
        cancelLabel={t('tokens.cancel')}
        confirmLabel={t('tokens.revoke')}
        pending={revoking.pending}
        returnFocus={() => (revoked.current ? sheet.current : null)}
        onConfirm={() => void confirm()}
      >
        {failed ? <Note tone="error">{failed}</Note> : null}
      </AlertDialog>
    </>
  )
}
