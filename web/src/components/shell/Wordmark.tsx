export function GodwitEmblem({ size = 20, className }: { size?: number; className?: string }) {
  return (
    <svg className={className ? `emblem ${className}` : 'emblem'} width={size} height={size} viewBox="0 0 38 38" fill="none" aria-hidden="true">
      <path
        d="M1 5c11 .4 22 5.9 24.1 15.3L28 16c1.4-2 3.3-2.1 5-1l5 .1-5.7 2.2c-1.7.6-2.9 3.7-4.6 6.5-2.8 4.5-7.6 6.4-13 5.5l-9.6 4.2 6.1-7.1c-2-1.1-4.9-4-6.7-7.3 5.2 0 9.6 1 13 2.8C10.5 18.3 4.7 13.6 1 5Z"
        fill="currentColor"
      />
      <path d="M15 4.8C22.9 5.8 28.2 9 29.4 12a9.6 9.6 0 0 0-3.8 4.2C24 11.3 19.6 7.6 15 4.8Z" fill="currentColor" opacity="0.48" />
    </svg>
  )
}

export function Wordmark() {
  return (
    <>
      <GodwitEmblem size={20} />
      <span>Godwit</span>
    </>
  )
}
