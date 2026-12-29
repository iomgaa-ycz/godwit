package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type sample struct {
	path   string
	source string
	want   string
}

const (
	corpusIndex = "export type { Shown, Settings } from './types.js'\n" +
		"export { type Mode, Client as Gateway, LIMIT, start } from './client.js'\n" +
		"export * from './every.js'\n" +
		"export * as nested from './nested.js'\n" +
		"export * from './positions.js'\n" +
		"export * from './contents.js'\n"
)

func ownLines(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

var tsSamples = []sample{
	{"web/src/clean.ts", "export const url = `http://${host}/a//b`\n", ""},
	{"web/src/line.ts", "const a = 1 // prose\n", "1:prohibited-comment"},
	{"web/src/block.ts", "const a = /* prose */ 1\n", "1:prohibited-comment"},
	{"web/src/doc.ts", "/** prose */\nexport const a = 1\n", "1:prohibited-comment"},
	{"web/src/text-first.ts", "'The retry budget is three because the upstream drops the first call.'\nconst a = 1\n", "1:prohibited-docstring"},
	{"web/src/text-body.ts", "function f() {\n  'prose'\n  g()\n  \"prose\";\n  `prose ${a}`\n  if (a) 'prose'\n  return () => { 'prose' }\n}\n", "2:prohibited-docstring 4:prohibited-docstring 5:prohibited-docstring 6:prohibited-docstring 7:prohibited-docstring"},
	{"web/src/text-value.tsx", "'use strict'\nimport 'a'\nimport b from\n  'b'\ntype C =\n  | 'c'\n  | 'd'\ninterface E {\n  f: 'g'\n  'h': 'i'\n}\nconst j = c\n  ? 'k'\n  : 'l'\nconst m = <n o='p'>{'q'}{`r`}</n>\nconst s = ['t',\n  'u'\n]\nf`v`\n'w'.x()\n", ""},
	{"web/src/end.ts", "const a = 1\n// prose", "2:prohibited-comment"},
	{"web/src/empty-block.ts", "function f() {\n  // prose\n}\n", "2:prohibited-comment"},
	{"web/src/only.ts", "// prose\n", "1:prohibited-comment"},
	{"web/src/string.ts", `const a = "// no" + '/* no */' + "\"// no"` + "\n", ""},
	{"web/src/string-tail.ts", `const a = "x\\" // prose` + "\n", "1:prohibited-comment"},
	{"web/src/template.ts", "const a = `x ${b /* prose */} // no ${`y ${c} /* no */`} z`\n", "1:prohibited-comment"},
	{"web/src/template-brace.ts", "const a = `${{ b: `}` }.b}// no`; let c // prose\n", "1:prohibited-comment"},
	{"web/src/template-multi.ts", "const a = `\n// no\n${\n// prose\nb}`\n", "4:prohibited-comment"},
	{"web/src/template-tag.ts", "const a = String.raw`\\`// no ${b}`\n", ""},
	{"web/src/regex.ts", `const a = /https:\/\//, b = /[/*]/g, c = /[//]/` + "\n", ""},
	{"web/src/division.ts", "const a = b / c / d // prose\n", "1:prohibited-comment"},
	{"web/src/division-call.ts", "const a = f(1) / g[0] / 2 // prose /\n", "1:prohibited-comment"},
	{"web/src/regex-control.ts", "if (a) /[/*]/.test(b)\nconst c = (a) / 2 // prose /\n", "2:prohibited-comment"},
	{"web/src/regex-return.ts", "function f() {\n  return /'\\/*/\n}\n", ""},
	{"web/src/division-brace.ts", "const a = { b: 1 }.b / 2 // prose\nconst c = a! / 2 // prose\n", "1:prohibited-comment 2:prohibited-comment"},
	{"web/src/member-word.ts", "const a = b.return / 2 // prose /\n", "1:prohibited-comment"},
	{"web/src/generic.ts", "const a = <T>(b: T) => b // prose\n", "1:prohibited-comment"},
	{"web/src/shift.ts", "const a = 1 << b, c = a >> 2 // prose\n", "1:prohibited-comment"},
	{"web/src/jsx.tsx", "export const A = () => (\n  <p title=\"// no\">\n    http://no /* no */ it's\n    {/* prose */}\n    {b /* prose */}\n  </p>\n)\n", "4:prohibited-comment 5:prohibited-comment"},
	{"web/src/jsx-attribute.tsx", "export const A = () => (\n  <B\n    // prose\n    c={1 /* prose */}\n    d=<i>// no</i>\n  />\n)\n", "3:prohibited-comment 4:prohibited-comment"},
	{"web/src/jsx-nested.tsx", "export const A = <><b>{c ? <i>// no</i> : <u />}</b>/* no */</> // prose\n", "1:prohibited-comment"},
	{"web/src/jsx-generic.tsx", "const a = <T,>(b: T) => b // prose\nconst c = <T extends D>(b: T) => <i>// no</i>\ntype E = { f: <T>(b: T) => T } // prose\n", "1:prohibited-comment 3:prohibited-comment"},
	{"web/src/jsx-optional.tsx", "const a = b?.<C>(1) // prose\nconst d = e < f || g > h // prose\n", "1:prohibited-comment 2:prohibited-comment"},
	{"web/src/script.mjs", "#!/usr/bin/env node\nexport const a = 1\n", ""},
	{"sdk/js/src/markup.tsx", "export const a = <b>\n  <c />\n</b>\n", ""},
	{"web/src/separator.ts", "const a = 1 // EXTERNAL: hidden" + string(rune(0x2028)) + "const b = 1\n", "1:invalid-external"},

	{"web/src/environment.test.ts", "// @vitest-environment node\nconst a = 1\n", ""},
	{"web/src/environment-late.test.ts", "\n// @vitest-environment node\nconst a = 1\n", "2:invalid-directive"},
	{"web/src/environment-prose.test.ts", "// @vitest-environment node because\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/reference.d.ts", "/// <reference types=\"vite/client\" />\n", ""},
	{"web/src/reference-other.ts", "/// <reference types=\"node\" />\nconst a = 1\n", ""},
	{"web/src/reference-unchecked.d.ts", "/// <reference types=\"the-budget-is-three\" />\n", "1:invalid-directive"},
	{"tools/reference-unchecked.mjs", "/// <reference types=\"the-budget-is-three\" />\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/reference-late.ts", "const a = 1\n/// <reference types=\"vite/client\" />\n", "2:invalid-directive"},
	{"web/src/reference-path.ts", "/// <reference path=\"./a.ts\" />\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/expect.ts", "// @ts-expect-error the contract forbids it\nconst a: string = 1\n", ""},
	{"web/src/expect-bare.ts", "// @ts-expect-error\nconst a: string = 1\n", "1:invalid-directive"},
	{"web/src/expect-private.ts", "// @ts-expect-error see ADR-0208\nconst a: string = 1\n", "1:invalid-directive"},
	{"web/src/expect-trailing.ts", "const a = 1 // @ts-expect-error reason\n", "1:invalid-directive"},
	{"web/src/expect-block.ts", "/* @ts-expect-error reason */\nconst a: string = 1\n", "1:invalid-directive"},
	{"web/src/ignore.ts", "// @ts-ignore reason\nconst a: string = 1\n", "1:invalid-directive"},
	{"web/src/nocheck.ts", "// @ts-nocheck\nconst a: string = 1\n", "1:invalid-directive"},
	{"web/src/disable.ts", "// oxlint-disable-next-line react/a-b, no-c -- the input is owned here\nconst a = 1\n", ""},
	{"web/src/disable-reason.ts", "// oxlint-disable-next-line no-c\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/disable-rule.ts", "// oxlint-disable-next-line -- reason\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/disable-all.ts", "// oxlint-disable-next-line all -- reason\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/disable-file.ts", "/* oxlint-disable no-c -- reason */\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/disable-eslint.ts", "// eslint-disable-next-line no-c -- reason\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/disable-stacked.ts", "// @ts-expect-error the contract forbids it\n// oxlint-disable-next-line no-c -- the input is owned here\nconst a: string = 1\n", ""},
	{"web/src/disable-gap.ts", "// oxlint-disable-next-line no-c -- a gap follows\n\nconst a = 1\n// @ts-expect-error a gap follows\n\nconst b: string = 1\n", "1:invalid-directive 4:invalid-directive"},
	{"web/src/disable-chain-gap.ts", "// oxlint-disable-next-line no-c -- the first of two\n// oxlint-disable-next-line no-d -- a gap follows\n\nconst a = 1\n", "1:invalid-directive 2:invalid-directive"},
	{"web/src/disable-end.ts", "function f() {\n  g()\n  // oxlint-disable-next-line no-c -- nothing follows\n}\nf([\n  1,\n  // @ts-expect-error nothing follows\n])\n// oxlint-disable-next-line no-c -- nothing follows\n", "3:invalid-directive 7:invalid-directive 9:invalid-directive"},
	{"web/src/disable-tag.tsx", "export const A = () => (\n  <B\n    // oxlint-disable-next-line no-c -- the attribute is needed\n    c\n    // oxlint-disable-next-line no-c -- nothing follows\n  />\n)\n", "5:invalid-directive"},
	{"web/src/disable-script.mjs", "// oxlint-disable-next-line no-c -- the input is owned here\nconst a = 1\n", ""},
	{"web/src/expect-script.mjs", "// @ts-expect-error no compiler reads this file\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/expect-script.cjs", "// @ts-expect-error no compiler reads this file\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/expect-script.js", "// @ts-expect-error no compiler reads this file\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/expect-typed.mts", "// @ts-expect-error the contract forbids it\nconst a: string = 1\n", ""},
	{"web/src/expect-library.d.ts", "// @ts-expect-error no compiler checks this file\ndeclare const a: string\n", "1:invalid-directive"},
	{"web/src/.expect-hidden.ts", "// @ts-expect-error no compiler reads this file\nconst a = 1\n", "1:invalid-directive"},
	{"web/vitest.config.ts", "// @ts-expect-error the types lag behind\nexport default 1\n", ""},
	{"web/other.config.ts", "// @ts-expect-error no compiler reads this file\nexport default 1\n", "1:invalid-directive"},
	{"tools/unlinted.mjs", "// oxlint-disable-next-line no-c -- no linter reads this file\nconst a = 1\n", "1:invalid-directive"},
	{"tools/unchecked.ts", "// @ts-expect-error no compiler reads this file\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/disable-todo.ts", "// oxlint-disable-next-line no-c -- TODO remove\nconst a = 1\n", "1:invalid-directive"},

	{"web/src/external.ts", "// EXTERNAL: https://example.invalid/issue/1\nconst a = 1 /* EXTERNAL: Safari drops the event. */\n", ""},
	{"web/src/external-empty.ts", "// EXTERNAL:\nconst a = 1\n", "1:invalid-external"},
	{"web/src/external-space.ts", "// EXTERNAL: \nconst a = 1\n", "1:invalid-external"},
	{"web/src/external-symbols.ts", "// EXTERNAL: ...\nconst a = 1\n", "1:invalid-external"},
	{"web/src/external-private.ts", "// EXTERNAL: see adr 208\n// EXTERNAL: see TASK-7\nconst a = 1\n", "1:invalid-external 2:invalid-external"},
	{"web/src/external-todo.ts", "// EXTERNAL: TODO check\n// EXTERNAL: fixme later\nconst a = 1\n", "1:invalid-external 2:invalid-external"},
	{"web/src/external-multi.ts", "/* EXTERNAL: one\n two */\nconst a = 1\n", "1:invalid-external"},
	{"web/src/external-cr.ts", "// EXTERNAL: one\r\nconst a = 1\n", "1:invalid-external"},
	{"web/src/external-doc.ts", "/** EXTERNAL: one */\nconst a = 1\n", "1:invalid-external"},
	{"web/src/external-unspaced.ts", "//EXTERNAL: one\nconst a = 1\n", "1:invalid-external"},
	{"web/src/external-tail.ts", "// EXTERNAL: one\n// goes on\nconst a = 1\n", "2:prohibited-comment"},

	{"tools/division.mjs", "const as = 4, satisfies = 2\nconst a = as / 2 // prose\nconst b = satisfies / 2 // prose /\nconst c = d.of / 2 // prose /\nconst e = d.yield / 2 // prose /\n", "2:prohibited-comment 3:prohibited-comment 4:prohibited-comment 5:prohibited-comment"},
	{"tools/regex.mjs", "a = /[/*]/\nb = c ? /[/*]/ : /[/*]/\nif (a) /[/*]/.test(b)\nswitch (c) {\n  case /[/*]/.test(b):\n    debugger\n    /[/*]/.test(b)\n    break\n}\n++/[/*]/.lastIndex\n", ""},
	{"tools/postfix.mjs", "a++ / 2 // prose /\nb-- / 2 // prose /\n", "1:prohibited-comment 2:prohibited-comment"},
	{"tools/leading.tsx", "const a = b\n  ? <i>// no</i>\n  : (<u>// no</u>)\ntype C = { d: string; <T>(e: T): T } // prose\n", "4:prohibited-comment"},
	{"tools/run", "#!/usr/bin/env node\nconst a = 1 // prose\n", "2:prohibited-comment"},
	{"tools/.mjs", "const a = 1 // prose\n", "1:prohibited-comment"},
	{"sdk/js/dist/built.ts", "// prose\nexport const a = 1\n", "1:prohibited-comment"},
	{"web/dist/built.ts", "// prose\nexport const a = 1\n", "1:prohibited-comment"},
	{"web/src/api/generated/openapi.ts", "// prose\nexport const a = 1\n", "1:prohibited-comment"},

	{"sdk/js/src/positions.ts", ownLines(
		"function join() {",
		"} /** Internal helper: joins secrets because the redactor needs one list. */",
		"export class Shown {",
		"  readonly #key = 1 /** Internal prose about the private field. */",
		"  open = 2",
		"  /** Public. */",
		"  closed = 3",
		"}",
	), "2:prohibited-comment 4:prohibited-comment"},
	{"sdk/js/src/contents.ts", ownLines(
		"/** Waits for a task to finish. */",
		"export const a = 1",
		"/** see x_ADR-0301 */",
		"export const b = 1",
		"/** HACK for old servers */",
		"export const c = 1",
		"/** TO-DO describe it */",
		"export const d = 1",
		"/** EXTERNAL: servers differ. */",
		"export const e = 1",
		"/** Returns"+string(rune(0x3164))+"the value. */",
		"export const f = 1",
		"/** Uses eslint-disable text. */",
		"export const g = 1",
		"/** Returns the value.\r */",
		"export const h = 1",
	), "3:prohibited-comment 5:prohibited-comment 7:prohibited-comment 9:invalid-external 11:prohibited-comment 13:invalid-directive 15:prohibited-comment"},
	{"tools/external.mjs", "// EXTERNAL: Node rounds the timer.\nconst a = 1\n", ""},
	{"sdk/js/scripts/external.ts", "// EXTERNAL: Node rounds the timer.\nconst a = 1\n", ""},
	{"sdk/js/test/a.test.ts", "/** prose */\nexport const LIMIT = 1\n", "1:prohibited-comment"},
	{"sdk/js/scripts/generate.ts", "// prose\nexport const LIMIT = 1\n", "1:prohibited-comment"},
	{"sdk/js/src/generated/openapi.ts", "// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit.\nexport interface paths {\n  /** accounts */\n  a: 1\n  // prose\n  /* prose */\n  b: 2 /** see ADR-0208 */\n}\n", "5:prohibited-comment 6:prohibited-comment 7:prohibited-comment"},
	{"sdk/js/src/generated/shapes.ts", "// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit.\n/** prose */\nexport const SHAPES = {}\n", "2:prohibited-comment"},
	{"sdk/js/src/generated/late.ts", "\n// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit.\nexport const a = 1\n", "2:prohibited-comment"},
	{"sdk/js/src/index.ts", corpusIndex, ""},
	{"sdk/js/src/internal.ts", "/** prose */\nexport function start(): void {}\n", "1:prohibited-comment"},
	{"sdk/js/src/every.ts", "/** Public. */\nexport function anything(): void {}\n/** Private. */\nfunction hidden(): void {}\n", "3:prohibited-comment"},
	{"sdk/js/src/nested.ts", "/** Public. */\nexport enum Level { Low }\n", ""},
	{"sdk/js/src/types.ts", ownLines(
		"/** Private alias. */",
		"type Hidden = { a: 1 }",
		"/** Exported but not public. */",
		"export type Inner = {",
		"  /** Not public. */",
		"  a: 1",
		"}",
		"/** Public. */",
		"export type Shown = Hidden & {",
		"  /** Public member. */",
		"  readonly a: string",
		"  /** Public member. */",
		"  'b-c'?: { ",
		"    /** Public nested member. */",
		"    d: 1; /** Shares a line with code. */ e: 2,",
		"    /** Public after comma. */",
		"    f: 3",
		"  }",
		"  /** Public method. */",
		"  g(",
		"    /** Parameter. */",
		"    h: string): void",
		"  /** Public signature. */",
		"  <T>(a: T): T",
		"  /** Public index. */",
		"  [key: string]: unknown",
		"  // Line comment.",
		"  i: 1",
		"  /* Plain block. */",
		"  j: 1",
		"  /** Detached. */",
		"",
		"  k: /** Inside a type. */ 1 |",
		"    /** Union arm. */",
		"    2",
		"  /** Last. */",
		"}",
		"/** Mapped alias. */",
		"type Mapped = { /** Key. */ [K in 'a']: K }",
		"export interface Settings",
		"  extends Shown {",
		"  /** Public. */",
		"  get value(): string",
		"  /** see TASK-12 */",
		"  l: 1",
		"  /** @ts-ignore */",
		"  m: 1",
		"}",
		"/** After. */",
		"const settings = { /** Object member. */ a: 1 }",
	), "1:prohibited-comment 3:prohibited-comment 5:prohibited-comment 15:prohibited-comment 21:prohibited-comment 27:prohibited-comment 29:prohibited-comment 31:prohibited-comment 33:prohibited-comment 34:prohibited-comment 36:prohibited-comment 38:prohibited-comment 39:prohibited-comment 44:prohibited-comment 46:invalid-directive 49:prohibited-comment 50:prohibited-comment"},
	{"sdk/js/src/client.ts", ownLines(
		"import { Hidden } from './types.js'",
		"/** Public. */",
		"export type Mode = 'a' | 'b'",
		"/** Public constant. */",
		"export const LIMIT = { /** Object member. */ a: 1 }",
		"/** Public function. */",
		"export async function start(options: {",
		"  /** Parameter member. */",
		"  a: string",
		"}): Promise<void> {",
		"  /** Body. */",
		"  const b = 1",
		"  type Local = {",
		"    /** Local member. */",
		"    c: 1",
		"  }",
		"}",
		"/** Public. */",
		"",
		"export abstract class Gateway {}",
		"/** Public class. */",
		"export class Client extends Base<{ /** Argument. */ a: 1 }> {",
		"  /** Public field. */",
		"  readonly admin: { /** Nested. */ a: 1 } = make({ /** Object. */ a: 1 })",
		"  /** Private field. */",
		"  readonly #prefix: string",
		"  /** Private field. */",
		"  private readonly key: string = ''",
		"  /** Protected method. */",
		"  protected static run(): void {}",
		"  /** Public constructor. */",
		"  constructor() {",
		"    super()",
		"    /** Body. */",
		"    this.a = 1",
		"  }",
		"  /** Public method. */",
		"  static async *each<T>(): AsyncGenerator<T> {}",
		"  /** Public accessor. */",
		"  get value(): number { return 1 }",
		"  /** Static block. */",
		"  static { start() }",
		"  /** Named like a modifier. */",
		"  private = 1;",
		"  /** Computed. */",
		"  [Symbol.iterator]() {}",
		"  b = 1 /** Trailing. */",
		"  /** First of two. */",
		"  /** Second of two. */",
		"  c = 2",
		"  /** Class end. */",
		"}",
		"/** Not exported by index. */",
		"export class Other { /** Member. */ a = 1 }",
		"/** End of file. */",
	), "5:prohibited-comment 8:prohibited-comment 11:prohibited-comment 14:prohibited-comment 18:prohibited-comment 22:prohibited-comment 24:prohibited-comment 24:prohibited-comment 25:prohibited-comment 27:prohibited-comment 29:prohibited-comment 34:prohibited-comment 41:prohibited-comment 47:prohibited-comment 48:prohibited-comment 51:prohibited-comment 53:prohibited-comment 54:prohibited-comment 55:prohibited-comment"},
}

const (
	corpusDisable = "// oxlint-disable-next-line no-c -- the budget is three\nconst a = 1\n"
	corpusExpect  = "// @ts-expect-error the budget is three\nconst a: string = 1\n"
	corpusIgnored = "a = 1  # type: ignore[misc,arg-type]\n"
	corpusCase    = "switch (1) { case (a): b => 1\n'prose' }\n"
)

var tsScopeSamples = []sample{
	{"web/src/scope/a.min.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/scope/a-min.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/scope/a_min.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/scope/a.MIN.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/scope/a.min.b.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/scope/admin.ts", corpusDisable, ""},
	{"web/src/scope/min.ts", corpusDisable, ""},
	{"sdk/js/src/a.min.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/scope/expect.min.ts", corpusExpect, "1:invalid-directive"},
	{"web/src/.hid/a.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/scope/.dot.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/node_modules/a.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/bower_components/a.ts", corpusExpect, "1:invalid-directive"},
	{"web/src/jspm_packages/a.ts", corpusExpect, "1:invalid-directive"},
	{"web/src/dist/a.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/coverage/a.ts", corpusDisable, "1:invalid-directive"},
	{"web/src/coverage.ts", corpusDisable, "1:invalid-directive"},
	{"sdk/js/test/coverage.ts", corpusExpect, "1:invalid-directive"},
	{"web/tool", "#!/usr/bin/env node\n" + corpusDisable, "2:invalid-directive"},
	{"web/src/scope/pair.ts", corpusExpect, ""},
	{"web/src/scope/pair.tsx", corpusExpect, "1:invalid-directive"},
	{"sdk/js/test/pair.ts", corpusExpect, ""},
	{"sdk/js/test/pair.tsx", corpusExpect, "1:invalid-directive"},
	{"web/src/scope/types.ts", "/// <reference types=\"node\" />\nconst a = 1\n", ""},
	{"web/src/scope/types.tsx", "/// <reference types=\"node\" />\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/scope/types.min.ts", "/// <reference types=\"node\" />\nconst a = 1\n", "1:invalid-directive"},
	{"web/src/scope/linted-pair.ts", "const a = 1\n", ""},
	{"web/src/scope/linted-pair.tsx", corpusDisable, ""},
	{"web/src/scope/alone.tsx", corpusExpect, ""},
	{"web/.oxlintrc.json", "{}\n", ""},
	{"sdk/js/.oxlintrc.json", "{}\n", ""},
	{".oxlintrc.json", "{}\n", "1:unclassified-file"},
	{"web/src/scope/.oxlintrc.json", "{\"ignorePatterns\":[\"**\"]}\n", "1:unclassified-file"},
	{"web/src/scope/.oxlintrc.jsonc", "{}\n", "1:unclassified-file"},
	{"sdk/js/src/.oxlintrc.json", "{}\n", "1:unclassified-file"},
	{"web/src/scope/oxlint.config.ts", "export default { ignorePatterns: ['**'] }\n", "1:unclassified-file"},
	{"sdk/js/oxlint.config.mts", "export default {}\n", "1:unclassified-file"},
}

var tsStandingSamples = []sample{
	{"web/src/standing/wrapped.ts", ownLines(
		"'prose' satisfies string",
		"`prose",
		"${a}` satisfies string",
		"void 'prose';",
		"('prose')",
		"'prose' as const",
		"'prose'!",
		"void ('prose' satisfies string);",
		"((void `prose`)!) as unknown as string | undefined;",
		"<string>'prose'",
		"'prose'<string>",
		"'prose' as typeof a.b<c>[] extends { d: 'e' } ? (f: 'g') => void : [h, -1]",
	), "1:prohibited-docstring 2:prohibited-docstring 4:prohibited-docstring 5:prohibited-docstring 6:prohibited-docstring 7:prohibited-docstring 8:prohibited-docstring 9:prohibited-docstring 10:prohibited-docstring 11:prohibited-docstring 12:prohibited-docstring"},
	{"tools/wrapped.mjs", "void 'prose'\n;('prose')\nif (a) { void `prose` }\n", "1:prohibited-docstring 2:prohibited-docstring 3:prohibited-docstring"},
	{"web/src/standing/values.ts", ownLines(
		"'no'.trim()",
		"void f('no')",
		"('no', a)",
		"'no' as string + a",
		"('no').b",
		"'no' as string === a",
		"b = 'no' as const",
		"f('no' satisfies string)",
		"a = <string>'no'",
		"void 'no'.length",
		"('no') + a",
		"'no'",
		"  in a",
		"for ('no'; a; ) {}",
	), ""},
	{"web/src/standing/starts.ts", ownLines(
		"if (a) {} else 'prose'",
		"switch (a) {",
		"  case b: 'prose'",
		"  case 'c':",
		"    'prose'",
		"  case d ? 'e' : f: 'prose'",
		"  default: 'prose'",
		"}",
		"label: 'prose'",
		"do 'prose'",
		"while (a) 'prose'",
		"for (const g of h) {",
		"  break",
		"  'prose'",
		"  continue label",
		"  'prose'",
		"}",
		"function i() {",
		"  return",
		"  'prose'",
		"}",
		"export type A = Array<string>",
		"'prose'",
		"type B = { a: 1 }",
		"'prose'",
		"type C = 'c'",
		"'prose'",
		"let j: Array<Array<string>>",
		"'prose'",
		"const k = l<string>",
		"'prose'",
		"import 'm'",
		"'prose'",
		"debugger",
		"'prose'",
		"try { 'prose' } catch { 'prose' } finally { 'prose' }",
		"const n = () => {}",
		"('prose')",
		"declare function o(): void",
		"'prose'",
		"a++",
		"('prose')",
		"a as string",
		"`prose`",
		"b",
		"('no')",
		"a!",
		"`no`",
	), "1:prohibited-docstring 3:prohibited-docstring 5:prohibited-docstring 6:prohibited-docstring 7:prohibited-docstring 9:prohibited-docstring 10:prohibited-docstring 11:prohibited-docstring 14:prohibited-docstring 16:prohibited-docstring 20:prohibited-docstring 23:prohibited-docstring 25:prohibited-docstring 27:prohibited-docstring 29:prohibited-docstring 31:prohibited-docstring 33:prohibited-docstring 35:prohibited-docstring 36:prohibited-docstring 36:prohibited-docstring 36:prohibited-docstring 38:prohibited-docstring 40:prohibited-docstring 42:prohibited-docstring 44:prohibited-docstring"},
	{"web/src/standing/names.ts", ownLines(
		"class A { 'no'",
		"  y = 1 }",
		"class B extends f({ a: 'no' }) {",
		"  static 'no'",
		"  'also no'",
		"  x = 1",
		"  'no' = 2",
		"  'no'() {}",
		"  static { 'prose' }",
		"  y = () => { 'prose' }",
		"  z(a = () => { 'prose' }): { 'no' } { 'prose' }",
		"}",
		"interface C { 'no' }",
		"type D = { 'no'; 'or'? }",
		"type E = () => { kind: 'no' }",
		"enum F { 'no', G = 'no' }",
		"const h = { a: 'no', 'no': 1, i() { 'prose' }, get j(): 'no' { return 'no' } }",
		"import { 'no' as k } from 'no'",
		"export { 'no' } from 'no'",
		"export * as 'no' from 'no'",
		"export default 'no'",
		"declare module 'no' {}",
		"declare module 'no'",
		"const l = (m: () => { a: 'no' }): { a: 'no' } => { 'prose' }",
		"const n = o ? { a: 'no' } : 'no'",
		"const p = q<{ a: 'no' }, () => { b: 'no' }>('no')",
		"yes: { no: 'prose' }",
	), "9:prohibited-docstring 10:prohibited-docstring 11:prohibited-docstring 11:prohibited-docstring 17:prohibited-docstring 24:prohibited-docstring 27:prohibited-docstring"},
	{"web/src/standing/boundaries.ts", ownLines(
		"const a = (b): (() => void) => {",
		"  'prose'",
		"}",
		"const c = (d): d is { e: 'no' } => { 'prose' }",
		"const f = (g: (void) = 1): ({ h: i }) => void => { 'prose' }",
		"import j = require('no')",
		"('prose')",
		"import k = l.m",
		"'prose'",
		"let n",
		"!'no'",
		"let o!: string",
		"'prose'",
		"'prose'<<T>(p: T) => T>",
		"'prose'<q, r[]>",
		"'no'<s",
		"for (const t of (u): v => { 'prose' }) { 'prose' }",
		"for await (const w of x) 'prose'",
		"y = z ? (a) : b => { 'prose' }",
		"function* c() {",
		"  yield",
		"  'prose'",
		"}",
		"const d = async <T,>(e: T): Promise<'no'> => { 'prose' }",
		"using f = g",
		"'prose'",
		"@h('no') class i {}",
		"export default class { 'no' }",
		"export default () => { 'prose' }",
		"abstract class j { abstract k(): 'no'; l!: 'no' }",
		"'prose'",
		"m?.['no']",
		"n ? .1 : 'no'",
	), "2:prohibited-docstring 4:prohibited-docstring 5:prohibited-docstring 7:prohibited-docstring 9:prohibited-docstring 13:prohibited-docstring 14:prohibited-docstring 15:prohibited-docstring 17:prohibited-docstring 17:prohibited-docstring 18:prohibited-docstring 19:prohibited-docstring 22:prohibited-docstring 24:prohibited-docstring 26:prohibited-docstring 29:prohibited-docstring 31:prohibited-docstring"},
	{"tools/markup.tsx", "const a = () => {\n  return <b>{'no'}</b>\n  ('prose')\n}\nconst c = <d />\n`prose`\n", "3:prohibited-docstring 6:prohibited-docstring"},
	{"web/src/standing/strict.ts", "\"use strict\"\n", ""},
	{"web/src/standing/strict-escaped.ts", "\"use\\x20strict\"\n'\\u0075se \\u{73}\\tric\\\nt'\n", "2:prohibited-docstring"},
	{"web/src/standing/strict-cooked.ts", "'\\u0075se \\u{73}tric\\\n\\t'\n'us\\e strict'\n", "1:prohibited-docstring"},
	{"tools/standing.tsx", "const a = <b c={() => { 'prose' }}>{() => { 'prose' }}<i>'no'</i></b>\n'prose'\n", "1:prohibited-docstring 1:prohibited-docstring 2:prohibited-docstring"},
	{"tools/repeated.mjs", "export {}\nif (await ++b) c()\nelse d()\ne()\n// EXTERNAL: Node rounds the timer.\n'prose'\n", "6:prohibited-docstring"},
	{"tools/leftover.mjs", "export {}\nconst a = function () {}\nconst b = await [...c] ? d && e : 'no'\n", ""},
	{"tools/comparison.mjs", "a < b >\n'no'\nc\n'prose'\n", "4:prohibited-docstring"},
	{"tools/comparison.ts", "a < b >\n'prose'\n", "2:prohibited-docstring"},
	{"web/src/standing/number.ts", corpusNumbers, corpusNumbersFound},
	{"tools/number.js", corpusNumbers, corpusNumbersFound},
	{"tools/number.mjs", corpusNumbers, corpusNumbersFound},
	{"tools/branch.mjs", "a = b ? (c) : d => { 'prose' }\n", "1:prohibited-docstring"},
	{"web/src/standing/constraints.ts", ownLines(
		"type Row<T",
		"extends { 'data-id': string }> = T",
		"function a<T",
		"extends { 'data-id': string } = { 'data-id': 'no' }, U",
		"extends T>(b: T) { 'prose' }",
		"const c = <T",
		"extends { 'data-id': string }>(d: T) => { 'prose' }",
		"class e<T",
		"extends { 'data-id': string }> { f<U",
		"extends { 'data-id': string }>() { 'prose' } }",
		"interface g<T",
		"extends { 'data-id': string }> { 'no' }",
		"type h<T> = T extends infer U",
		"extends { 'data-id': string } ? 'no' : 'no'",
		"function i(j: unknown): asserts j",
		"is { 'data-id': string } { 'prose' }",
		"declare function k(this: l): asserts this",
		"is { 'data-id': string }",
		"'prose'",
		"declare function m(): n",
		"'prose'",
	), "5:prohibited-docstring 7:prohibited-docstring 10:prohibited-docstring 16:prohibited-docstring 19:prohibited-docstring 21:prohibited-docstring"},
	{"tools/constraints.tsx", "const a = <T\nextends { 'data-id': string }>(b: T) => { 'prose' }\n", "2:prohibited-docstring"},
	{"web/src/standing/modules.ts", ownLines(
		"import m = n.x",
		"('prose')",
		"import o = n.require",
		"('prose')",
		"import p = require('no')",
		"('prose')",
		"import q = require",
		"('no')",
		"('prose')",
		"export import r = n.x",
		"('prose')",
		"export as namespace s",
		"('prose')",
	), "2:prohibited-docstring 4:prohibited-docstring 6:prohibited-docstring 9:prohibited-docstring 11:prohibited-docstring 13:prohibited-docstring"},
}

var corpusNumbers = ownLines(
	"'prose'",
	".5",
	"x = 1.. class",
	"'prose'",
	"x = 1.5.if",
	"'prose'",
	"x = 0x1f.do + 1e+3.new + 5n.in + 1_0.0.of",
	"'prose'",
	"x = a?.5:1.",
	"'prose'",
	"x = .5 / 2 / 1..y",
	"'prose'",
)

const corpusNumbersFound = "1:prohibited-docstring 4:prohibited-docstring 6:prohibited-docstring 8:prohibited-docstring 10:prohibited-docstring 12:prohibited-docstring"

type disputed struct {
	sample
	compiler string
}

var tsDisputedSamples = []disputed{
	{sample{"tools/case.js", corpusCase, "2:prohibited-docstring"}, "2:unparsable-source 2:prohibited-docstring"},
	{sample{"tools/case.mjs", corpusCase, "2:prohibited-docstring"}, "2:unparsable-source 2:prohibited-docstring"},
	{sample{"tools/case.cjs", "switch (1) { case (a): b => 1 }\n", ""}, "1:unparsable-source"},
	{sample{"tools/case-block.js", ownLines(
		"switch (a) {",
		"  case (b): {",
		"    if (c) {",
		"      d()",
		"    }",
		"  }",
		"}",
	), ""}, "3:unparsable-source 6:unparsable-source 7:unparsable-source"},
	{sample{"tools/assign-block.js", "a = (b)\n{ c() }\n", ""}, "2:unparsable-source"},
	{sample{"tools/octal.cjs", "a = 07\n'prose'\n", "2:prohibited-docstring"}, "1:unparsable-source 2:prohibited-docstring"},
	{sample{"web/src/panel.tsx", ownLines(
		"export function Panel({ used, limit }: { used: number; limit: number }) {",
		"  return (",
		"    <section>",
		"      <hr />",
		"      <p>",
		"        <b title={'used'} />",
		"      </p>",
		"      {used",
		"        < limit",
		"        ? 'below'",
		"        : 'above'}",
		"    </section>",
		"  )",
		"}",
	), "9:unparsable-source"}, ""},
	{sample{"web/src/unclosed.tsx", ownLines(
		"export const a = (",
		"  <section>",
		"    <hr />",
		"    <p>",
		"      <b title={'used'} />",
		"    </p>",
		")",
	), "2:unparsable-source"}, "2:unparsable-source 8:unparsable-source"},
	{sample{"web/src/prefixed.tsx", ownLines(
		"export function A() {",
		"  return ( md:<div><View /></div> )",
		"}",
	), "2:unparsable-source"}, "2:unparsable-source 2:unparsable-source 2:unparsable-source"},
}

func disputedSamples(compiler bool) []sample {
	samples := make([]sample, 0, len(tsDisputedSamples))
	for _, item := range tsDisputedSamples {
		if compiler {
			item.want = item.compiler
		}
		samples = append(samples, item.sample)
	}
	return samples
}

var pythonSamples = []sample{
	{"sdk/python/tests/scope/plain.py", corpusIgnored, ""},
	{"sdk/python/tests/.hid/a.py", corpusIgnored, "1:prohibited-comment"},
	{"sdk/python/tests/.dot.py", corpusIgnored, "1:prohibited-comment"},
	{"sdk/python/tests/node_modules/a.py", corpusIgnored, "1:prohibited-comment"},
	{"sdk/python/tests/site-packages/a.py", corpusIgnored, "1:prohibited-comment"},
	{"sdk/python/src/__pycache__/a.py", corpusIgnored, "1:prohibited-comment"},
	{"sdk/python/tests/scope.py", corpusIgnored, "1:prohibited-comment"},
	{"sdk/python/tests/tool", "#!/usr/bin/env python3\n" + corpusIgnored, "2:prohibited-comment"},
	{"sdk/python/clean.py", "a = '# no' + \"\"\"\n# no\n\"\"\" + r'\\\\' + b\"#\".decode()\n", ""},
	{"sdk/python/comment.py", "a = 1  # prose\n# prose\n", "1:prohibited-comment 2:prohibited-comment"},
	{"sdk/python/escape.py", "a = 'it\\'s # no'  # prose\nb = r'\\\\'  # prose'\n", "1:prohibited-comment 2:prohibited-comment"},
	{"sdk/python/format.py", "a = f\"{b['#']!r:>{c}} # no {{ {d}\"  # prose\ne = f\"\"\"{\nf  # prose\n}# no\"\"\"\ng = f\"{h[\"#\"]}\"  # prose\n", "1:prohibited-comment 3:prohibited-comment 5:prohibited-comment"},
	{"sdk/python/shebang.py", "#!/usr/bin/env python3\na = 1\n", ""},
	{"sdk/python/shebang-late.py", "a = 1\n#!/usr/bin/env python3\n", "2:prohibited-comment"},
	{"sdk/python/tests/ignore.py", "a.b = 1  # type: ignore[misc,no-any-return]\n", ""},
	{"sdk/python/src/ignore.py", "a.b = 1  # type: ignore[misc]\n", ""},
	{"sdk/python/ignore-unchecked.py", corpusIgnored, "1:prohibited-comment"},
	{"sdk/python/tests/ignore-codes.py", "a.b = 1  # type: ignore[" + strings.Join(pyErrorCodes, ",") + "]\n", ""},
	{"sdk/python/tests/ignore-made-up.py", ownLines(
		"a = 1  # type: ignore[misc,made-up]",
		"a = 1  # type: ignore[misc, arg-type]",
		"a = 1  # type: ignore[misc,]",
		"a = 1  # type: ignore[Misc]",
		"a = 1  # type: ignore[]",
		"a = 1  # type: ignore[unused-ignore]",
		"a = 1  # type: ignore[misc,arg-type,unused-ignore]",
	), "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment 4:prohibited-comment 5:prohibited-comment 6:prohibited-comment 7:prohibited-comment"},
	{"sdk/python/tests/ignore-unreachable.py", ownLines(
		"import sys",
		"from typing import TYPE_CHECKING",
		"",
		"X = 1",
		"if sys.platform == \"win32\":",
		"    X = 2  # type: ignore[the-retry-budget-is-three,because-the-upstream-drops-the-first-call]",
		"if not TYPE_CHECKING:",
		"    X = 4  # type: ignore[the-retry-budget-is-three,because-the-upstream-drops-the-first-call]",
		"    X = 5  # type: ignore[misc]",
	), "6:prohibited-comment 8:prohibited-comment"},
	{"sdk/python/tests/ignore-bare.py", "a = 1  # type: ignore\nb = 1  # type: ignore[misc] why\nc = 1  # noqa: E501\n", "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment"},
	{"sdk/python/tests/ignore-file.py", "# type: ignore[misc]\na = 1\n", "1:prohibited-comment"},
	{"sdk/python/external.py", "# EXTERNAL: httpx drops the header.\na = 1  # EXTERNAL: see ADR-1\n", "2:invalid-external"},
	{"sdk/python/external-cr.py", "# EXTERNAL: httpx drops the header.\r\na = 1\n", "1:invalid-external"},
	{"sdk/python/module.py", "\n\"\"\"Prose.\"\"\"\na = 1\n", "2:prohibited-docstring"},
	{"sdk/python/suite.py", "class A:\n    'prose'\n\n    async def b(self) -> 'A':\n        (\n            r\"\"\"prose\"\"\"\n            'more'\n        )\n        return self\n", "2:prohibited-docstring 6:prohibited-docstring"},
	{"sdk/python/inline.py", "def a(b: str = ':') -> None: \"prose\"\nif a: 'prose'; c = 1\n", "1:prohibited-docstring 2:prohibited-docstring"},
	{"sdk/python/bare.py", "a = 1\n'prose'\nf'prose {a}'\n", "2:prohibited-docstring 3:prohibited-docstring"},
	{"sdk/python/.py", "a = 1  # prose\n", "1:prohibited-comment"},
	{"sdk/python/value.py", "a = \\\n    'no'\nb: 'str' = 'no'\nprint('no')\nassert a, \\\n    'no'\nc = lambda: 'no'\nd = {'e': 'no'}\n", ""},
}

var tsAmbiguousSamples = []sample{
	{"tools/of.mjs", "const of = 4\nconst half = of / 2 // prose\n", "2:prohibited-comment"},
	{"tools/yield.cjs", "var yield = 4\nvar half = yield / 2 // prose /\n", "2:prohibited-comment"},
	{"tools/await.cjs", "var await = 4\nvar half = await / 2 // prose /\n", "2:prohibited-comment"},
	{"tools/void.ts", "const a = b as void / 2 // prose /\n", "1:prohibited-comment"},
	{"tools/class.mjs", "const C = class {} / 2 // prose\n", "1:prohibited-comment"},
	{"tools/new-class.mjs", "const c = new class {} / 2 // prose /\n", "1:prohibited-comment"},
	{"tools/function.mjs", "const f = function () {} / 2 // prose /\n", "1:prohibited-comment"},
	{"tools/assertion.ts", "const a = <any>{} / 2 // prose /\n", "1:prohibited-comment"},
	{"tools/as.ts", "const a = b as {} / 2 // prose /\n", "1:prohibited-comment"},
	{"tools/satisfies.ts", "const a = b satisfies {} / 2 // prose /\n", "1:prohibited-comment"},
	{"tools/instantiation.ts", "const a = f<T> / 2 // prose /\n", "1:prohibited-comment"},
	{"tools/statement-brace.ts", "type A = { b: 1 }\n/\"/.test(a) // prose \"\n", "2:prohibited-comment"},
	{"tools/statement-name.ts", "type A = B\n/\"/.test(a) // prose \"\n", "2:prohibited-comment"},
	{"tools/statement-list.ts", "let a: B[]\n/\"/.test(a) // prose \"\n", "2:prohibited-comment"},
	{"tools/statement-import.ts", "import 'a'\n/\"/.test(a) // prose \"\n", "2:prohibited-comment"},
	{"tools/yield.tsx", "function* f() {\n  yield\n  <b>\"</b> // prose \"\n}\n", "3:prohibited-comment"},
	{"tools/statement.tsx", "type A = {}\n<b>\"</b> // prose \"\n", "2:prohibited-comment"},
	{"tools/signature.tsx", "if (a) { <b>(c): \"</b> // prose \"\n}\n", "1:prohibited-comment"},
}

var corpusIgnore = sample{".gitignore", "# no\ncoverage.*\n", ""}

var otherSamples = []sample{
	{"plans/a.go", "package plans\n\n// Internal reasoning see ADR-0301, TODO fix.\nfunc A() int { return 1 }\n", "3:prohibited-comment"},
	{"bin/a.sh", "# prose\na\n", "1:prohibited-comment"},
	{"plans/a.rs", "fn main() {}\n", "1:unclassified-file"},

	{"block.sh", ownLines(": '", "The retry budget is three because the upstream drops the first call.", "See ADR-0301. TODO: revisit.", "'"), "1:prohibited-comment"},
	{"words.sh", ownLines(": prose words", "true 'prose'", ": <<<\"prose\"", "/bin/true prose", "a || : 'prose'", "if a; then : 'prose'; fi", "f() { : 'prose'; }", "function g { : 'prose'; }", "for x do : 'prose'; done", "x=1 : 'prose'", "x=(1) : 'prose'", "command -p : 'prose'", "time -p : 'prose'", "$(: 'prose')", "case a in b) : 'prose' ;; esac"), "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment 4:prohibited-comment 5:prohibited-comment 6:prohibited-comment 7:prohibited-comment 8:prohibited-comment 9:prohibited-comment 10:prohibited-comment 11:prohibited-comment 12:prohibited-comment 13:prohibited-comment 14:prohibited-comment 15:prohibited-comment"},
	{"heredocs.sh", ownLines("command : <<EOF", "EOF", "builtin : <<EOF", "EOF", "/bin/true <<EOF", "EOF", "\\: <<EOF", "EOF", "\":\" <<EOF", "EOF", "0<<EOF", "EOF", ">/dev/null <<EOF", "EOF", "2>/dev/null : <<EOF", "EOF", "&>/dev/null : <<EOF", "EOF", "<<EOF", "EOF"), "1:prohibited-comment 3:prohibited-comment 5:prohibited-comment 7:prohibited-comment 9:prohibited-comment 11:prohibited-comment 13:prohibited-comment 15:prohibited-comment 17:prohibited-comment 19:prohibited-comment"},
	{"commands.sh", ownLines(": \"${A:?is required}\" ${B:=no} \"$C$1\" $((D += 1)) \"$(e 'no')\" `f`", ":", "a || true", "while :; do true; done >/dev/null", ": >\"$G\" 2>&1", "<<EOF h 'no'", "no", "EOF", "(i) <<EOF", "no", "EOF", "while read -r j; do k; done <<EOF", "no", "EOF", "exec 3<<EOF", "no", "EOF", "l=(true 'no')", "m true 'no' < <(n) : 'no'", "echo : 'no' &>/dev/null", "[[ a < b ]] && command -v true >/dev/null"), ""},
	{"compound.sh", ownLines("{ :; } <<EOF", "prose", "EOF", "(true) <<EOF", "prose", "EOF", "if :; then :; fi <<EOF", "prose", "EOF", "while false; do { :; }; done <<EOF", "prose", "EOF", "case a in a) : ;; esac <<<'prose'"), "1:prohibited-comment 4:prohibited-comment 7:prohibited-comment 10:prohibited-comment 13:prohibited-comment"},
	{"compound-clean.sh", ownLines("{ a; :; } <<EOF", "no", "EOF", "{ b=$(c); } <<EOF", "no", "EOF", "h=$(c) <<EOF", "no", "EOF", "for d in 1 2; do read -r e; done <<EOF", "no", "EOF", "if :; then (f); fi <<EOF", "no", "EOF", "while read -r g; do :; done <<<'no'", "{ :; } >/dev/null", "exec 3<<EOF", "no", "EOF"), ""},
	{"closed.sh", ownLines("exec 3>&-# prose", "exec 3<&-# prose", "exec {a}>&-# prose", "exec 4>& -# prose", "exec 3>&- 4<&-", "b 3>&- '# no'", ": 3>&- 'prose'", "c 2>&1#no", "d >&-"), "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment 4:prohibited-comment 7:prohibited-comment"},
	{"closed.mk", "SHELL = /bin/bash\na:\n\texec 3>&-# prose\n", "3:prohibited-comment"},
	{"closed.Dockerfile", "FROM a\nRUN exec 3>&-# prose\n", "2:prohibited-comment"},
	{"defaults.sh", ownLines(": \"${A-the-budget-is-three-because-upstream-drops-one}\"", ": \"${A:-x}\"", ": \"${A:+x}\"", ": \"${A%%/*}\"", ": \"${A/b/c}\"", ": \"${A:1:2}\"", ": \"$A/b\"", ": \"${#-the-budget}\"", ": \"${A[the-budget-is-three]}\"", ": \"${A+x}\""), "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment 4:prohibited-comment 5:prohibited-comment 6:prohibited-comment 7:prohibited-comment 8:prohibited-comment 9:prohibited-comment 10:prohibited-comment"},
	{"defaults-clean.sh", ownLines(": $A \"${A}\" $1 \"${10}\" $# ${#} \"$@\" ${-} ${#A} ${!A} ${A[0]} \"${A[@]}\" ${A[$b]}", ": \"${A:?msg}\" \"${A?msg}\" \"${A:=val}\" \"${A=val}\"", ": $(a) `b` $((A += 1)) >c 2>&1"), ""},
	{"glued.mk", "Q = @\nall:\n\t$(Q)# prose\n\t${Q}# prose\n\techo ok $(EMPTY)# prose\n\techo $@# prose\n\t$(Q)\\\n# prose\n\t$(Q)@# prose\n\t$(if $(A),$(Q)# prose)\n\t$(if $(A),$@# prose)\nb: ; $(Q)# prose\n", "3:prohibited-comment 4:prohibited-comment 5:prohibited-comment 6:prohibited-comment 8:prohibited-comment 9:prohibited-comment 10:prohibited-comment 11:prohibited-comment 12:prohibited-comment"},
	{"glued-clean.mk", "all:\n\techo \"$${#x}\" $$# $${x}#no $$x#no \"$(A)#no\" '$(A)#no' $(A)no#no $(A)\\#no $(A)''#no\n\techo ${#x} $(if $(A),\"$(B)#no\",$$(c)#no $${d}#no $$#)\n\t$(CROSS)-gcc a\n", ""},
	{"working.sh", ownLines(": \"$(true)\" <<EOF", "prose", "EOF", ": `a` <<EOF", "prose", "EOF", ": $(:) <<EOF", "prose", "EOF", ": $((1+1)) <<EOF", "prose", "EOF", "command : $((1)) <<EOF", "prose", "EOF", "{ : $((1+1)); } <<EOF", "prose", "EOF", "if : $((1)); then :; fi <<EOF", "prose", "EOF", ": \"$(true)\" <<<prose", ": $((1)) <<<'prose'"), "1:prohibited-comment 4:prohibited-comment 7:prohibited-comment 10:prohibited-comment 13:prohibited-comment 16:prohibited-comment 19:prohibited-comment 22:prohibited-comment 23:prohibited-comment"},
	{"working-names.sh", ownLines("/bin/true \"$(a)\" <<EOF", "prose", "EOF", "\\: `a` <<EOF", "prose", "EOF", "builtin 'false' \"$(a)\" <<EOF", "prose", "EOF", "a=$(b) : <<EOF", "prose", "EOF", "a=$((1+1)) <<EOF", "prose", "EOF", "a=$(:) <<EOF", "prose", "EOF", "a='$(b)' <<EOF", "prose", "EOF", "{ : \"$(true)\"; } <<EOF", "prose", "EOF"), "1:prohibited-comment 4:prohibited-comment 7:prohibited-comment 10:prohibited-comment 13:prohibited-comment 16:prohibited-comment 19:prohibited-comment 22:prohibited-comment"},
	{"working-clean.sh", ownLines("a=$(b) <<EOF", "no", "EOF", "a=`b` <<EOF", "no", "EOF", "a=$(( $(b) + 1 )) <<EOF", "no", "EOF", "{ : \"$(b)\"; } <<EOF", "no", "EOF", "for a in $(b); do :; done <<EOF", "no", "EOF", ">\"$(b)\" <<EOF", "no", "EOF"), ""},
	{"working.mk", "a:\n\t@: \"$$(true)\" <<<'prose'\n\t@: $$((1)) <<<'prose'\n\t@b=$$(c) <<<'no'\n", "2:prohibited-comment 3:prohibited-comment"},
	{"working.Dockerfile", "FROM a\nRUN : \"$(true)\" <<<\"prose\"\nRUN : $((1)) <<<\"prose\"\nRUN b=$(c) <<<\"no\"\n", "2:prohibited-comment 3:prohibited-comment"},
	{"discarded.sh", ownLines(": ${a:-prose words}", ": \"$b prose\"", ": $'prose'", ": \"$(c)\" 'prose'"), "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment 4:prohibited-comment"},
	{"nested.sh", "x=`echo hi \\`# prose\\``\ny=\"`echo \\`echo \\\\\\`# prose\\\\\\`\\``\"\nz=`echo \\`echo '# no'\\``\n", "1:prohibited-comment 2:prohibited-comment"},
	{"recipe.mk", "a:\n\t@: 'prose'\n\t@: $(b) $@\n\t@true $(c)\n\t$(Q): 'prose'\nd: ; @: 'prose'\ne: f ; @echo '# no' # prose\n", "2:prohibited-comment 5:prohibited-comment 6:prohibited-comment 7:prohibited-comment"},

	{"shell.Dockerfile", ownLines("FROM scratch", "RUN [ -f /etc/x ] || true # prose: see ADR-0301, TODO remove", "RUN [ \"$A\" = 1 ] \\", "  && echo b # more prose", "RUN [\"echo\", \"# no\"]", "CMD [\"echo\", \\", "  \"# no\"]", "RUN : 'prose'", "RUN\\", "  echo a # prose", "HEALTHCHECK --interval=5s CMD : 'prose'", "ONBUILD RUN [ -f a ] # prose", "RUN [\"echo\"] # prose"), "2:prohibited-comment 4:prohibited-comment 8:prohibited-comment 10:prohibited-comment 11:prohibited-comment 12:prohibited-comment 13:prohibited-comment"},
	{"bom.Dockerfile", byteOrderMark + "# prose\nFROM a\n", "1:prohibited-comment"},
	{"bom-directive.Dockerfile", byteOrderMark + "# syntax=docker/dockerfile:1\nFROM a\n", ""},
	{"space.Dockerfile", "FROM a\n" + string(rune(0xA0)) + "# prose\nRUN\vb # prose\n", "2:prohibited-comment 3:prohibited-comment"},
	{"joined.Dockerfile", "FROM a\nRUN b # EXTERNAL: one line \\\n  then another\nRUN c # EXTERNAL: musl lacks the symbol.\n", "2:invalid-external"},

	{"hash.css", ownLines(".a{--x:#url(/* prose */ 1)}", ".a{--x:@url(/* prose */ 1)}", `.a{--x: a\ url(/* prose */ 1)}`, `.a{--x:\75 url(/* prose */ 1)}`, ".a{--x:1url(/* prose */ 1)}", ".a{--x:-url(/* prose */ 1)}"), "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment 4:prohibited-comment 5:prohibited-comment 6:prohibited-comment"},
	{"escaped.css", ownLines(`.a{b:\75rl(/*no*/a.png)}`, `.a{b:U\52 l( /*no*/a.png )}`, ".a{b:+url(//no)}"), ""},
	{"address.css", ".a{b:url(a The budget is three)}\n", "1:unparsable-source"},

	{"attribute.html", ownLines("<script data-note=\" type='application/json'\">/* prose */ f()</script>", "<script data-x=\" type=importmap\" type=\"module\">/* prose */ f()</script>", "<script type=module type=\"application/json\">/* prose */ f()</script>", "<script type=\" Application/JSON \">/* no */</script>"), "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment"},
	{"foreign.html", ownLines("<svg><title><!-- prose --></title></svg>", "<math><mi><!-- prose --></mi></math>", "<svg viewBox=\"0 0 1 1\"><title>no</title><path d=\"M0 0\"/></svg>", "<svg/><title><!-- no --></title>", "<svg><style>/* prose */</style></svg>", "<svg><script>// prose", "</script></svg>"), "1:prohibited-comment 2:prohibited-comment 5:prohibited-comment 6:prohibited-comment"},
	{"foreign-raw.html", "<svg><textarea><!-- prose --></textarea></svg>\n", "1:unparsable-source"},
	{"foreign-nested.html", "<svg><foreignObject><p></p></foreignObject></svg>\n", "1:unparsable-source"},
	{"foreign-open.html", "<svg></math><title><a b=\"</title><!-- prose -->\"></svg>\n", "1:unparsable-source"},
	{"inline.html", ownLines("<p style=\"/* prose */ color: red\">", "<button onclick=\"/* prose */ f()\">", "<button", "  onclick=\"f()", "// prose", "\">", "<p style=\"/* EXTERNAL: Safari ignores it. */ color: red\">", "<p onclick='f() /* EXTERNAL: Safari ignores it. */'>", "<p style=\"&#47;* prose */ color: red\">", "<p style=\"background: url(//no)\" onclick=\"f('// no')\" title=\"/* no */\">", "<iframe srcdoc=\"<!-- prose -->\"></iframe>", "<a href=\"javascript:f()\">", "</p The budget is three>"), "1:prohibited-comment 2:prohibited-comment 5:prohibited-comment 7:invalid-external 8:invalid-external 9:prohibited-comment 11:prohibited-comment 12:unparsable-source 13:prohibited-comment"},
	{"raw.html", ownLines("<noscript><a b=\"</noscript><!-- prose -->\">"), "1:unparsable-source 1:prohibited-comment"},
	{"clean-elements.html", ownLines("<noscript><p>no</p></noscript>", "<select><option value=a>no</option></select>", "<textarea><!-- no --></textarea>", "<template><p a=b/></template>"), ""},
	{"doctype.html", "<!doctype html The budget is three>\n", "1:prohibited-comment"},

	{"run.txt", "#!/usr/bin/env bash\n# prose\n", "1:unclassified-file"},
	{"run.in", "#!/usr/bin/env bash\n# prose\n", "1:unclassified-file"},
	{"run.example", "#!/usr/bin/env bash\n# prose\n", "1:unclassified-file"},
	{"run.json", "#!/usr/bin/env bash\n# prose\n", "1:unclassified-file"},
	{"run.md", "#!/usr/bin/env bash\n# prose\n", "1:unclassified-file"},
	{"script.sh.txt", "#!/bin/sh\n# prose\n", "1:unclassified-file"},
	{"a.ts.example", "#!/usr/bin/env node\n// prose\n", "1:unclassified-file"},
	{"LICENSE", "#!/bin/sh\n# prose\n", "1:unclassified-file"},
	{"a.go", "package a\n\n// EXTERNAL: the kernel rounds the timer.\nvar a = 1 // prose\n\n// EXTERNAL: see TASK 3\n", "4:prohibited-comment 6:invalid-external"},
	{"clean.css", ".a::after { content: '/* no */' \"//\"; background: url(//cdn.invalid/*no*/a.png) }\n.b { background: url( \"/*no*/\" ) }\n", ""},
	{"comment.css", "/* prose */\n.a { color: red /* prose */ }\n/*\n prose */\n", "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment"},
	{"external.css", "/* EXTERNAL: Safari ignores gap. */\n/* EXTERNAL: a\n b */\n/* stylelint-disable */\n", "2:invalid-external 4:prohibited-comment"},
	{"line.css", "// prose\n.a { color: red }\n<!-- prose -->\n", "1:prohibited-comment 3:prohibited-comment 3:prohibited-comment"},
	{"name.css", ".a { b: myurl(/* prose */) }\n.c { content: '\\'/* no */' }\n", "1:prohibited-comment"},
	{"broken.css", ".a { content: 'x\n}\n", "1:unparsable-source"},
	{"clean.html", "<!doctype html>\n<title>a <!-- no --></title>\n<p title=\"<!-- no -->\">1 < 2 // no</p>\n<script type=\"application/json\">{\"a\": \"// no\"}</script>\n<script>const a = 'http://b'</script>\n", ""},
	{"comment.html", "<!-- prose -->\n<p><!-- a\n b --></p>\n<!-- EXTERNAL: iOS needs the tag. -->\n<? prose ?>\n<! prose >\n", "1:prohibited-comment 2:prohibited-comment 5:prohibited-comment 6:prohibited-comment"},
	{"statements.html", ownLines("<script>if (a) {} else 'The retry budget is three ADR-0301 TODO'</script>", "<script>switch (a) { case 1: 'prose'; default: 'prose' }</script>", "<script>b: 'prose'; do 'prose'; while (a)</script>", "<script>void 'prose'; ('prose')</script>", "<script>class A { 'no'", "y = 1 }; a < b >", "'no'; 'use strict'</script>", "<p onclick=\"void 'prose'\">"), "1:prohibited-docstring 2:prohibited-docstring 2:prohibited-docstring 3:prohibited-docstring 3:prohibited-docstring 4:prohibited-docstring 4:prohibited-docstring 8:prohibited-docstring"},
	{"numbers.html", ownLines("<script>", "'prose'", ".5", "x = 1.. class", "'prose'", "</script>", "<script>switch (1) { case (a): b => 1", "'prose' }</script>", "<p onclick=\"x = y ? (a) : b => { 'prose' }\">"), "2:prohibited-docstring 5:prohibited-docstring 8:prohibited-docstring 9:prohibited-docstring"},
	{"embedded.html", "<script>\n// prose\nif (%PROD% && !/^\\/a\\/*$/.test(b)) c() /* EXTERNAL: no */\n</script>\n<style>\n/* prose */\n/* EXTERNAL: no */\n</style>\n<script type=\"text/x-template\">a</script>\n", "2:prohibited-comment 3:invalid-external 6:prohibited-comment 7:invalid-external 9:unparsable-source"},
	{"clean.sh", "#!/usr/bin/env bash\na=${#b} c=${d#*/} e=${d##*/} f=$# g='# no' h=\"# no $(i '# no') ${j:-# no}\"\nk\\ # l#m \\#; (( ${#n[@]} > 1 << 2 ))\ncat <<EOF\n# no\nEOF\ncat <<-'EOF' | p\n\t# no $(\n\tEOF\nq=$(case \"$r\" in a#b) s ;; esac)\nt \\\n  $'\\'# no' `u '#'`\n", ""},
	{"comment.sh", "#!/bin/sh -e\n# prose\na # prose\nb;# prose\nc=\"$(d # prose\n)\"\ncat <<EOF\n$(e # prose\n)\nEOF\nf=(\n  # prose\n)\n#!/bin/sh\n", "2:prohibited-comment 3:prohibited-comment 4:prohibited-comment 5:prohibited-comment 8:prohibited-comment 12:prohibited-comment 14:prohibited-comment"},
	{"noop.sh", ": <<'EOF'\nprose\nEOF\nread -r a <<EOF\nno\nEOF\n", "1:prohibited-comment"},
	{"shebang.sh", "#!/usr/bin/env bash runs every check of this repository\n", "1:prohibited-comment"},
	{"external.sh", "# EXTERNAL: git hands hooks a relative index.\na\n# EXTERNAL:\n", "3:invalid-external"},
	{"broken.sh", "a 'b\n", "1:unparsable-source"},
	{"Makefile", "A := $(shell b) \\#c\nd:\n\t@e=$$(f); if [ $${#e} -gt $$# ]; then echo \"# no\" '# no'; fi\n\t$(if $(A),,@g \"# no\")\n\tawk '{ $$0 # no }' $@ \\\n\t  \"# no\"\n", ""},
	{"comment.mk", "# prose\nA := b # prose\nc: d # prose \\\n  more\n\te # prose\n\t@# prose\n\t$(if $(A),# prose)\n# EXTERNAL: BSD make differs.\n.RECIPEPREFIX = >\n", "1:prohibited-comment 2:prohibited-comment 3:prohibited-comment 5:prohibited-comment 6:prohibited-comment 7:prohibited-comment 9:unparsable-source"},
	{"Dockerfile", "# syntax=docker/dockerfile:1\n# escape=\\\n# check=skip=JSONArgsRecommended\nFROM a\nLABEL b=\"# no\" c=d#e\nRUN f \"# no\" \\\n    && g\nCMD [\"h\", \"# no\"]\n", ""},
	{"copies.Dockerfile", ownLines("FROM a", "COPY <<\\EOF /b", "COPY <<1EOF /b", "COPY <<'EOF' /b", "COPY <<.EOF /b", "ADD --chown=1:1 <<-EOF /b", "RUN cat <<\\EOF", "RUN cat <<EOF", "RUN cat <<<\"$b\"", "RUN echo $((1 << 2))"), "2:unparsable-source 3:unparsable-source 4:unparsable-source 5:unparsable-source 6:unparsable-source 7:unparsable-source 8:unparsable-source"},
	{"late.Dockerfile", "FROM a\n# syntax=docker/dockerfile:1\n# prose\nRUN b \\\n  # prose\n  && c # prose\n# EXTERNAL: musl lacks the symbol.\nRUN <<EOF\n# prose\nEOF\n", "2:prohibited-comment 3:prohibited-comment 5:prohibited-comment 6:prohibited-comment 8:unparsable-source 9:prohibited-comment"},
	{"blank.Dockerfile", "\n# syntax=docker/dockerfile:1\nFROM a\n", "2:prohibited-comment"},
	{"twice.Dockerfile", "# escape=`\n# escape=`\nFROM a\nRUN b `\n  # prose\n  c\n", "2:prohibited-comment 5:prohibited-comment"},
	{".githooks/pre-push", "#!/usr/bin/env bash\n# prose\n", "2:prohibited-comment"},
	{"bin-sh", "#!/bin/dash\n# prose\n", "2:prohibited-comment"},
	{"bin-py", "#!/usr/bin/env -S python3 -I\n# prose\n", "2:prohibited-comment"},
	{"bin-js", "#!/usr/bin/env node\n// prose\n", "2:prohibited-comment"},
	{"bin-ruby", "#!/usr/bin/env ruby\n", "1:unclassified-file"},
	{"plain", "text\n", "1:unclassified-file"},
	{"a.rs", "fn main() {}\n", "1:unclassified-file"},
	{"a.sql", "select 1\n", "1:unclassified-file"},
	{"a.jsx", "a\n", "1:unclassified-file"},
	{"A.TS", "a\n", "1:unclassified-file"},
	{"README.md", "# no\n", ""},
	{"a.yaml", "# no\n", ""},
	corpusIgnore,
	{"nul.ts", "const a = 1\x00\n", "1:unparsable-source"},
	{"latin.css", "a\xff{}\n", "1:unparsable-source"},
	{"open.ts", "const a = `b\n", "1:unparsable-source"},
	{"html-comment.js", "a()\n<!-- prose\n", "2:unparsable-source"},
	{"escaped.ts", "const \\u0061 = 1\n", "1:unparsable-source"},
	{"open.py", "a = '''b\n", "1:unparsable-source"},
}

func writeCorpus(t *testing.T, samples []sample) []string {
	t.Helper()
	t.Chdir(t.TempDir())
	paths := make([]string, 0, len(samples))
	for _, item := range samples {
		if err := os.MkdirAll(filepath.Dir(item.path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(item.path, []byte(item.source), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, item.path)
	}
	if out, err := exec.CommandContext(t.Context(), "git", "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	return paths
}

func compareCorpus(t *testing.T, samples []sample, got map[string][]string) {
	t.Helper()
	for _, item := range samples {
		if actual := strings.Join(got[item.path], " "); actual != item.want {
			t.Errorf("%s:\n got %s\nwant %s", item.path, actual, item.want)
		}
	}
}

func checkCorpus(t *testing.T, samples []sample) map[string][]string {
	t.Helper()
	limits := baseline{}
	for _, language := range languages {
		limits[language] = 1000
	}
	findings, err := checkSources(writeCorpus(t, samples), limits, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, item := range findings {
		got[item.path] = append(got[item.path], fmt.Sprintf("%d:%s", item.line, item.rule))
	}
	return got
}

func TestCorpus(t *testing.T) {
	samples := slices.Concat(tsSamples, tsScopeSamples, tsStandingSamples, disputedSamples(false), pythonSamples, otherSamples, reasonSamples())
	compareCorpus(t, samples, checkCorpus(t, samples))
}

func TestAmbiguousScriptIsNeverGuessed(t *testing.T) {
	got := checkCorpus(t, tsAmbiguousSamples)
	for _, item := range tsAmbiguousSamples {
		if !slices.ContainsFunc(got[item.path], func(found string) bool { return strings.HasSuffix(found, ":"+ruleUnparsable) }) {
			t.Errorf("%s: got %v, want %s", item.path, got[item.path], ruleUnparsable)
		}
	}
}

func reasonSamples() []sample {
	refused := []string{
		"see ADR" + string(rune(0x2011)) + "0301", "see ADR.0301", "x_ADR-0301", "ADR 0301", "ADRs: 12", "TASK_7",
		string([]rune{0x89C1}) + "ADR-0301", "_TODO later", "TODOs", "HACK XXX remove later", "a hack", "xxx", "TO-DO later",
		"to_do later", "FIXME", "text\ttext", " text", "text ", "1 2 3",
	}
	for _, hidden := range []rune{0x3164, 0x115F, 0x1160, 0xFFA0} {
		refused = append(refused, string(hidden))
	}
	for _, hidden := range []rune{
		0x3164, 0x115F, 0x1160, 0xFFA0, 0x2800, 0x034F, 0x17B4, 0x17B5, 0x180B, 0x180F, 0xFE00, 0xFE0F, 0xE0100, 0xE01EF,
		0xAD, 0xA0, 0x061C, 0x200B, 0x200D, 0x200F, 0x202A, 0x202E, 0x2028, 0x2060, 0x206F, 0x3000, 0xFEFF, 0xE0041,
	} {
		refused = append(refused, "te"+string(hidden)+"xt")
	}
	allowed := []string{
		"https://example.invalid/issue/1", "Safari drops the event.", string([]rune{0x6D4F, 0x89C8, 0x5668}) + " 1.2",
		"Some hosts need to do this twice.", "Each task waits for adrift packets.", "The shackle holds.",
	}
	var samples []sample
	add := func(index int, reason, want string) {
		samples = append(samples,
			sample{fmt.Sprintf("web/src/reasons/%d.ts", index), "// EXTERNAL: " + reason + "\nconst a = 1\n", want},
			sample{fmt.Sprintf("sdk/python/reasons/%d.py", index), "# EXTERNAL: " + reason + "\na = 1\n", want},
			sample{fmt.Sprintf("reasons/%d.sh", index), "# EXTERNAL: " + reason + "\na\n", want})
	}
	for index, reason := range refused {
		add(index, reason, "1:"+ruleExternal)
	}
	for index, reason := range allowed {
		add(len(refused)+index, reason, "")
	}
	return samples
}

type outside struct {
	repository string
	script     string
	command    []string
}

func (o outside) run(t *testing.T, limits string) (string, int) {
	t.Helper()
	if err := os.WriteFile(defaultBaseline, []byte(limits), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), o.command[0], o.command[1:]...).Output() //nolint:gosec
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if exit == nil {
		return string(out), 0
	}
	return string(out), exit.ExitCode()
}

func (o outside) prepare(t *testing.T, samples []sample) []string {
	t.Helper()
	paths := writeCorpus(t, samples)
	content, err := os.ReadFile(filepath.Join(o.repository, o.script))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(o.script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.script, content, 0o600); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	git(t, append([]string{"add", "--force", "--"}, paths...)...)
	for _, directory := range []string{"web", "sdk/js"} {
		if _, err := os.Stat(directory); err != nil {
			continue
		}
		if err := os.WriteFile(filepath.Join(directory, ".gitignore"), []byte("node_modules\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(o.repository, directory, "node_modules"), filepath.Join(directory, "node_modules")); err != nil {
			t.Fatal(err)
		}
	}
	return append(paths, o.script)
}

func (o outside) agrees(t *testing.T, language string, samples, elsewhere []sample) {
	t.Helper()
	count := 0
	for _, path := range o.prepare(t, slices.Concat(samples, elsewhere)) {
		result, _, err := scanFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if result.language == language {
			count += len(result.externals)
		}
	}
	limits := func(limit int) string { return fmt.Sprintf(`{"max_by_language":{%q:%d}}`, language, limit) }
	pattern := regexp.MustCompile(`(?m)^([^:]+):(\d+): ([a-z-]+): `)
	out, code := o.run(t, limits(count))
	got := map[string][]string{}
	for _, match := range pattern.FindAllStringSubmatch(out, -1) {
		got[match[1]] = append(got[match[1]], match[2]+":"+match[3])
	}
	compareCorpus(t, samples, got)
	if code != 1 || len(got[o.script]) != 0 || strings.Contains(out, "external-ratchet") {
		t.Errorf("%v with cap %d: code %d\n%s", o.command, count, code, out)
	}
	for limit, rule := range map[int]string{count - 1: ruleRatchet, count + 1: ruleSlack} {
		if out, code := o.run(t, limits(limit)); code != 1 || strings.Count(out, ": "+rule+": ") != 1 {
			t.Errorf("%v with cap %d of %d: code %d without %s", o.command, limit, count, code, rule)
		}
	}
	for name, content := range brokenBaselines {
		if out, code := o.run(t, content); code != 2 {
			t.Errorf("%v accepted the %s baseline: code %d\n%s", o.command, name, code, out)
		}
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	repository, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return repository
}

func compilerUnavailable(t *testing.T, reason string) {
	t.Helper()
	if os.Getenv("COMMENTCHECK_REQUIRE_TS_COMPILER") == "1" {
		t.Fatal(reason)
	}
	t.Skip(reason)
}

func TestTypeScriptCompilerAgrees(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		compilerUnavailable(t, "node is not installed")
	}
	const script = "tools/commentcheck/check-ts.mjs"
	inside := func(item sample) bool { return strings.HasPrefix(item.path, "sdk/js/") }
	for flag, directory := range map[string]string{"--web": "web", "--sdk-js": "sdk/js"} {
		t.Run(directory, func(t *testing.T) {
			if _, err := os.Stat(filepath.Join("../..", directory, "node_modules/typescript/package.json")); err != nil {
				compilerUnavailable(t, "typescript is not installed under "+directory)
			}
			var samples []sample
			elsewhere := []sample{corpusIgnore}
			for _, item := range slices.Concat(tsSamples, tsScopeSamples, tsStandingSamples, tsAmbiguousSamples, disputedSamples(true), reasonSamples()) {
				switch {
				case strings.HasPrefix(item.path, "reasons/") || strings.HasPrefix(item.path, "sdk/python/"):
				case inside(item) == (directory == "sdk/js"):
					samples = append(samples, item)
				default:
					elsewhere = append(elsewhere, item)
				}
			}
			outside{repositoryRoot(t), script, []string{node, script, flag}}.agrees(t, languageTS, samples, elsewhere)
		})
	}
}

func TestErrorCodesAreShared(t *testing.T) {
	script, err := os.ReadFile("check-py.py")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `"""`+mypyErrorCodes+`"""`) {
		t.Error("check-py.py and lang_py.go list different mypy error codes")
	}
}

func TestPythonParserAgrees(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	version := exec.CommandContext(t.Context(), python, "-c", "import sys; sys.exit(sys.version_info < (3, 12))") //nolint:gosec
	if err := version.Run(); err != nil {
		t.Skip("python3 is older than 3.12")
	}
	samples := append(slices.Clone(pythonSamples),
		sample{"tools/other.py", "a = 1  # prose\n# EXTERNAL: httpx drops the header.\n", "1:prohibited-comment"},
		sample{"run", "#!/usr/bin/env -S python3 -I\n# prose\n", "2:prohibited-comment"})
	for _, item := range reasonSamples() {
		if languageByPath(item.path) == languagePython {
			samples = append(samples, item)
		}
	}
	const script = "tools/commentcheck/check-py.py"
	outside{repositoryRoot(t), script, []string{python, script}}.agrees(t, languagePython, samples, nil)
}
