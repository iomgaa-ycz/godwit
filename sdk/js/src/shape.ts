/**
 * What a gateway answer must look like for the SDK to hand it on: required
 * fields and JSON types. Unknown fields and unknown enum values pass. The shapes
 * are generated from the management contract, see scripts/generate.ts.
 */
export interface Shape {
  /** Another shape by name. */
  readonly ref?: string
  /** JSON types, of which the value must have one. */
  readonly type?: readonly string[]
  readonly required?: readonly string[]
  readonly fields?: Readonly<Record<string, Shape>>
  /** Every field that `fields` does not name. */
  readonly rest?: Shape
  readonly items?: Shape
  /** Fields that must be missing. */
  readonly absent?: readonly string[]
  readonly all?: readonly Shape[]
  readonly any?: readonly Shape[]
  /** The shape that applies as well when the named field has the given value. */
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
