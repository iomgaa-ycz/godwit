import { execFileSync, spawnSync } from 'node:child_process'
import { lstatSync, readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, join, posix } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..', '..')
const BASELINE = 'tools/commentcheck/external_baseline.json'
const LANGUAGES = ['css', 'dockerfile', 'go', 'html', 'makefile', 'py', 'shell', 'ts']
const EXTENSIONS = ['.ts', '.tsx', '.mts', '.cts', '.js', '.mjs', '.cjs']
const SKIPPED = 'reference/'
const SCOPES = new Map([
  ['--web', { directory: 'web', covers: (name) => !name.startsWith('sdk/js/') }],
  ['--sdk-js', { directory: 'sdk/js', covers: (name) => name.startsWith('sdk/js/') }],
])

const TYPED_EXTENSIONS = ['.ts', '.tsx', '.mts', '.cts']
const TYPE_CHECKED = [
  'web/src/',
  'web/vite.config.ts',
  'web/vitest.config.ts',
  'sdk/js/src/',
  'sdk/js/test/',
  'sdk/js/scripts/',
]
const OVERLOOKED = /[._-]min\.[^/]+$|(?:^|\/)(?:\.|(?:node_modules|bower_components|jspm_packages|dist|coverage)\/)/i
const LINTER_CONFIGS = ['web/.oxlintrc.json', 'sdk/js/.oxlintrc.json']
const LINTER_CONFIG_NAME = /^(?:\.oxlintrc|oxlint\.config)(?:\.|$)/i
const LINTED = ['web/', 'sdk/js/']
const UNLINTED = [
  'web/node_modules/',
  'web/dist/',
  'web/src/api/generated/',
  'sdk/js/node_modules/',
  'sdk/js/dist/',
  'sdk/js/src/generated/',
]

const SDK_DIRECTORY = 'sdk/js/src/'
const SDK_INDEX = 'sdk/js/src/index.ts'
const SDK_GENERATED = 'sdk/js/src/generated/'
const SDK_CONTRACT = 'sdk/js/src/generated/openapi.ts'
const GENERATED_LINE = '// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit.'

const SHEBANG = /^#! ?(\/[A-Za-z0-9_./-]+)((?: [A-Za-z0-9_.=/-]+){0,3})$/
const PRIVATE_REFERENCE = /(?:^|[^a-z])(?:adr|task)s?[^a-z0-9]*\p{Nd}/iu
const PENDING_WORK = /(?:^|[^a-z])(?:todo|fixme|(?:to[^a-z0-9\s]do|hack|xxx)s?(?:$|[^a-z]))/iu
const ENVIRONMENT = /^\/\/ @vitest-environment (?:node|jsdom|happy-dom)$/
const REFERENCE = /^\/\/\/ <reference types="([A-Za-z0-9@/._-]+)" \/>$/
const AMBIENT_TYPES = 'vite/client'
const EXPECT_ERROR = /^\/\/ @ts-expect-error (.+)$/
const DISABLE_NEXT = /^\/\/ oxlint-disable-next-line ([a-z0-9@][a-z0-9@/_-]*(?:, ?[a-z0-9@][a-z0-9@/_-]*)*) -- (.+)$/
const DIRECTIVE_WORDS =
  /@ts-[a-z]|(?:eslint|oxlint|biome|prettier|tslint|stylelint)-(?:disable|enable|ignore)|@vitest-environment|@jest-environment|<reference\b|sourceMappingURL|(?:istanbul|c8|v8) ignore|@jsx|[@#]__[a-z]/i
const EXTERNAL_FORMS = [/^\/\/ EXTERNAL: (.*)$/, /^\/\* EXTERNAL: (.*) \*\/$/]
const JSDOC = /^\/\*\*[^*/].*\p{L}.*\*\/$/su
const UNPRINTABLE = /[^\p{L}\p{M}\p{N}\p{P}\p{S} ]/u
const IGNORABLE = /\p{Default_Ignorable_Code_Point}/u
const BRAILLE_BLANK = String.fromCodePoint(0x2800)
const NOTHING_NEXT = /^(?:$|[)\]}>]|\/>)/

