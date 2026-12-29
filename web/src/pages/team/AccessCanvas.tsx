import { Check, X } from 'lucide-react'
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Checkbox } from '../../components/ui/checkbox'
import { cn } from '../../lib/cn'
import { monoClass } from '../../lib/mono'
import type { PoolAccount } from '../../data/views/rules'
import { canvasOf, EVERY, NAMED, type GroupDraft } from './access'
import { NS } from './i18n'

interface Point {
  x: number
  y: number
}
type Points = Record<string, Point>

const leftId = (id: string): string => `from:${id}`
const rightId = (model: string): string => `to:${model}`

/** Where each node meets its lines: a node on the left at its right edge, one on the right at its left edge. */
function measure(box: HTMLElement): Points {
  const at = box.getBoundingClientRect()
  const out: Points = {}
  for (const el of box.querySelectorAll<HTMLElement>('[data-node]')) {
    const r = el.getBoundingClientRect()
    const id = el.dataset.node as string
    out[id] = { x: Math.round((id.startsWith('from:') ? r.right : r.left) - at.left), y: Math.round(r.top + r.height / 2 - at.top) }
  }
  return out
}

/** The nodes' places in the box, read again when the box changes size or the nodes change. */
function usePoints(nodes: string) {
  const box = useRef<HTMLDivElement>(null)
  const [points, setPoints] = useState<Points>({})
  const read = useCallback(() => {
    if (box.current === null) return
    const next = measure(box.current)
    setPoints((old) => (JSON.stringify(old) === JSON.stringify(next) ? old : next))
  }, [])
  useLayoutEffect(read, [read, nodes])
  useLayoutEffect(() => {
    if (box.current === null || typeof ResizeObserver === 'undefined') return
    const seen = new ResizeObserver(read)
    seen.observe(box.current)
    return () => seen.disconnect()
  }, [read])
  return [box, points] as const
}

/** A line stops this far before its model, where its dot stands clear of the card. */
const GAP = 4

const curve = (a: Point, b: Point): string => {
  const mid = Math.round((a.x + b.x) / 2)
  return `M${a.x},${a.y} C${mid},${a.y} ${mid},${b.y} ${b.x},${b.y}`
}

/** The tags of the pool on the left, its models on the right, and a line from each tag to every model an account with it serves. */
export function AccessCanvas({ pool, draft, onTags }: { pool: readonly PoolAccount[]; draft: GroupDraft; onTags: (tags: string[]) => void }) {
  const { t, i18n } = useTranslation(NS)
  const { sources, models } = draft
  const view = useMemo(() => canvasOf(pool, { sources, models }), [pool, sources, models])
  const nodes = [i18n.language, ...view.tags.map((n) => n.tag), '|', sources.all ? EVERY : sources.accounts.length > 0 ? NAMED : '', '|', ...view.models.map((n) => `${n.model}${n.off ?? ''}`)].join('\n')
  const [box, points] = usePoints(nodes)
  // The live lines lie over the others.
  const edges = view.edges.flatMap((e) => {
    const [a, b] = [points[leftId(e.from)], points[rightId(e.model)]]
    return a && b ? [{ ...e, a, b: { ...b, x: b.x - GAP } }] : []
  })
  const ordered = [...edges.filter((e) => !e.on), ...edges.filter((e) => e.on)]
  const open = view.models.filter((m) => m.off === null).length
  const count = (n: number): string => t('canvas.accounts', { count: n, n })
  return (
    <section className="team-canvas" aria-label={t('canvas.label')}>
      <p className="team-canvas__sum" role="status">
        {sources.all ? t('canvas.summaryAll', { n: open, all: view.models.length }) : t('canvas.summary', { tags: sources.source_tags.length, accounts: view.accounts, n: open, all: view.models.length })}
      </p>
      <div className="team-canvas__box" ref={box}>
        <svg className="team-canvas__lines" aria-hidden="true" focusable="false">
          {ordered.map((e) => (
            <g key={`${e.from}\n${e.model}`} data-from={e.from} data-model={e.model}>
              <path className={e.on ? 'team-line team-line--on' : 'team-line'} d={curve(e.a, e.b)} />
              {e.on ? <circle className="team-line__end" cx={e.b.x} cy={e.b.y} r={3} /> : null}
            </g>
          ))}
        </svg>
        <div className="team-canvas__col" role="group" aria-label={t('canvas.tags')}>
          <span className="team-canvas__head" aria-hidden="true">
            {t('canvas.tags')}
          </span>
          {view.tags.length === 0 ? <p className="team-quiet">{t('canvas.noTags')}</p> : null}
          {view.tags.map((n) => (
            <div key={n.tag} className={cn('team-tag', n.on && !sources.all && 'is-on')} data-node={leftId(n.tag)}>
              <Checkbox checked={n.on} disabled={sources.all} aside={count(n.accounts)} onChange={(on) => onTags(on ? [...sources.source_tags, n.tag] : sources.source_tags.filter((x) => x !== n.tag))}>
                <span className="mono team-tag__name" title={n.tag}>
                  {n.tag}
                </span>
              </Checkbox>
            </div>
          ))}
          {sources.all || sources.accounts.length > 0 ? (
            <div className="team-tag team-tag--fixed is-on" data-node={leftId(sources.all ? EVERY : NAMED)}>
              <span>{t(sources.all ? 'canvas.every' : 'canvas.named')}</span>
              <span className="team-tag__n">{count(sources.all ? pool.length : sources.accounts.length)}</span>
            </div>
          ) : null}
        </div>
        <ul className="team-canvas__col team-canvas__col--models" aria-label={t('canvas.models')}>
          <li className="team-canvas__head" aria-hidden="true">
            {t('canvas.models')}
          </li>
          {view.models.length === 0 ? <li className="team-quiet">{t('canvas.noModels')}</li> : null}
          {view.models.map((m) => (
            <li key={m.model} className={m.off === null ? 'team-model team-model--on' : 'team-model'} data-node={rightId(m.model)}>
              {m.off === null ? <Check size={14} strokeWidth={2.5} aria-hidden="true" /> : <X size={14} strokeWidth={2} aria-hidden="true" />}
              <span className="team-model__text">
                <span className={cn('team-model__name', monoClass(m.model))} title={m.model}>
                  {m.model}
                </span>
                <span className="team-model__note">{m.off === null ? count(m.accounts) : t(m.off === 'model' ? 'canvas.offModel' : 'canvas.off')}</span>
              </span>
            </li>
          ))}
        </ul>
      </div>
    </section>
  )
}
