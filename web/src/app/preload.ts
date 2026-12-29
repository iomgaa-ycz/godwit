const FLAG = 'godwit.preloadReloaded'

export interface PreloadIO {
  reload(): void
  reloaded(): boolean
  markReloaded(): boolean
  report(message: string): void
}

// EXTERNAL: Some browsers cache a failed dynamic import in the module map, so a full page reload is needed to recover.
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
    report: (message) => {
      const alert = document.createElement('p')
      alert.setAttribute('role', 'alert')
      alert.textContent = message
      document.body.append(alert)
    },
  }
}