const MESSAGES = {
  'prohibited-comment': 'remove all prose comments from code files',
  'prohibited-docstring': 'remove docstrings and bare string statements',
  'invalid-external':
    'write one visible line `EXTERNAL: <fact or link>` without ADR/TASK numbers or TODO/FIXME/HACK/XXX',
  'unclassified-file': 'keep the linter configuration in web/.oxlintrc.json and sdk/js/.oxlintrc.json only',
}

const DIRECTIVE_MESSAGES = {
  form: 'use the exact form and position tools/commentcheck/README.md gives for this tool directive, naming a rule or reason, or remove it',
  scope:
    'the tool this directive speaks to does not check this file, so remove the directive; tools/commentcheck/README.md lists the files it checks',
  reason:
    'write the reason of this directive as visible text with a letter, without ADR/TASK numbers or TODO/FIXME/HACK/XXX',
  place:
    'put this directive on a line of its own directly above the code it covers, not before a blank line, a closing bracket or the end of the file',
}

class UsageError extends Error {}

function loadLimit() {
  const text = readFileSync(join(ROOT, BASELINE), 'utf8')
  const document = JSON.parse(text)
  if (JSON.stringify(document) !== text.replace(/\s/g, '')) {
    throw new UsageError(`${BASELINE}: a key appears twice or a value is not written plainly`)
  }
  const { max_by_language: limits, ...rest } = document ?? {}
  if (limits === null || typeof limits !== 'object' || Array.isArray(limits) || Object.keys(rest).length > 0) {
    throw new UsageError(`${BASELINE}: expected one object named max_by_language`)
  }
  for (const [language, limit] of Object.entries(limits)) {
    if (!LANGUAGES.includes(language)) throw new UsageError(`${BASELINE}: unknown language "${language}"`)
    if (!Number.isSafeInteger(limit) || limit < 0) throw new UsageError(`${BASELINE}: invalid limit for "${language}"`)
  }
  return limits.ts ?? 0
}

const extension = (name) => /\.[^./]*$/.exec(name)?.[0] ?? ''

const status = (name) => lstatSync(join(ROOT, name), { throwIfNoEntry: false })

const strayConfig = (name) => LINTER_CONFIG_NAME.test(posix.basename(name)) && !LINTER_CONFIGS.includes(name)

function isScript(name) {
  if (strayConfig(name) || !status(name).isFile()) return false
  if (posix.basename(name).includes('.') || name.startsWith('.githooks/')) return EXTENSIONS.includes(extension(name))
  const [firstLine] = readFileSync(join(ROOT, name), 'utf8').split('\n', 1)
  const [, command, options] = SHEBANG.exec(firstLine) ?? []
  if (command === undefined) return false
  const program = posix.basename(command)
  const words = options.split(' ').filter((word) => word !== '' && !word.startsWith('-') && !word.includes('='))
  return (program === 'env' ? posix.basename(words[0] ?? '') : program) === 'node'
}

function listFiles() {
  const listed = execFileSync('git', ['ls-files', '-co', '--exclude-standard', '--deduplicate', '-z'], {
    cwd: ROOT,
    encoding: 'utf8',
    maxBuffer: 64 * 1024 * 1024,
  })
  return listed.split('\0').filter((name) => name !== '' && !name.startsWith(SKIPPED) && status(name) !== undefined)
}

const within = (name, scopes) =>
  scopes.some((scope) => name === scope || (scope.endsWith('/') && name.startsWith(scope)))

const linted = (name) => EXTENSIONS.includes(extension(name)) && within(name, LINTED) && !within(name, UNLINTED)

const typeChecked = (name) =>
  TYPED_EXTENSIONS.includes(extension(name)) &&
  !posix.basename(name).includes('.d.') &&
  !(name.endsWith('.tsx') && status(name.replace(/x$/, '')) !== undefined) &&
  within(name, TYPE_CHECKED)

function ignoredByGit(name) {
  const { status: code, stderr } = spawnSync('git', ['check-ignore', '--no-index', '--quiet', '--', name], { cwd: ROOT })
  if (code !== 0 && code !== 1) throw new Error(`ask git whether ${name} is ignored: ${stderr}`)
  return code === 0
}

