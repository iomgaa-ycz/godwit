import { Lock } from 'lucide-react'

export function BrowserOnly({ children }: { children: string }) {
  return (
    <span className="acct-lock">
      <Lock size={13} strokeWidth={2} aria-hidden="true" />
      {children}
    </span>
  )
}
