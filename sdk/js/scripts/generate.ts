import { readFile, writeFile } from 'node:fs/promises'

import { load } from 'js-yaml'
import openapiTypeScript, { astToString } from 'openapi-typescript'

import type { Shape } from '../src/shape.ts'

interface Schema {
  $ref?: string
  type?: string | string[]
  const?: unknown
  enum?: unknown[]
  properties?: Record<string, Schema>
  required?: string[]
  additionalProperties?: boolean | Schema
  maxProperties?: number
  items?: Schema
  allOf?: Schema[]
  anyOf?: Schema[]
  oneOf?: Schema[]
  if?: Schema
  then?: Schema
}

interface Operation {
  'x-browser-only'?: boolean
  responses: Record<string, { content?: Record<string, { schema: Schema }> }>
}

interface Contract {
  paths: Record<string, Record<string, Operation>>
  components: { schemas: Record<string, Schema> }
}

const CONTRACT = new URL('../../../api/admin/openapi.yaml', import.meta.url)
const GENERATED = new URL('../src/generated/', import.meta.url)
const HEADER = '// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit.\n'

const contract = load(await readFile(CONTRACT, 'utf8')) as Contract
const { schemas } = contract.components

function nameOf(reference: string): string {
  return reference.slice(reference.lastIndexOf('/') + 1)
}

function resolve(schema: Schema): Schema {
  if (schema.$ref === undefined) return schema
  const target = schemas[nameOf(schema.$ref)]
  if (target === undefined) throw new Error(`unresolved reference ${schema.$ref}`)
  return resolve(target)
}

function jsonType(value: unknown): string {
  if (value === null) return 'null'
  return Array.isArray(value) ? 'array' : typeof value
}

function typesOf(schema: Schema): string[] | undefined {
  if (schema.type !== undefined) return [schema.type].flat()
  const values = 'const' in schema ? [schema.const] : schema.enum
  return values && [...new Set(values.map(jsonType))]
}

/** The field whose constant tells the alternatives apart, when there is one. */
function discriminator(options: Schema[]): string | undefined {
  const [first, ...others] = options.map(resolve)
  return Object.keys(first?.properties ?? {}).find((name) => {
    const constant = (schema: Schema | undefined): boolean =>
      schema?.properties?.[name]?.const !== undefined && schema.required?.includes(name) === true
    return constant(first) && others.every(constant)
  })
}

function alternatives(options: Schema[]): Shape {
  const field = discriminator(options)
  if (field === undefined) {
    // An empty object among the alternatives only means that none of the known fields is there.
    const known = options.flatMap((option) => Object.keys(resolve(option).properties ?? {}))
    return { any: options.map((option) => (option.maxProperties === 0 ? { type: ['object'], absent: known } : shapeOf(option))) }
  }
  const cases = options.map((option) => [resolve(option).properties?.[field]?.const, shapeOf(option)] as const)
  return {
    type: ['object'],
    required: [field],
    fields: { [field]: { type: [...new Set(cases.map(([value]) => jsonType(value)))] } },
    when: cases.map(([value, shape]) => [field, value, shape]),
  }
}

/** if/then on one constant field that asks for more required fields; every other condition is left to the tests. */
function condition(schema: Schema): Shape {
  const [field, ...others] = Object.entries(schema.if?.properties ?? {})
  const required = schema.then?.required
  if (field === undefined || others.length > 0 || field[1].const === undefined || required === undefined) return {}
  return { when: [[field[0], field[1].const, { required }]] }
}

function isEmpty(shape: Shape): boolean {
  return Object.keys(shape).length === 0
}

function shapeOf(schema: Schema): Shape {
  if (schema.$ref !== undefined) return { ref: nameOf(schema.$ref) }
  const type = typesOf(schema)
  const { required, properties, additionalProperties: rest, items } = schema
  const fields = Object.entries(properties ?? {}).map(([name, field]) => [name, shapeOf(field)] as const)
  const all = (schema.allOf ?? []).map(shapeOf).filter((part) => !isEmpty(part))
  const options = schema.oneOf ?? schema.anyOf
  if (options) all.push(alternatives(options))
  const restShape = typeof rest === 'object' ? shapeOf(rest) : {}
  const itemShape = items ? shapeOf(items) : {}
  const shape: Shape = {
    ...(type && { type }),
    ...(required && { required }),
    ...(fields.length > 0 && { fields: Object.fromEntries(fields) }),
    ...(!isEmpty(restShape) && { rest: restShape }),
    ...(!isEmpty(itemShape) && { items: itemShape }),
    ...condition(schema),
  }
  if (all.length === 0) return shape
  const [only] = all
  return isEmpty(shape) && all.length === 1 && only ? only : { ...shape, all }
}

function references(shape: unknown): string[] {
  if (typeof shape !== 'object' || shape === null) return []
  const nested = Object.values(shape).flatMap(references)
  return 'ref' in shape && typeof shape.ref === 'string' ? [shape.ref, ...nested] : nested
}

function answerShapes(): Record<string, Shape> {
  const shapes: Record<string, Shape> = {}
  const pending: string[] = []
  for (const operation of Object.values(contract.paths).flatMap((methods) => Object.values(methods))) {
    if (operation['x-browser-only']) continue
    const answer = operation.responses['200']?.content?.['application/json']?.schema.$ref
    if (answer === undefined) throw new Error('an operation has no named answer schema')
    pending.push(nameOf(answer))
  }
  for (let name = pending.pop(); name !== undefined; name = pending.pop()) {
    const schema = schemas[name]
    if (schema === undefined) throw new Error(`unknown schema ${name}`)
    if (name in shapes) continue
    shapes[name] = shapeOf(schema)
    pending.push(...references(shapes[name]))
  }
  return Object.fromEntries(Object.entries(shapes).toSorted(([left], [right]) => (left < right ? -1 : 1)))
}

const lines = Object.entries(answerShapes()).map(([name, shape]) => `  ${name}: ${JSON.stringify(shape)},\n`)
const outputs = {
  'openapi.ts': HEADER + astToString(await openapiTypeScript(CONTRACT)),
  'shapes.ts': `${HEADER}import type { Shape } from '../shape.js'\n\nexport const SHAPES = {\n${lines.join('')}} satisfies Record<string, Shape>\n`,
}

const check = process.argv.includes('--check')
for (const [name, content] of Object.entries(outputs)) {
  const file = new URL(name, GENERATED)
  if (!check) {
    await writeFile(file, content)
  } else if ((await readFile(file, 'utf8')) !== content) {
    console.error(`src/generated/${name} is out of date: run make -C sdk/js gen`)
    process.exitCode = 1
  }
}