const visible = (text) => !UNPRINTABLE.test(text) && !IGNORABLE.test(text) && !text.includes(BRAILLE_BLANK)

const blankLine = (gap) => gap.split('\n').length > 2

const startsLine = (text, offset) => /^[ \t]*$/.test(text.slice(text.lastIndexOf('\n', offset - 1) + 1, offset))

function validReason(reason) {
  return (
    reason.trim() === reason &&
    /\p{L}/u.test(reason) &&
    visible(reason) &&
    !PRIVATE_REFERENCE.test(reason) &&
    !PENDING_WORK.test(reason)
  )
}

function plainJSDoc(text) {
  return (
    JSDOC.test(text) &&
    visible(text.replace(/[\n\t]/g, ' ')) &&
    !text.includes('EXTERNAL:') &&
    !PRIVATE_REFERENCE.test(text) &&
    !PENDING_WORK.test(text) &&
    !DIRECTIVE_WORDS.test(text)
  )
}

function createChecker(ts) {
  const { SyntaxKind } = ts

  function parse(name) {
    return ts.createSourceFile(name, readFileSync(join(ROOT, name), 'utf8'), ts.ScriptTarget.Latest, true)
  }

  function collect(source) {
    const { text } = source
    const comments = new Map()
    const shebang = /^#![^\r\n]*/.exec(text)
    if (shebang) comments.set(0, { start: 0, text: shebang[0], next: source, first: true, last: false })
    let tokens = 0
    const visit = (node) => {
      if (node.kind >= SyntaxKind.FirstJSDocNode && node.kind <= SyntaxKind.LastJSDocNode) return
      if (node.kind < SyntaxKind.FirstToken || node.kind > SyntaxKind.LastToken) {
        if (node.kind !== SyntaxKind.EndOfFileToken) {
          node.getChildren(source).forEach(visit)
          return
        }
      }
      if (node.kind !== SyntaxKind.JsxText) {
        const start = node.getStart(source)
        const ranges = new Map()
        for (const range of [
          ...(ts.getTrailingCommentRanges(text, node.pos) ?? []),
          ...(ts.getLeadingCommentRanges(text, node.pos) ?? []),
        ]) {
          if (range.pos >= node.pos && range.end <= start) ranges.set(range.pos, range)
        }
        for (const { pos, end } of [...ranges.values()].sort((left, right) => left.pos - right.pos)) {
          const closed = text.startsWith('/*', pos) || end === text.length || text[end] === '\n'
          if (comments.has(pos)) continue
          comments.set(pos, {
            start: pos,
            text: text.slice(pos, closed ? end : end + 1),
            next: node,
            first: tokens === 0,
            last: node.kind === SyntaxKind.EndOfFileToken,
          })
        }
      }
      tokens += 1
    }
    visit(source)
    return [...comments.values()]
  }

  function publicNames() {
    const modules = new Map()
    for (const statement of parse(SDK_INDEX).statements) {
      if (!ts.isExportDeclaration(statement) || !statement.moduleSpecifier?.text.startsWith('./')) continue
      const target = `${statement.moduleSpecifier.text.replace(/\.js$/, '')}.ts`
      const module = posix.join(posix.dirname(SDK_INDEX), target)
      const known = modules.get(module) ?? { everything: false, names: new Set() }
      const clause = statement.exportClause
      if (clause && ts.isNamedExports(clause)) {
        for (const element of clause.elements) known.names.add((element.propertyName ?? element.name).text)
      } else {
        known.everything = true
      }
      modules.set(module, known)
    }
    modules.set(SDK_INDEX, { everything: true, names: new Set() })
    return modules
  }

  const hasModifier = (node, ...kinds) =>
    (ts.canHaveModifiers(node) ? (ts.getModifiers(node) ?? []) : []).some((modifier) => kinds.includes(modifier.kind))

  function declaredName(statement) {
    if (ts.isVariableStatement(statement)) {
      const { declarations, flags } = statement.declarationList
      const constant = (flags & ts.NodeFlags.BlockScoped) === ts.NodeFlags.Const
      return constant && ts.isIdentifier(declarations[0].name) ? declarations[0].name.text : undefined
    }
    const named =
      ts.isInterfaceDeclaration(statement) ||
      ts.isTypeAliasDeclaration(statement) ||
      ts.isClassDeclaration(statement) ||
      ts.isFunctionDeclaration(statement) ||
      ts.isEnumDeclaration(statement)
    return named ? statement.name?.text : undefined
  }

  function isPublicStatement(statement, exported) {
    if (!hasModifier(statement, SyntaxKind.ExportKeyword)) return false
    const name = declaredName(statement)
    return name !== undefined && (exported.everything || exported.names.has(name))
  }

  function isPublicNode(node, source, exported) {
    if (node.parent === source) return isPublicStatement(node, exported)
    if (ts.isTypeElement(node)) {
      let statement = node
      while (statement.parent !== source) statement = statement.parent
      const described = ts.isInterfaceDeclaration(statement) || ts.isTypeAliasDeclaration(statement)
      if (described) return isPublicStatement(statement, exported)
    }
    return (
      ts.isClassElement(node) &&
      ts.isClassDeclaration(node.parent) &&
      node.parent.parent === source &&
      isPublicStatement(node.parent, exported) &&
      !ts.isClassStaticBlockDeclaration(node) &&
      !ts.isSemicolonClassElement(node) &&
      !(node.name && ts.isPrivateIdentifier(node.name)) &&
      !hasModifier(node, SyntaxKind.PrivateKeyword, SyntaxKind.ProtectedKeyword)
    )
  }

  function isDocumentation(comment, source, exported) {
    if (exported === undefined || comment.last || !plainJSDoc(comment.text)) return false
    if (!startsLine(source.text, comment.start)) return false
    const start = comment.next.getStart(source)
    const gap = source.text.slice(comment.start + comment.text.length, start)
    if (gap.trim() !== '' || blankLine(gap)) return false
    for (let node = comment.next; node !== source && node.getStart(source) === start; node = node.parent) {
      if (isPublicNode(node, source, exported)) return true
    }
    return false
  }

  function isGenerated(comment, name, source) {
    if (!name.startsWith(SDK_GENERATED)) return false
    if (comment.start === 0 && comment.text === GENERATED_LINE) return true
    return name === SDK_CONTRACT && startsLine(source.text, comment.start) && plainJSDoc(comment.text)
  }

  function annotates(comment, comments, text) {
    let end = comment.start + comment.text.length
    for (const next of comments) {
      if (next.start < end) continue
      const gap = text.slice(end, next.start)
      if (gap.trim() !== '' || blankLine(gap)) break
      end = next.start + next.text.length
    }
    const rest = text.slice(end)
    const code = rest.trimStart()
    return !blankLine(rest.slice(0, rest.length - code.length)) && !NOTHING_NEXT.test(code)
  }

  function directiveProblem(comment, comments, name, source) {
    if (comment.start === 0 && (ENVIRONMENT.test(comment.text) || SHEBANG.test(comment.text))) return undefined
    const types = comment.first ? REFERENCE.exec(comment.text)?.[1] : undefined
    if (types === AMBIENT_TYPES) return undefined
    const expected = EXPECT_ERROR.exec(comment.text)?.[1]
    const [, rules, purpose] = DISABLE_NEXT.exec(comment.text) ?? []
    if (rules?.split(/, ?/).includes('all')) return 'form'
    const reason = expected ?? purpose
    if (types === undefined && reason === undefined) return 'form'
    if (!(rules === undefined ? typeChecked(name) : linted(name)) || OVERLOOKED.test(name)) return 'scope'
    if (reason !== undefined && !validReason(reason)) return 'reason'
    const placed = startsLine(source.text, comment.start) && annotates(comment, comments, source.text)
    if (reason !== undefined && !placed) return 'place'
    return ignoredByGit(name) ? 'scope' : undefined
  }

  function isBareText(expression) {
    let text = expression
    for (let outer; outer !== text; ) {
      outer = text
      text = ts.skipOuterExpressions(ts.isVoidExpression(text) ? text.expression : text)
    }
    return (ts.isStringLiteralLike(text) || ts.isTemplateExpression(text)) && text.text !== 'use strict'
  }

  function standingTexts(source) {
    const found = []
    const visit = (node) => {
      if (ts.isExpressionStatement(node) && isBareText(node.expression)) found.push(node.getStart(source))
      ts.forEachChild(node, visit)
    }
    let end = 0
    for (const statement of source.statements) {
      if (statement.pos < end) continue
      end = statement.end
      visit(statement)
    }
    return found
  }

  function check(name, modules) {
    const source = parse(name)
    const findings = []
    const externals = []
    const report = (offset, rule, message = MESSAGES[rule]) => {
      const line = source.getLineAndCharacterOfPosition(offset).line + 1
      findings.push({ name, line, rule, message })
    }
    const exported = name.startsWith(SDK_DIRECTORY) && !name.startsWith(SDK_GENERATED) ? modules.get(name) : undefined
    for (const problem of source.parseDiagnostics) {
      report(problem.start, 'unparsable-source', ts.flattenDiagnosticMessageText(problem.messageText, ' '))
    }
    const comments = collect(source)
    for (const comment of comments) {
      if (isGenerated(comment, name, source) || isDocumentation(comment, source, exported)) continue
      const problem = directiveProblem(comment, comments, name, source)
      if (problem === undefined) continue
      const external = EXTERNAL_FORMS.map((form) => form.exec(comment.text)?.[1]).find((reason) => reason !== undefined)
      if (external !== undefined && validReason(external)) {
        externals.push({ name, line: source.getLineAndCharacterOfPosition(comment.start).line + 1 })
      } else if (DIRECTIVE_WORDS.test(comment.text)) {
        report(comment.start, 'invalid-directive', DIRECTIVE_MESSAGES[problem])
      } else {
        report(comment.start, comment.text.includes('EXTERNAL:') ? 'invalid-external' : 'prohibited-comment')
      }
    }
    for (const offset of standingTexts(source)) report(offset, 'prohibited-docstring')
    findings.sort((left, right) => left.line - right.line)
    return { findings, externals }
  }

  return { check, publicNames }
}

