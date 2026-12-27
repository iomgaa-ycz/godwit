// Vite's preload helper dispatches `vite:preloadError` when a chunk fails to
// load. Browsers that keep a failed fetch in the module map reject the next
// import without touching the network, so only a whole page load recovers.
// Reload once per tab session; a later failure is reported instead of
// reloaded, so a chunk that stays missing can never become a reload loop.

const FLAG = 'godwit.preloadReloaded'

export interface PreloadIO {
  reload(): void
  reloaded(): boolean
  /** False when the mark could not be written: reloading could then loop. */
  markReloaded(): boolean
  report(message: string): void
}

export function installPreloadRecovery(target: EventTarget, io: PreloadIO): void {
  let reloading = false
  target.addEventListener('vite:preloadError', (event) => {
    if (reloading) return
    const payload = 'payload' in event && event.payload != null ? String(event.payload) : 'chunk load failed'
    if (io.reloaded() || !io.markReloaded()) {
      io.report(payload)
      return
    }
    reloading = true
    io.reload()
  })
}

export function browserPreloadIO(): PreloadIO {
  return {
    reload: () => window.location.reload(),
    reloaded: () => {
      try {
        return sessionStorage.getItem(FLAG) !== null
      } catch {
        return false
      }
    },
    markReloaded: () => {
      try {
        sessionStorage.setItem(FLAG, '1')
        return true
      } catch {
        return false
      }
    },
    // Appended beside the root, never into it: React still owns that tree.
    report: (message) => {
      const alert = document.createElement('p')
      alert.setAttribute('role', 'alert')
      alert.textContent = message
      document.body.append(alert)
    },
  }
}
