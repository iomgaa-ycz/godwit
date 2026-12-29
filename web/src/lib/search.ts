// The console's own reading and writing of a URL's query string. The router's
// default reads every value as JSON, so a project named `123` or a call ID like
// `1e3` would come back as a number. Here a value is the decoded text, a
// repeated key keeps its first value, and only the keys named below turn into
// numbers or booleans.

const NUMERIC = new Set(['page', 'from', 'to', 'status', 'upstream_status'])
const BOOLEAN = new Set(['failed', 'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'switched', 'code_missing', 'group', 'include_archived'])

const decode = (raw: string): string => {
  const spaced = raw.replace(/\+/g, ' ')
  try {
    return decodeURIComponent(spaced)
  } catch {
    return spaced
  }
}

export type SearchRecord = Record<string, string | number | boolean>

export function parseSearchString(search: string): SearchRecord {
  const out: SearchRecord = {}
  for (const part of search.replace(/^\?/, '').split('&')) {
    if (part === '') continue
    const at = part.indexOf('=')
    const key = decode(at < 0 ? part : part.slice(0, at))
    if (key === '' || Object.prototype.hasOwnProperty.call(out, key)) continue
    const value = at < 0 ? '' : decode(part.slice(at + 1))
    if (NUMERIC.has(key) && /^[1-9][0-9]{0,14}$/.test(value) && Number.isSafeInteger(Number(value))) out[key] = Number(value)
    else if (BOOLEAN.has(key) && (value === 'true' || value === 'false')) out[key] = value === 'true'
    else out[key] = value
  }
  return out
}

export function stringifySearchRecord(search: Record<string, unknown>): string {
  const parts: string[] = []
  for (const [key, value] of Object.entries(search)) {
    if (value === undefined || value === null) continue
    const text = typeof value === 'number' || typeof value === 'boolean' ? String(value) : typeof value === 'string' ? encodeURIComponent(value) : encodeURIComponent(JSON.stringify(value))
    parts.push(`${encodeURIComponent(key)}=${text}`)
  }
  return parts.length > 0 ? `?${parts.join('&')}` : ''
}
