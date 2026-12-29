export const monoClass = (text: string): 'mono' | undefined => (/^[ -~…]+$/.test(text) ? 'mono' : undefined)
