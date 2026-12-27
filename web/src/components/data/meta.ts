import { Ban, CircleCheck, CircleDashed, CircleHelp, Gauge, Lock, Timer, Wallet, ZapOff, type LucideIcon } from 'lucide-react'
import type { WireState } from '../../data'

export type Vendor = 'zhipu' | 'minimax' | 'deepseek' | 'qwen' | 'codex' | 'openai' | 'anthropic'

export type Tone = 'ok' | 'warn' | 'bad' | 'muted'

/** What an unknown state looks like: the word as sent, quiet, with an icon so it is not mistaken for normal. */
export const UNKNOWN_STATE_META = { tone: 'muted' as Tone, icon: CircleHelp, rank: 9 }

/**
 * Account states: red = needs a person
 * (credential locked, low balance), amber = recovers by itself (cooling,
 * half-open, breaker open, quota used up) or quota tight, normal recedes.
 */
export const STATE_META: Record<WireState, { tone: Tone; icon: LucideIcon; rank: number }> = {
  locked: { tone: 'bad', icon: Lock, rank: 0 },
  breaker_open: { tone: 'warn', icon: ZapOff, rank: 1 },
  quota_exhausted: { tone: 'warn', icon: Ban, rank: 2 },
  cooling: { tone: 'warn', icon: Timer, rank: 3 },
  half_open: { tone: 'warn', icon: CircleDashed, rank: 4 },
  quota_tight: { tone: 'warn', icon: Gauge, rank: 5 },
  low_balance: { tone: 'bad', icon: Wallet, rank: 6 },
  balance_exhausted: { tone: 'bad', icon: Wallet, rank: 7 },
  normal: { tone: 'ok', icon: CircleCheck, rank: 8 },
}

const base = import.meta.env.BASE_URL

export const VENDOR_ICON: Record<Vendor, string> = {
  zhipu: `${base}icons/zhipu-color.svg`,
  minimax: `${base}icons/minimax-color.svg`,
  deepseek: `${base}icons/deepseek-color.svg`,
  qwen: `${base}icons/qwen-color.svg`,
  codex: `${base}icons/codex-glyph.svg`,
  openai: `${base}icons/openai.svg`,
  anthropic: `${base}icons/claudecode-color.svg`,
}

/** Icons drawn in one dark colour that take the theme's ink through a mask. */
export const MONO_ICONS = new Set(['openai'])
