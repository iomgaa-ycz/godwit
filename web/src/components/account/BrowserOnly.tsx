import { Lock } from 'lucide-react'

/** What only a browser session may do, said where it is done. */
export function BrowserOnly({ children }: { children: string }) {
  return (
    <span className="acct-lock">
      <Lock size={13} strokeWidth={2} aria-hidden="true" />
      {children}
    </span>
  )
}
