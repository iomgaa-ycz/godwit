import { defineConfig } from 'vite'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'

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
      cssCodeSplit: false,
      rolldownOptions: {
        output: {
          assetFileNames: (asset) => (asset.names.some((name) => name.endsWith('.css')) ? 'assets/index-[hash].css' : 'assets/[name]-[hash][extname]'),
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
