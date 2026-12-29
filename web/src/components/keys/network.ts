// IP addresses and CIDR ranges as the gateway reads them, so that a form can
// say which line is wrong, or lies outside the ranges a key already has,
// before anything is sent.

interface Network {
  /** 32 or 128. */
  size: number
  bits: number
  /** The address with everything behind the prefix cleared. */
  start: bigint
}

const OCTET = /^(0|[1-9]\d{0,2})$/

function v4(text: string): bigint | null {
  const parts = text.split('.')
  if (parts.length !== 4 || !parts.every((p) => OCTET.test(p) && Number(p) <= 255)) return null
  return parts.reduce((sum, p) => (sum << 8n) | BigInt(p), 0n)
}

function v6(text: string): bigint | null {
  const halves = text.split('::')
  if (halves.length > 2) return null
  const words = (half: string | undefined, last: boolean): string[] | null => {
    if (half === undefined || half === '') return []
    const out: string[] = []
    const parts = half.split(':')
    for (const [i, part] of parts.entries()) {
      if (part.includes('.')) {
        const tail = last && i === parts.length - 1 ? v4(part) : null
        if (tail === null) return null
        out.push((tail >> 16n).toString(16), (tail & 0xffffn).toString(16))
      } else if (/^[0-9a-f]{1,4}$/i.test(part)) out.push(part)
      else return null
    }
    return out
  }
  const head = words(halves[0], halves.length === 1)
  const tail = words(halves[1], true)
  if (head === null || tail === null) return null
  const missing = 8 - head.length - tail.length
  if (halves.length === 1 ? missing !== 0 : missing < 1) return null
  return [...head, ...Array<string>(missing).fill('0'), ...tail].reduce((sum, w) => (sum << 16n) | BigInt(`0x${w}`), 0n)
}

/** One entry, a bare address standing for itself alone; null for what is neither an address nor a range. */
export function parseNetwork(text: string): Network | null {
  const [address, prefix, ...more] = text.split('/')
  if (address === undefined || more.length > 0 || (prefix !== undefined && !/^(0|[1-9]\d{0,2})$/.test(prefix))) return null
  let size = address.includes(':') ? 128 : 32
  let value = size === 128 ? v6(address) : v4(address)
  if (value === null) return null
  let bits = prefix === undefined ? size : Number(prefix)
  if (bits > size) return null
  // An IPv4 address written as IPv6 is the IPv4 address.
  if (size === 128 && value >> 32n === 0xffffn) {
    if (bits < 96) return null
    size = 32
    bits -= 96
    value &= 0xffffffffn
  }
  const free = BigInt(size - bits)
  return { size, bits, start: (value >> free) << free }
}

/** Whether every address of `inner` lies in one of `outer`; no range at all is every address. */
export function insideOf(inner: string, outer: readonly string[]): boolean {
  if (outer.length === 0) return true
  const at = parseNetwork(inner)
  if (at === null) return false
  return outer.some((o) => {
    const wide = parseNetwork(o)
    if (wide === null || wide.size !== at.size || wide.bits > at.bits) return false
    const free = BigInt(wide.size - wide.bits)
    return at.start >> free === wide.start >> free
  })
}
