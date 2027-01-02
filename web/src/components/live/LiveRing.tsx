import * as T from '@radix-ui/react-tooltip'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { fmtInt } from '../../lib/format'
import type { AppLink } from '../../lib/links'
import { AppLinkTo } from '../ui/app-link'
import { Dot, type Shape } from './Dot'
import { awaiting, callsOf, chordsOf, gapOf, inFlight, NO_PROJECT, spotsOf, sum, topStreams, type Side, type Spot, type Stages, type Stream } from './graph'
import { useRetryNote, useStill, type Stage } from './hooks'
import { NS_LIVE } from './i18n'
import { useMotion, type Scene } from './motion'
import './live.css'

export interface RingNode {
  id: string
  label: string
  shape: Shape
  link: AppLink
  members: readonly string[]
  state?: string
  merged?: boolean
  more?: ReactNode
}

const TOP_ENDS = 3
const TOP_FLOWS = 10
const TELL_MS = 15_000
const LABEL_ROOM = 20
const TALLEST_NODE = 24
const CARD_GAP = 8
const CARD_WIDEST = 320
const BESIDE = { from: 'left', to: 'right' } as const

function useCounts() {
  const { t, i18n } = useTranslation(NS_LIVE)
  return (s: Stages) =>
    [
      { what: t('inFlight'), n: inFlight(s) },
      { what: t('queued'), n: s.queued },
      { what: t('awaiting'), n: awaiting(s) },
      { what: t('streaming'), n: s.streaming },
      ...(s.waiting > 0 ? [{ what: t('waiting'), n: s.waiting }] : []),
    ].map(({ what, n }) => ({ what, n: fmtInt(n, i18n.language) }))
}

function useNames() {
  const { t } = useTranslation(NS_LIVE)
  return (side: Side, id: string | null): string => (id === null ? t('unassigned') : side === 'from' && id === NO_PROJECT ? t('noProject') : id)
}

function NodeCard({ node, side, streams }: { node: RingNode; side: Side; streams: readonly Stream[] }) {
  const { t, i18n } = useTranslation(NS_LIVE)
  const counts = useCounts()
  const nameOf = useNames()
  const other: Side = side === 'from' ? 'to' : 'from'
  const ends = topStreams(streams, other, TOP_ENDS)
  const all = sum(streams)
  const note = useRetryNote()(all)
  return (
    <div className="lcard">
      <p className="lcard__head">
        <span className="lcard__name">{node.label}</span>
        {node.state ? <span className="lcard__state">{node.state}</span> : null}
      </p>
      <dl className="lcard__counts">
        {counts(all).map(({ what, n }) => (
          <div key={what}>
            <dt>{what}</dt>
            <dd className="tnum">{n}</dd>
          </div>
        ))}
      </dl>
      {note === null ? null : <p className="tone-warn tnum">{note}</p>}
      {ends.length > 0 ? (
        <p className="lcard__ends tnum">
          {t(side === 'from' ? 'goesTo' : 'comesFrom')} {ends.map((e) => t('share', { name: nameOf(other, e.id), n: fmtInt(e.calls, i18n.language) })).join(t('join'))}
        </p>
      ) : null}
      {node.more}
    </div>
  )
}

interface Berth {
  side: 'left' | 'right' | 'top'
  offset: number
}

const edgeOf = (el: Element, side: Side): number => (side === 'from' ? -el.getBoundingClientRect().left : el.getBoundingClientRect().right)

function berthOf(node: Element, side: Side): Berth {
  const past = Math.max(...[...(node.closest('ul')?.querySelectorAll('a') ?? [node])].map((a) => edgeOf(a, side))) + CARD_GAP
  const room = (side === 'from' ? 0 : window.innerWidth) - past - CARD_GAP
  return room < CARD_WIDEST ? { side: 'top', offset: CARD_GAP } : { side: BESIDE[side], offset: past - edgeOf(node, side) }
}

