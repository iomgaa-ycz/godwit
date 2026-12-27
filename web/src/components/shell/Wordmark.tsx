/** The emblem and the name. The emblem is two nested diamonds: a call, and the gateway around it. */
export function Wordmark() {
  return (
    <>
      <svg className="emblem" width="18" height="18" viewBox="0 0 18 18" aria-hidden="true">
        <path d="M9 1.25 16.75 9 9 16.75 1.25 9Z" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
        <path d="M9 5.5 12.5 9 9 12.5 5.5 9Z" fill="currentColor" />
      </svg>
      <span>godwit</span>
    </>
  )
}
