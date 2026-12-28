// @vitest-environment node
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { build } from 'vite'
import { afterEach, expect, test, vi } from 'vitest'
import { backend as http } from './http'

afterEach(() => vi.unstubAllGlobals())

const SRC = join(process.cwd(), 'src')
const PUBLIC = join(process.cwd(), 'public')
const FAKE_MARKERS = ['acct-01', 'acct-06', 'acct-13', 'swe-eval', 'synth-data', 'coding-agents', 'eval-runner', 'synth-batch', 'dev-agents', 'ci-runner', 'glm-main', 'glm-spare', 'minimax-a', 'deepseek-a', 'deepseek-b', 'codex-a', 'qwen.backup', 'ds-probe', 'ds-mixed', 'ds-empty']

function walk(dir: string, ext = /\.(ts|tsx|css)$/): string[] {
  const out: string[] = []
  for (const name of readdirSync(dir)) {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) out.push(...walk(path, ext))
    else if (ext.test(name)) out.push(path)
  }
  return out
}

type Output = Extract<Awaited<ReturnType<typeof build>>, { output: readonly unknown[] }>['output'][number]
let built: Promise<Output[]> | null = null
/** What the production build writes, built once for the tests that read it. */
const production = (): Promise<Output[]> =>
  (built ??= (async () => {
    const before = process.env.NODE_ENV
    process.env.NODE_ENV = 'production'
    const out = await build({ configFile: join(process.cwd(), 'vite.config.ts'), mode: 'production', logLevel: 'silent', build: { write: false } }).finally(() => {
      if (before === undefined) delete process.env.NODE_ENV
      else process.env.NODE_ENV = before
    })
    return (Array.isArray(out) ? out : [out]).flatMap((entry) => ('output' in entry ? [...entry.output] : []))
  })())
const page = (outputs: Output[]): string => {
  const html = outputs.find((item) => item.fileName === 'index.html')
  return html?.type === 'asset' ? String(html.source) : ''
}

