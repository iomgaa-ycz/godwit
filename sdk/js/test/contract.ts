import { readFileSync } from 'node:fs'
import { join } from 'node:path'

import { load } from 'js-yaml'

import { ROOT } from './support.ts'

export interface ContractOperation {
  operationId: string
  method: string
  path: string
  parameters?: { name: string; in: string }[]
  responses: Record<string, { $ref?: string; content?: { 'application/json': { schema: object } } }>
  'x-browser-only'?: boolean
  'x-sdk-name'?: string
  'x-reason-codes': string[]
}

interface Document {
  paths: Record<string, Record<string, ContractOperation>>
  components: { schemas: Record<string, object>; responses: Record<string, ContractOperation['responses'][string]> }
}

export const DOCUMENT = load(readFileSync(join(ROOT, 'api/admin/openapi.yaml'), 'utf8')) as Document

export const OPERATIONS: ContractOperation[] = Object.entries(DOCUMENT.paths).flatMap(([path, methods]) =>
  Object.entries(methods).map(([method, operation]) => ({ ...operation, method: method.toUpperCase(), path })),
)

export const SDK_OPERATIONS = OPERATIONS.filter((operation) => !operation['x-browser-only'])

/** The operation a request addresses; a literal path wins over one with an id. */
export function findOperation(method: string, target: string): ContractOperation {
  const [path = ''] = target.split('?')
  const segments = path.split('/')
  const fits = (pattern: string): boolean => {
    const parts = pattern.split('/')
    return parts.length === segments.length && parts.every((part, at) => part.startsWith('{') || part === segments[at])
  }
  const pattern = path in DOCUMENT.paths ? path : Object.keys(DOCUMENT.paths).find(fits)
  const found = OPERATIONS.find((operation) => operation.path === pattern && operation.method === method)
  if (found === undefined) throw new Error(`no operation for ${method} ${path}`)
  return found
}

/** The name of the method on `client.admin`: x-sdk-name or operationId in camel case. */
export function methodName(operation: ContractOperation): string {
  const name = operation['x-sdk-name'] ?? operation.operationId
  return name.replaceAll(/_([a-z])/g, (_, letter: string) => letter.toUpperCase())
}
