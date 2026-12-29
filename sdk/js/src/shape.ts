export interface Shape {
  readonly ref?: string
  readonly type?: readonly string[]
  readonly required?: readonly string[]
  readonly fields?: Readonly<Record<string, Shape>>
  readonly rest?: Shape
  readonly items?: Shape
  readonly absent?: readonly string[]
  readonly all?: readonly Shape[]
  readonly any?: readonly Shape[]
  readonly when?: readonly (readonly [field: string, value: unknown, shape: Shape])[]
}

export type Shapes = Readonly<Record<string, Shape>>

function hasType(value: unknown, type: string): boolean {
  switch (type) {
    case 'null':
      return value === null
    case 'array':
      return Array.isArray(value)
    case 'object':
      return isObject(value)
    case 'integer':
      return Number.isInteger(value)
    default:
      return typeof value === type
  }
}

export function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export function matches(value: unknown, shape: Shape, shapes: Shapes): boolean {
  if (shape.ref !== undefined) {
    const target = shapes[shape.ref]
    if (target === undefined || !matches(value, target, shapes)) return false
  }
  if (shape.type && !shape.type.some((type) => hasType(value, type))) return false
  if (shape.all && !shape.all.every((part) => matches(value, part, shapes))) return false
  if (shape.any && !shape.any.some((part) => matches(value, part, shapes))) return false
  if (Array.isArray(value)) {
    const { items } = shape
    return items === undefined || value.every((item) => matches(item, items, shapes))
  }
  return !isObject(value) || objectMatches(value, shape, shapes)
}

function objectMatches(value: Record<string, unknown>, shape: Shape, shapes: Shapes): boolean {
  const { fields = {}, rest } = shape
  return (
    (shape.required ?? []).every((name) => Object.hasOwn(value, name)) &&
    (shape.absent ?? []).every((name) => !Object.hasOwn(value, name)) &&
    Object.entries(fields).every(([name, field]) => !Object.hasOwn(value, name) || matches(value[name], field, shapes)) &&
    (rest === undefined ||
      Object.entries(value).every(([name, item]) => Object.hasOwn(fields, name) || matches(item, rest, shapes))) &&
    (shape.when ?? []).every(([name, expected, extra]) => value[name] !== expected || matches(value, extra, shapes))
  )
}
