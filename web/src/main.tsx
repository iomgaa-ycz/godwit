import './styles/fonts.css'
import './styles/theme.css'
import './styles/base.css'
import './components/ui/ui.css'
import './components/data/data.css'
import './components/blocks/blocks.css'
import './components/shell/shell.css'
import './components/events/events.css'
import './i18n'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider } from '@tanstack/react-router'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { router } from './app/router'
import { installSessionGuard } from './app/session'
import { applyTheme, themeStore } from './app/theme'
import { browserPreloadIO, installPreloadRecovery } from './app/preload'
import { shouldRefetchOnFocus, shouldRetryQuery } from './data/hooks'
import { adoptPageCheck, type PageCheck } from './data/http'
import { registerConsoleModules } from './modules/register'
import { ConsoleRuntimeProvider } from './runtime'
import { TooltipProvider } from './components/ui/tooltip'

declare global {
  interface Window {
    /** Set by index.html. */
    godwitCheck?: PageCheck
  }
}

installPreloadRecovery(window, browserPreloadIO())
applyTheme(themeStore.get())
adoptPageCheck(window.godwitCheck)

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: shouldRetryQuery,
      refetchOnWindowFocus: shouldRefetchOnFocus,
    },
  },
})

installSessionGuard(router, queryClient)

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ConsoleRuntimeProvider registerModules={registerConsoleModules}>
        <TooltipProvider delayDuration={300}>
          <RouterProvider router={router} />
        </TooltipProvider>
      </ConsoleRuntimeProvider>
    </QueryClientProvider>
  </StrictMode>,
)
