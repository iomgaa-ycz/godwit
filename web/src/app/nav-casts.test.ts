// @vitest-environment node
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from 'vitest'

const SRC = join(process.cwd(), 'src')
const CAST = /as unknown as Parameters<typeof (?:navigate|redirect|Link)>/g

/** Per file, the most navigation-target assertions production source may hold; a file not listed holds none, and no count rises. */
const CEILING: Record<string, number> = {
  'app/router.tsx': 1,
  'components/blocks/DataTable.tsx': 1,
  'components/blocks/PageTabs.tsx': 1,
  'components/ui/app-link.tsx': 1,
  'components/shell/CommandMenu.tsx': 1,
  'components/ui/period.tsx': 1,
  'pages/calls/index.tsx': 2,
  'pages/sign-in/index.tsx': 1,
}

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    return statSync(path).isDirectory() ? walk(path) : /\.(ts|tsx)$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : []
  })
}

test('no file holds more navigation-target assertions than its ceiling, and new files hold none', () => {
  const counts: Record<string, number> = {}
  for (const path of walk(SRC)) {
    const n = readFileSync(path, 'utf8').match(CAST)?.length ?? 0
    if (n > 0) counts[path.slice(SRC.length + 1)] = n
  }
  for (const [file, n] of Object.entries(counts)) expect(n, file).toBeLessThanOrEqual(CEILING[file] ?? 0)
})
