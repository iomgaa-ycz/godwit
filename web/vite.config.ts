import { defineConfig } from 'vite'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'

// Host and port are configurable so the console can be opened from another
// machine: GODWIT_WEB_HOST=0.0.0.0 npm run dev
// (or pass `npm run dev -- --host 0.0.0.0`).
function portOf(name: string, fallback: number): number {
  const raw = process.env[name]
  if (raw === undefined || raw === '') return fallback
  const value = Number(raw)
  if (!Number.isInteger(value) || value < 1 || value > 65535) {
    throw new Error(`${name} must be an integer between 1 and 65535, got ${JSON.stringify(raw)}`)
  }
  return value
}

export default defineConfig(({ command }) => {
  // A build is a production build whatever the caller's environment says: the
  // fake backend is chosen by import.meta.env.DEV, and an inherited
  // NODE_ENV=development would otherwise put it in the production bundle.
  // Vite reads NODE_ENV back after this config runs, from a .env file and from
  // an inherited VITE_USER_NODE_ENV, so a build loads no env file and drops
  // that variable; the console reads no VITE_* variable. The dev server is
  // pinned the other way round, so it always loads the fake backend.
  if (command === 'build') {
    process.env.NODE_ENV = 'production'
    delete process.env.VITE_USER_NODE_ENV
  } else {
    process.env.NODE_ENV = 'development'
    delete process.env.VITE_USER_NODE_ENV
  }
  return {
    base: '/admin/',
    envDir: command === 'build' ? false : undefined,
    plugins: [tailwindcss(), react()],
    server: {
      host: process.env.GODWIT_WEB_HOST ?? 'localhost',
      port: portOf('GODWIT_WEB_PORT', 5173),
      strictPort: false,
    },
    preview: {
      host: process.env.GODWIT_WEB_HOST ?? 'localhost',
      port: portOf('GODWIT_WEB_PORT', 4173),
    },
    build: {
      target: 'es2022',
      sourcemap: false,
      // One stylesheet for the whole console: a page whose file arrives later can never show without its style.
      cssCodeSplit: false,
      rolldownOptions: {
        output: {
          // That stylesheet belongs to the page like its entry script does, so it is named after it.
          assetFileNames: (asset) => (asset.names.some((name) => name.endsWith('.css')) ? 'assets/index-[hash].css' : 'assets/[name]-[hash][extname]'),
          // The gateway speaks HTTP/1.1, and a browser opens six connections to a host: everything a
          // first visit loads has to fit in them, or part of it waits for another round trip. The six
          // are these three files, the bundler's own small helper, the stylesheet and the session check
          // of index.html. Libraries change less often than the console, so they stay in the browser's
          // cache over an upgrade of the gateway; two files of them load side by side.
          codeSplitting: {
            groups: [
              { name: 'react', priority: 2, test: /node_modules[\\/](react|react-dom|scheduler|lucide-react)[\\/]/ },
              { name: 'libs', priority: 1, tags: ['$initial'], test: /node_modules[\\/]/ },
              { name: 'console', tags: ['$initial'] },
            ],
          },
        },
      },
    },
  }
})