/** Only the seam may name the fake backend: a page or production seam file that does would pull it into a production bundle. */
test('only the seam reaches the fake backend', () => {
  const offenders: string[] = []
  for (const path of walk(SRC)) {
    const rel = path.slice(SRC.length + 1)
    if (rel.startsWith('mock/') || rel.startsWith('api/generated/') || rel === 'data/fake.ts' || rel.endsWith('.test.ts') || rel.endsWith('.test.tsx')) continue
    const text = readFileSync(path, 'utf8')
    if (rel === 'data/types.ts') {
      const stripped = text.replace(/\/\/[^\n]*/g, '').replace(/\/\*[\s\S]*?\*\//g, '').replace(/export\s+type\s*\{[^}]*\}\s*from\s*['"][^'"]+['"]\s*;?/g, '').trim()
      if (stripped.length > 0) offenders.push(rel)
    } else if (/mock/.test(text)) offenders.push(rel)
  }
  expect(offenders).toEqual([])
  const seam = readFileSync(join(SRC, 'data/backend.ts'), 'utf8')
  expect(seam.match(/['"]\.\/fake['"]/g)).toHaveLength(1)
  expect(seam).toMatch(/if \(import\.meta\.env\.DEV\) \{\s*return \(fake \?\?= import\(['"]\.\/fake['"]\)/)
  expect(seam).toMatch(/\}\s*return Promise\.resolve\(http\)\s*\}\s*$/)
})

/** Nothing in production source answers "not provided": the seam has no placeholder error and no placeholder views. */
test('production source has no placeholder for a route that is not provided', () => {
  const found: string[] = []
  for (const path of walk(SRC)) {
    const rel = path.slice(SRC.length + 1)
    if (rel.startsWith('mock/') || rel.startsWith('api/generated/') || /\.test\.tsx?$/.test(rel)) continue
    if (/\bUnavailable\b|\bunavailable\(|\blegacy\b/.test(readFileSync(path, 'utf8'))) found.push(rel)
  }
  expect(found).toEqual([])
})

/** The production Vite bundle emits no mock module, no mock chunk, and none of the fake dataset identifiers. */
test('production bundle excludes fake backend and markers', async () => {
  const outputs = await production()
  expect(outputs.length).toBeGreaterThan(0)
  for (const item of outputs) {
    expect(item.fileName).not.toMatch(/mock|fake/i)
    if (item.type === 'chunk') {
      const active = Object.entries(item.modules).filter(([, m]) => m.renderedLength > 0).map(([id]) => id)
      expect(active.filter((id) => id.includes('/src/mock/') || id.endsWith('/src/data/fake.ts'))).toEqual([])
      for (const marker of FAKE_MARKERS) expect(item.code).not.toContain(marker)
    } else if (!/\.(woff2?|png|jpe?g|ico)$/i.test(item.fileName)) {
      const text = typeof item.source === 'string' ? item.source : new TextDecoder().decode(item.source)
      for (const marker of FAKE_MARKERS) expect(text).not.toContain(marker)
    }
  }
  for (const pub of walk(PUBLIC, /\.(svg|html|txt|json|css|js)$/i)) {
    const text = readFileSync(pub, 'utf8')
    for (const marker of FAKE_MARKERS) expect(text).not.toContain(marker)
  }
}, 30_000)

/** The events route is in the production bundle, in the one chunk that holds the calls route: the route table is one module. */
test('production bundle names the events route in the chunk of the calls route', async () => {
  const chunks = (await production()).filter((item) => item.type === 'chunk')
  expect(chunks.length).toBeGreaterThan(0)
  const withEvents = chunks.filter((chunk) => chunk.code.includes('/admin/v1/events')).map((chunk) => chunk.fileName)
  const withCalls = chunks.filter((chunk) => chunk.code.includes('/admin/v1/calls')).map((chunk) => chunk.fileName)
  expect(withEvents.length).toBeGreaterThan(0)
  expect(withEvents).toEqual(withCalls)
}, 30_000)

/** A browser opens six connections to the gateway, which speaks HTTP/1.1. A seventh file, or one that only another file names, would cost every first visit one more round trip. */
test('a first visit loads the scripts and the one stylesheet, all named by the page, and with the session check they fit in six connections', async () => {
  const outputs = await production()
  const styles = outputs.map((item) => item.fileName).filter((name) => name.endsWith('.css'))
  expect(styles).toEqual([expect.stringMatching(/^assets\/index-[\w-]+\.css$/)])
  const chunks = new Map(outputs.flatMap((item) => (item.type === 'chunk' ? [[item.fileName, item] as const] : [])))
  const entry = [...chunks.values()].find((chunk) => chunk.isEntry)
  const needed = new Set<string>()
  const need = (name: string): void => {
    if (needed.has(name)) return
    needed.add(name)
    chunks.get(name)?.imports.forEach(need)
  }
  need(entry?.fileName ?? '')
  const named = [...page(outputs).matchAll(/(?:src|href)="\/admin\/(assets\/[^"]+)"/g)].map((m) => m[1])
  expect([...named].sort()).toEqual([...needed, ...styles].sort())
  expect(named.length + 1).toBeLessThanOrEqual(6)
}, 30_000)

/** Runs the page's own script at an address and returns what it asked the network for. */
function runPage(html: string, pathname: string): unknown[][] {
  const asked: unknown[][] = []
  const script = /<script>([\s\S]*?)<\/script>/.exec(html)?.[1] ?? ''
  const root = { setAttribute: () => undefined }
  const send = (...args: unknown[]) => {
    asked.push(args)
    return Promise.reject(new TypeError('offline'))
  }
  const window: { godwitCheck?: { at: number; answer: Promise<unknown> } } = {}
  new Function('window', 'location', 'document', 'localStorage', 'fetch', script)(window, { pathname }, { documentElement: root }, { getItem: () => null }, send)
  expect(window.godwitCheck === undefined).toBe(asked.length === 0)
  if (window.godwitCheck) expect(Math.abs(Date.now() - window.godwitCheck.at)).toBeLessThan(1_000)
  return asked
}

test('the page asks the session check itself, word for word as the console would; the sign-in page and the development console ask nothing', async () => {
  const sent: unknown[][] = []
  const caps = { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['gateway.read'] }
  vi.stubGlobal('fetch', (...args: unknown[]) => {
    sent.push(args)
    return Promise.resolve(new Response(JSON.stringify(caps), { status: 200 }))
  })
  await http.confirmSession()
  expect(sent).toHaveLength(1)
  const html = page(await production())
  for (const path of ['/admin/', '/admin', '/admin/calls', '/admin/projects/sign-in', '/admin/sign-in-1']) expect(runPage(html, path), path).toEqual(sent)
  for (const path of ['/admin/sign-in', '/admin/sign-in/', '/admin/SIGN-IN']) expect(runPage(html, path), path).toEqual([])
  const source = readFileSync(join(process.cwd(), 'index.html'), 'utf8')
  expect(source.match(/%PROD%/g)).toHaveLength(1)
  expect(runPage(source.replace('%PROD%', 'false'), '/admin/')).toEqual([])
}, 30_000)
