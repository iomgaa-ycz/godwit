/**
 * Names people choose (projects, keys, accounts, models) are set in Mono, but
 * Geist Mono has no CJK: a name with anything but printable ASCII is set in
 * Sans. Pass the text as it is shown; "…" from truncating is fine in Mono.
 */
export const monoClass = (text: string): 'mono' | undefined => (/^[ -~…]+$/.test(text) ? 'mono' : undefined)