function main(args) {
  const scope = args.length === 1 ? SCOPES.get(args[0]) : undefined
  if (scope === undefined) throw new UsageError('usage: node check-ts.mjs --web | --sdk-js')
  const limit = loadLimit()
  const ts = createRequire(join(ROOT, scope.directory, 'package.json'))('typescript')
  const { check, publicNames } = createChecker(ts)
  const listed = listFiles()
  const names = listed.filter(isScript)
  if (!names.some((name) => name.startsWith(`${scope.directory}/`))) {
    throw new UsageError(`no script files under ${scope.directory}`)
  }
  const modules = names.includes(SDK_INDEX) ? publicNames() : new Map()
  const results = names.map((name) => ({ name, ...check(name, modules) }))
  const findings = results.flatMap((result) => result.findings)
  for (const name of listed.filter(strayConfig)) {
    findings.push({ name, line: 1, rule: 'unclassified-file', message: MESSAGES['unclassified-file'] })
  }
  const covered = findings.filter(({ name }) => scope.covers(name))
  const externals = results.flatMap((result) => result.externals)
  if (externals.length > limit) {
    const message = `ts has ${externals.length} EXTERNAL comment(s), cap ${limit}; prove the fact with code or a test instead of raising the cap`
    covered.push({ ...externals[limit], rule: 'external-ratchet-exceeded', message })
  }
  if (externals.length < limit) {
    const message = `ts has ${externals.length} EXTERNAL comment(s), cap ${limit}; lower the cap to ${externals.length}`
    covered.push({ name: BASELINE, line: 1, rule: 'external-ratchet-slack', message })
  }
  for (const { name, line, rule, message } of covered) process.stdout.write(`${name}:${line}: ${rule}: ${message}\n`)
  if (covered.length > 0) process.stdout.write(`check-ts: ${covered.length} finding(s)\n`)
  return covered.length > 0 ? 1 : 0
}

try {
  process.exitCode = main(process.argv.slice(2))
} catch (error) {
  process.stderr.write(`check-ts: ${error instanceof UsageError ? error.message : error.stack}\n`)
  process.exitCode = 2
}