function Arc({ nodes, side, stage, spots, streams, label, onFocus }: { nodes: readonly RingNode[]; side: Side; stage: Stage; spots: ReadonlyMap<string, Spot>; streams: readonly Stream[]; label: string; onFocus: (id: string | null) => void }) {
  const [berth, setBerth] = useState<Berth>({ side: BESIDE[side], offset: CARD_GAP })
  const tall = Math.min(TALLEST_NODE, gapOf(stage.size, nodes.length))
  const reach = (node: RingNode, el: Element) => {
    setBerth(berthOf(el, side))
    onFocus(node.id)
  }
  return (
    <ul className={`lring__arc lring__arc--${side}`} aria-label={label}>
      {nodes.map((node) => {
        const { x, y } = spots.get(node.id) ?? { x: 0, y: 0 }
        const room = (side === 'from' ? x : stage.size.width - x) - LABEL_ROOM
        return (
          <li key={node.id} style={{ left: `${x}px`, top: `${y}px` }}>
            <T.Root delayDuration={0}>
              <T.Trigger asChild>
                <AppLinkTo
                  link={node.link}
                  className={node.merged ? 'lring__node is-merged' : 'lring__node'}
                  style={{ height: `${tall}px` }}
                  onPointerEnter={(e) => reach(node, e.currentTarget)}
                  onPointerLeave={() => onFocus(null)}
                  onFocus={(e) => reach(node, e.currentTarget)}
                  onBlur={() => onFocus(null)}
                >
                  <span className="lring__label" style={{ maxWidth: `${Math.max(0, room)}px` }}>
                    {node.label}
                  </span>
                  {node.state ? <span className="sr-only"> {node.state}</span> : null}
                  <Dot shape={node.shape} />
                </AppLinkTo>
              </T.Trigger>
              <T.Portal>
                <T.Content className="tip tip--card" side={berth.side} sideOffset={berth.offset} collisionPadding={CARD_GAP}>
                  <NodeCard node={node} side={side} streams={streams.filter((s) => node.members.includes(s[side] ?? ''))} />
                </T.Content>
              </T.Portal>
            </T.Root>
          </li>
        )
      })}
    </ul>
  )
}

function FlowList({ streams }: { streams: readonly Stream[] }) {
  const { t } = useTranslation(NS_LIVE)
  const counts = useCounts()
  const noteOf = useRetryNote()
  const nameOf = useNames()
  const [told, tell] = useState(streams)
  const latest = useRef(streams)
  if (told.length === 0 && streams.length > 0) tell(streams)
  useEffect(() => {
    latest.current = streams
  }, [streams])
  useEffect(() => {
    const timer = setInterval(() => tell(latest.current), TELL_MS)
    return () => clearInterval(timer)
  }, [])
  const top = told.filter((s) => callsOf(s) > 0).sort((a, b) => callsOf(b) - callsOf(a)).slice(0, TOP_FLOWS)
  if (streams.length === 0 || top.length === 0) return null
  return (
    <ul className="sr-only" aria-label={t('flows')}>
      {top.map((s) => (
        <li key={JSON.stringify([s.from, s.to])}>{t('flow', { from: nameOf('from', s.from), to: nameOf('to', s.to), counts: [...counts(s).map((c) => t('count', c)), noteOf(s) ?? []].flat().join(t('join')) })}</li>
      ))}
    </ul>
  )
}

export function LiveRing({ stage, left, right, streams, to, dim = false, className = '' }: { stage: Stage; left: readonly RingNode[]; right: readonly RingNode[]; streams: readonly Stream[]; to: 'accounts' | 'models'; dim?: boolean; className?: string }) {
  const { t } = useTranslation(NS_LIVE)
  const canvas = useRef<HTMLCanvasElement>(null)
  const still = useStill()
  const [focus, setFocus] = useState<Scene['focus']>(null)
  const { size, drawn } = stage
  const scene = useMemo<Scene>(() => {
    const at = (nodes: readonly RingNode[], side: Side) => {
      const spots = spotsOf(size, nodes.length, side)
      return new Map(nodes.map((n, i) => [n.id, spots[i]]))
    }
    return { size, chords: chordsOf(streams, left, right), from: at(left, 'from'), to: at(right, 'to'), focus }
  }, [size, left, right, streams, focus])
  useMotion(canvas, scene, { drawn, still })
  const arc = (side: Side, nodes: readonly RingNode[], label: string) => (
    <Arc nodes={nodes} side={side} stage={stage} spots={scene[side]} streams={streams} label={label} onFocus={(id) => setFocus(id === null ? null : { side, id })} />
  )
  return (
    <div ref={stage.box} className={`lring ${className}${dim ? ' is-dim' : ''}`} role="group" aria-label={t('graph', { to: t(`side.${to}`) })}>
      <canvas ref={canvas} className="lring__canvas" aria-hidden="true" />
      {arc('from', left, t('side.projects'))}
      {arc('to', right, t(`side.${to}`))}
      <FlowList streams={streams} />
    </div>
  )
}
