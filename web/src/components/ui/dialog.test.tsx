import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, expect, test } from 'vitest'
import { AlertDialog, Dialog } from './dialog'

afterEach(cleanup)

test('a confirmed question keeps the focus inside while the answer is on its way', () => {
  function Page() {
    const [pending, setPending] = useState(false)
    return <AlertDialog open onOpenChange={() => undefined} title="Disable?" cancelLabel="Cancel" confirmLabel="Disable" pending={pending} onConfirm={() => setPending(true)} />
  }
  render(<Page />)
  const confirm = screen.getByRole<HTMLButtonElement>('button', { name: 'Disable' })
  confirm.focus()
  fireEvent.click(confirm)
  expect(confirm.disabled).toBe(true)
  expect(document.activeElement).toBe(screen.getByRole('alertdialog'))
})

test('a dialog mounted open captures the button that opened it and returns focus on Escape', async () => {
  function Page() {
    const [which, setWhich] = useState<'dialog' | 'alert' | null>(null)
    return (
      <>
        <button type="button" onClick={() => setWhich('dialog')}>
          Open dialog
        </button>
        <button type="button" onClick={() => setWhich('alert')}>
          Open alert
        </button>
        {which === 'dialog' ? (
          <Dialog open onOpenChange={(o) => !o && setWhich(null)} title="Edit">
            <input aria-label="Name" />
          </Dialog>
        ) : null}
        {which === 'alert' ? (
          <AlertDialog open onOpenChange={(o) => !o && setWhich(null)} title="Delete?" cancelLabel="Cancel" confirmLabel="Delete" onConfirm={() => setWhich(null)} />
        ) : null}
      </>
    )
  }
  render(<Page />)
  for (const [label, role] of [
    ['Open dialog', 'dialog'],
    ['Open alert', 'alertdialog'],
  ] as const) {
    const trigger = screen.getByRole('button', { name: label })
    trigger.focus()
    fireEvent.click(trigger)
    const box = await screen.findByRole(role)
    fireEvent.keyDown(box, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole(role)).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(trigger))
  }
})
