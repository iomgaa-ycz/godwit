import { Buffer } from 'node:buffer'

// Go's unicode.IsSpace. String.prototype.trim also removes U+FEFF and keeps U+0085.
const GO_SPACE = new Set([
  0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x20, 0x85, 0xa0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005, 0x2006,
  0x2007, 0x2008, 0x2009, 0x200a, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000,
])

/** strings.TrimSpace as Go defines it. */
export function trimSpace(value: string): string {
  let start = 0
  let end = value.length
  while (start < end && GO_SPACE.has(value.charCodeAt(start))) start++
  while (end > start && GO_SPACE.has(value.charCodeAt(end - 1))) end--
  return value.slice(start, end)
}

const UNRESERVED = /^[A-Za-z0-9._~-]$/

function percentEncode(value: string, kept: string): string {
  let encoded = ''
  for (const byte of Buffer.from(value, 'utf8')) {
    const character = String.fromCharCode(byte)
    encoded +=
      UNRESERVED.test(character) || kept.includes(character)
        ? character
        : `%${byte.toString(16).toUpperCase().padStart(2, '0')}`
  }
  return encoded
}

/** Escapes everything outside the RFC 3986 unreserved set. */
export function queryEscape(value: string): string {
  return percentEncode(value, '')
}

/**
 * url.PathEscape as Go defines it. The dot segments are escaped as well, because
 * the gateway would otherwise resolve them against the route.
 */
export function pathEscape(value: string): string {
  const encoded = percentEncode(value, '$&+=:@')
  return encoded === '.' || encoded === '..' ? encoded.replaceAll('.', '%2E') : encoded
}

/** Writes text as its UTF-8 bytes, one character per byte, the form Node accepts in a header. */
export function headerBytes(value: string): string {
  return Buffer.from(value, 'utf8').toString('latin1')
}

/** Reads a header value back as UTF-8, or as Latin-1 when it is not UTF-8. */
export function headerText(value: string): string {
  try {
    return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(Buffer.from(value, 'latin1'))
  } catch {
    return value
  }
}

const TEXT_LIMIT = 2048
const CUT = '\n…\n'
const HEAD = 1022

/** Keeps the start and the end of a long text, 2048 Unicode code points in total. */
export function truncate(text: string): string {
  if (text.length <= TEXT_LIMIT) return text
  const points = Array.from(text)
  if (points.length <= TEXT_LIMIT) return text
  const tail = TEXT_LIMIT - HEAD - CUT.length
  return points.slice(0, HEAD).join('') + CUT + points.slice(-tail).join('')
}
