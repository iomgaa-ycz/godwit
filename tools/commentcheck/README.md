# commentcheck

`make comment-check` 对全仓代码执行「Code is Memory」：不写说明注释，只放行工具链必需指令与受上限约束的
`EXTERNAL:`。规则应当写成类型、断言、测试或 lint，不写成注释。

```
go run ./tools/commentcheck [-audit] [-baseline <文件>] [文件或目录...]
```

只能在仓库根目录运行。不带路径时检查 Git 已跟踪与未忽略的全部文件，这时 `EXTERNAL:` 条数必须与上限相等；
带路径时只检查这些路径，条数不超过上限即可：文件直接检查，目录只取其中 Git 已跟踪与未忽略的文件。
路径不存在，或目录里没有这样的文件，都算检查无法完成。

退出码：0 通过，1 有违规，2 检查无法完成。`-audit` 照常列出违规，但以 0 结束。

| 报告 | 含义 |
|---|---|
| `prohibited-comment` | 说明注释，以及 TS/JS 文件之外写法、位置或所在文件不对的指令 |
| `prohibited-docstring` | Python docstring，以及 Python、TS/JS 里独立成句的字符串 |
| `invalid-directive` | TS/JS 文件里写法、位置、原因或所在文件不对的指令；`Dockerfile` 里取值不对的 `# escape=` |
| `invalid-external` | 写法或内容不合要求的 `EXTERNAL:` |
| `external-ratchet-exceeded`、`external-ratchet-slack` | `EXTERNAL:` 条数多于、少于上限 |
| `unclassified-file` | 没有登记的文件类型、符号链接、可执行的数据文件、放错位置的 linter 配置 |
| `unparsable-source` | 无法解析、含义有歧义或不支持的写法 |

## 文件分类

每个文件必须归入下面一类，否则报 `unclassified-file`；符号链接同样报错。新增语言先在 `classify.go` 登记并写检查器。

- 代码：
  - Go（`.go`）、TS/JS（`.ts` `.tsx` `.mts` `.cts` `.js` `.mjs` `.cjs`）、Python（`.py`）、CSS（`.css`）、
    HTML（`.html` `.htm`）、Shell（`.sh` `.bash`）；
  - Makefile（`Makefile`、`GNUmakefile`、`.mk`）、Dockerfile（`Dockerfile`、`.Dockerfile`），名称区分大小写；
  - `.githooks/` 里不属于以上各类的文件，一律按 Shell 检查；
  - 文件名不含 `.` 的脚本，按首行 shebang 归类：`sh`、`bash`、`zsh`、`dash` 是 Shell，`python…` 是 Python，`node` 是 TS/JS。
- 文档、数据与资产：`classify.go` 里列出的扩展名与文件名，不检查注释。这类文件若带可执行位或以 `#!` 开头，
  报 `unclassified-file`。

oxlint 的配置只许放在 `web/.oxlintrc.json` 与 `sdk/js/.oxlintrc.json`。别处名为 `.oxlintrc`、`.oxlintrc.*`、
`oxlint.config` 或 `oxlint.config.*` 的文件（不分大小写）会让一部分文件不再被检查，报 `unclassified-file`。

只跳过 `reference/`，没有别的路径豁免；把 `reference/` 里的路径写成参数时以退出码 2 结束。
构建产物靠 `.gitignore` 排除，被强行提交的产物照常检查。

Go 文件有语法错误时以退出码 2 结束。其他语言的源文件不是 UTF-8 或含空字符时报 `unparsable-source`；此外检查器不做完整的
语法检查，只在下面这些情况报 `unparsable-source`，别的语法错误不报：

- TS/JS：没有写完的引号、模板、正则、块注释与 JSX，不配对的括号，以及「编译器复核」里 Go 检查器更严的几种写法；
- Python：没有写完的引号与 f-string 的 `{…}`，数目不配对的括号（不核对种类，所以 `(1]` 不报）；
- CSS、HTML、Shell、Makefile、Dockerfile：「各语言的补充规则」各节列出的情况。CSS 的 `{}` 与 `()`、Makefile 的 `$(…)`
  不配对时不报。

TS/JS 与 Python 的其余语法错误由复核脚本报告，见「编译器复核」。

## 放行的指令

| 语言 | 指令 |
|---|---|
| Go | `//go:build`、`//go:generate`、`//go:embed`、`//nolint:<linter>`（多个用 `,` 隔开；不许 `all`，不许附带说明） |
| TS/JS | 首行 `// @vitest-environment <node、jsdom 或 happy-dom>`；首个语句前的 `/// <reference types="…" />`；独占一行的 `// @ts-expect-error <原因>` 与 `// oxlint-disable-next-line <规则> -- <原因>`（条件见下）；首行 shebang |
| Python | 首行 shebang；代码行尾的 `# type: ignore[<错误码>]` |
| Shell | 首行 shebang |
| Dockerfile | 文件最前面的 `# syntax=…`、`# escape=…`、`# check=…`，每种一次；`escape` 只能是 `\` 或反引号 |
| CSS、HTML、Makefile | 无 |

其余一律拒绝，包括 `@ts-ignore`、`@ts-nocheck`、整文件或不带规则名的禁用、`eslint-disable`、`# noqa`、
`//line`、`//go:noinline` 与 cgo 的 `/* … */`。

写法须与表中逐字相同，空格也算：

- shebang 是 `#!` 加绝对路径，后面最多三个参数，参数只含字母、数字与 `_`、`.`、`=`、`/`、`-`；
- `//go:build` 只认 `package` 之前的第一条，且表达式合法；`//go:generate` 从行首开始，且带命令；
  `//go:embed` 的位置见「嵌入目标」；
- `oxlint-disable-next-line` 的多个规则用 `,` 隔开，逗号后可以有一个空格；规则不许写 `all`；
- `# type: ignore[…]` 的多个错误码用 `,` 隔开，逗号后不许有空格；
- 除 Go 的指令与 `sdk/go/` 的文档注释外，行尾的回车符算作注释的内容，所以 CRLF 换行的文件里，这些指令与写成行注释的 `EXTERNAL:` 都会被拒绝。

### 指令能写在哪些文件

检查器只核对指令的写法与所在文件。压制告警的指令是否真的起作用由对应工具判断，所以只在该工具会检查的文件里放行：

- `@ts-expect-error`：只限两个 `tsconfig.json` 的 `include` 覆盖的 `.ts`、`.tsx`、`.mts`、`.cts`。
  名称含 `.d.` 的声明文件不算；同目录已有同名 `.ts` 的 `.tsx` 也不算，因为 `tsc` 只取其中的 `.ts`。
  没有压住错误时 `tsc` 报错。
- `oxlint-disable-next-line`：只限 `web/` 与 `sdk/js/` 里没有被 `ignorePatterns` 排除、带 TS/JS 扩展名的文件；
  靠 shebang 识别的脚本不算。没有压住告警时，两处 `lint` 脚本的
  `--report-unused-disable-directives-severity=error` 报错。
- `/// <reference types="…" />`：条件与 `@ts-expect-error` 相同；其他文件只许引用 `vite/client`，哪里都可以。
- 上面三种（`vite/client` 除外）在工具会略过的文件里一律拒绝：
  - 名称含 `.min.`、`-min.` 或 `_min.`（不分大小写）；
  - 路径中有任何一段以 `.` 开头，或有名为 `node_modules`、`bower_components`、`jspm_packages`、`dist`、`coverage`
    的目录（不分大小写）；
  - 被 `.gitignore` 等 Git 忽略规则匹配，即使已经强行提交。
- `# type: ignore[<错误码>]`：只限 `mypy` 检查的 `sdk/python/src/` 与 `sdk/python/tests/` 里的 `.py` 文件。
  路径中有任何一段以 `.` 开头，有名为 `node_modules`、`site-packages`、`__pycache__` 的目录，
  或旁边有与它同名（去掉 `.py`）的目录时都拒绝，因为 `mypy` 会略过它。
  - 错误码只认 `mypy` 1.19.1（CI 固定的版本）里实际存在的，但排除 `unused-ignore`（错误码含 `unused-ignore` 时 `mypy` 会跳过该行的多余指令检查）。清单在 `lang_py.go` 与 `check-py.py` 各存一份，升级 `mypy` 时一起改；
  - 没有压住错误时 `mypy` 报错。但它不检查判定为不可达的分支，如 `if sys.platform == "win32":` 与 `if not TYPE_CHECKING:`，
    也不报那里的多余指令，这种由审查者判断。
- `//nolint:<linter>`：任何 Go 文件都可以写。点名已启用的 linter 却没有压住告警时，`make lint` 里的 `nolintlint` 报错；
  点名不存在或没有启用的 linter 时它不报错，带构建标签而没有参加 lint 的文件也没人核对，这两种由审查者判断。

`// @vitest-environment` 可以写在任何 TS/JS 文件的首行，它在测试文件之外不起作用，由审查者核对。

### 原因与位置

`@ts-expect-error` 与 `oxlint-disable-next-line` 的 `<原因>` 不能省略，内容限制与 `EXTERNAL:` 相同（见下）。

两者都必须写成独占一行的 `//` 注释，紧挨着它标注的代码；中间可以隔着别的注释，不许有空行。
后面的代码不许以 `}`、`)`、`]`、`>` 或 `/>` 开头，也不许直接到文件结尾。

## 独立成句的字符串

Python 的 docstring，以及 Python、TS/JS 里独立成句的字符串都是写成代码的说明，报 `prohibited-docstring`。

- Python：整条语句只由字符串、字节串或 f-string（可以相邻拼接、可以加括号）组成；
- TS/JS 与 HTML 内联脚本：去掉外层的 `(…)`、`void`、`!`、`as …`、`satisfies …`、`<类型>…` 与 `…<类型>` 之后，
  整条语句只剩一个字符串或模板字符串。唯一例外是内容为 `use strict` 的字符串。

语句按语法划分，不看写在第几行：`if (a) 'prose'`、`case b: 'prose'`、`label: 'prose'`、箭头函数的 `{ 'prose' }`
同样拒绝；类、接口、枚举与导入导出里的名称，以及 `declare module 'a'` 不算语句。

## 各语言的补充规则

### HTML

按属性解析标签。内联的脚本与样式、`<noscript>` 的内容、`style="…"`、`on*="…"` 与 `srcdoc="…"` 按对应语言检查，
其中不许写任何指令或 `EXTERNAL:`。

- 报 `prohibited-comment`：结束标签上的多余文字，以及 `<!DOCTYPE html>` 之外的 `<!…`、`<?…`、`</` 加非字母；
- 报 `unparsable-source`：`javascript:` 链接；脚本里的 `<!--`；`<plaintext>`、`<frameset>`；
  `<select>` 里 `<option>`、`<optgroup>`、`<hr>` 之外的元素；没有写完的标签与注释；
  没有结束标签的 `<script>`、`<style>`、`<title>`、`<textarea>`、`<noscript>`、`<iframe>`、`<xmp>`、`<noembed>`、`<noframes>`。

`<script>` 的 `type` 不写或为空、`module`、`text/javascript`、`application/javascript` 时按脚本检查；
为 `application/json`、`application/ld+json`、`importmap`、`speculationrules` 时当作数据，不检查。
其他取值一律报 `unparsable-source`，包括 `text/ecmascript`。

`<svg>` 与 `<math>` 里另有几条，违反时报 `unparsable-source`；其余标签（如 `<p>`、`<div>`）可以写：

- 每个标签都要配对或写成 `<… />`；
- 不许有 `<textarea>`、`<xmp>`、`<iframe>`、`<noembed>`、`<noframes>`、`<noscript>`、`<select>`、`<foreignObject>`、`<annotation-xml>`；
- `<title>`、`<desc>`、`<style>`、`<script>`、`<mi>`、`<mo>`、`<mn>`、`<ms>`、`<mtext>` 里不许再有标签。其中的 `<title>`
  不是纯文本，里面的注释照常检查。

### CSS

除 `/* … */` 外，字符串之外的 `//`、`<!--` 与 `-->` 也按注释处理；没有引号的 `url(…)` 不受影响。
没有写完的注释或字符串、写错的 `url(…)` 报 `unparsable-source`。

### Shell

`:`、`true`、`false` 与没有实际命令的 `command`、`builtin`、`eval` 是空命令，后面的文字等于注释，报 `prohibited-comment`。
写成 `/bin/true`、`":"`、`\:` 也一样。空命令只许带下面这些参数，可以相连，可以放进双引号，双引号里还可以有空白（如 `: "$A $B"`）：

- 变量：`$A`、`${A}`、`${#A}`、`${!A}`、`${A[i]}`，以及 `$1`、`$@`、`$?` 等位置参数与特殊参数。
  下标 `i` 只能是 `@`、`*`、数字、变量名或 `$变量名`；
- 检查或赋默认值：`${A:?…}`、`${A?…}`、`${A:=…}`、`${A=…}`，其中的文字不限；
- 命令替换 `$(…)` 与反引号、算术展开 `$((…))`、进程替换 `<(…)` 与 `>(…)`，里面的命令照常检查；
- 空的双引号 `""`，以及 `> 文件`、`2>&1` 这类重定向。

其他一切参数都拒绝，包括裸词、数字、`''`，以及 `${A:-…}`、`${A-…}`、`${A:+…}`、`${A+…}`、`${A%…}`、`${A#…}`、
`${A/…}`、`${A:1:2}`、`${A@Q}` 等不会让命令失败、也不会改变变量的展开。

空命令带 here-string 或 here-document 时一律拒绝，不看参数，如 `: "$(cat)" <<EOF`、`: $((1 + 1)) <<<…`：
空命令不读输入，参数里的命令替换也读不到。空命令写在 `command`、`builtin`、`exec`、`time`、`!`、赋值或重定向之后时，规则不变。

下面两种写法本身也不读输入，同样拒绝；只有其中的命令替换（`$(…)` 或反引号）里有真正的命令时才放行，因为那条命令可能读到输入：

- 没有命令名、只有赋值或重定向的命令。`A=$(cat) <<EOF` 放行；`A=1 <<EOF`、`A=$((1 + 1)) <<EOF`、`A=$(true) <<EOF`、
  `A=$(< 文件) <<EOF` 与数组赋值 `A=($(cat)) <<EOF` 拒绝；
- 只含空命令的 `{ …; }`、`( … )`、`if`、`case` 与循环。`{ : "$(cat)"; } <<EOF` 放行，进程替换 `<(…)` 里有真正的命令也算；
  `{ :; } <<EOF`、`{ : $((1 + 1)); } <<EOF`、`{ : "$(true)"; } <<EOF` 拒绝。

`#` 在词首时开始注释，紧跟在 `3>&-`、`3<&-` 这类关闭描述符的重定向之后也一样；`a#b`、`${#A}`、`$#` 与引号里的 `#` 不是注释。

报 `unparsable-source`：没有写完的引号、圆括号、展开与 here-document，多出的 `)`，没有 `esac` 的 `case`；
分隔符为空或含 `$`、反引号、换行的 here-document；`${ 命令; }` 与 `${| 命令; }`。没有写完的 `{ …; }`、`if` 与循环不报。

### Makefile

配方按 Shell 的规则检查，配方之外没有用 `\` 转义的 `#` 都是注释，与引号无关。配方里另有三条：

- 变量引用（`$(Q)`、`${Q}`、`$@`）的值在运行时可能为空，所以引用后面紧跟的 `#` 按注释处理，
  如 `$(Q)# …`、`echo ok $(EMPTY)# …`。确实要输出 `#` 时，把它放进引号或写成 `\#`；
- `$(…)` 里，引号之外的 `#` 若跟在空白、`,`、`(`、`@`、`;`、`&`、`|` 或另一个引用之后，也按注释处理；
- `$$` 是传给 shell 的 `$`，所以 `$$#`、`$${#x}` 不是注释。

设置 `.RECIPEPREFIX` 或 `.ONESHELL` 会改变按行读取的方式，报 `unparsable-source`。

### Dockerfile

`RUN`、`CMD`、`ENTRYPOINT`、`HEALTHCHECK CMD`（含 `ONBUILD` 之后的）按 Shell 的规则检查。
参数是合法的 JSON 字符串数组（exec 形式）时不经过 shell，不检查；用单引号或混入数字的写法不是合法的 JSON，仍按 Shell 检查。
其他指令只检查整行注释。

不支持 here-document：`RUN`、`COPY`、`ADD` 里，空白之后（中间可以有数字）出现 `<<`、其后不是空白也不是 `<` 时，
一律报 `unparsable-source`，写在引号或算术里也一样。算术里的左移请在 `<<` 后面加空格；`<<<` 不受影响。

## `EXTERNAL:`

只用于外部环境或第三方不可控、又无法用代码表达的事实，写成一条单行注释，可以独占一行，也可以跟在代码后面：

| 语言 | 写法 |
|---|---|
| Go | `// EXTERNAL: …` |
| TS/JS | `// EXTERNAL: …` 或 `/* EXTERNAL: … */` |
| CSS | `/* EXTERNAL: … */` |
| Python、Shell、Makefile、Dockerfile | `# EXTERNAL: …` |
| HTML | `<!-- EXTERNAL: … -->` |

内容至少含一个字母（中文等文字也算），首尾不许有多余的空白。不许含：

- 内部编号（`ADR`、`TASK` 加数字，不论用什么分隔符）；
- `TODO`、`FIXME`、`HACK`、`XXX`、`TO-DO`；
- 回车符，以及看不见的字符（控制符、制表符、零宽字符、填充字符与普通空格之外的空白）。

各语言条数上限在 `external_baseline.json`。全仓检查要求条数与上限相等：多出一条报 `external-ratchet-exceeded`，
少一条报 `external-ratchet-slack`，所以删掉一条必须同时调低上限，不留空额。键名大小写不符、重复或未知都以退出码 2 结束。

`external_test.go` 另存一份批准的条数，与上限不等时测试失败，所以调高或调低上限都要两处一起改。
检查器无法判断该不该调高：调高由审查者逐条同意。

审查时逐条质询每个指令与 `EXTERNAL:`：能否改代码、加测试或加 lint 来消除它。

## 对外 SDK 的公共 API 文档

### `sdk/go/`

pkg.go.dev 从文档注释生成说明，所以额外允许两种 `//` 行注释：

- `package` 子句之前的生成文件标记 `// Code generated … DO NOT EDIT.`；
- 紧贴在导出声明上的文档注释：`package` 子句，以及包级的 `type`、`func`、方法、`const`、`var`。
  方法要求接收者类型也导出；分组声明至少含一个导出名。`//` 后面必须是空格、制表符或行尾。

以下仍然拒绝：函数体内注释、行尾注释、结构体字段与接口方法上的注释、块注释、未导出声明上的注释、
与声明之间隔了空行的注释、`_test.go`、`package main`、`internal/` 目录内的文档注释、
形似指令的行（如 `// go:generate`、`// +build linux`、`// nolint`），以及含内部编号的行、中间含回车符的行。
CRLF 换行文件里行尾的回车符不算。

### `sdk/js/src/`

- `generated/` 里各文件首行的生成标记
  `// Generated from api/admin/openapi.yaml by scripts/generate.ts. Do not edit.`；`generated/openapi.ts` 里的 `/** … */`；
- 公共符号，即 `index.ts` 自己导出或从 `./…` 再导出的 `interface`、`type`、`class`、`function`、`const`、`enum`：
  紧贴在其 `export` 声明上的 `/** … */`，以及公共 `interface`、`type` 的成员和公共 `class` 的非私有成员上的 `/** … */`。

`/** … */` 必须从行首开始，前面只能有缩进；写在代码后面的一律拒绝，因为编译器不把它当作下一个声明的文档。

内容也有限制。`/** … */` 至少含一个字母；含下列任何一项的都会被拒绝：

- 内部编号（`ADR`、`TASK` 加数字，不论用什么分隔符）；
- `TODO`、`FIXME`、`HACK`、`XXX`、`TO-DO`；
- `EXTERNAL:`；
- 回车符 `\r` 与看不见的字符，换行与制表符除外；
- 形似工具指令的文字，如 `@ts-ignore`、`eslint-disable`、`@jsx`、`sourceMappingURL`。

其余一律拒绝：`//` 与普通 `/* */`、未经 `index.ts` 导出的声明、`private`/`protected`/`#` 成员、函数体与参数、
与声明之间隔了空行的注释，以及 `sdk/js/test/`、`sdk/js/scripts/`。`sdk/python/` 不设例外。

## 编译器复核

Go 检查器不依赖 Node 或 Python。下面两个脚本用各语言自己的解析器按同一套规则再查一遍，任何一边报违规都算不通过：

- `check-ts.mjs`，使用对应目录已安装的 `typescript`。`--web`（`make web-check`）检查 `sdk/js/` 之外的全部 TS/JS 文件，
  包括 `tools/`；`--sdk-js`（`make -C sdk/js check`）检查 `sdk/js/`。两者都统计全仓 TS/JS 的 `EXTERNAL:` 条数；
- `check-py.py`（`make -C sdk/python check`），使用标准库 `ast` 与 `tokenize`，检查全仓的 Python 文件。

`make sdk-check` 依次运行各 SDK 的 `check`。HTML 内联脚本只由 Go 检查器检查，与 `.js` 文件用同一套规则。

Go 检查器没有语法树，两边的常见差异如下（任一边报违规都算不通过）。

Go 检查器更严，报 `unparsable-source`：

- 分不清除号、正则与 JSX 的 `/` 或 `<`。加括号、补分号或把运算符移到上一行末尾即可；
- TS/JS 里的 `<!--`，以及用 `\u` 转义书写的标识符；
- 不是 UTF-8 或含空字符的 TS/JS 文件，`check-ts.mjs` 可能通过。

`check-ts.mjs` 更严，报 `unparsable-source`：

- 普通脚本里合法、TypeScript 的解析器不接受的写法：`07`、`08`、`'\07'` 这类旧式数字与转义，以及只含一个名称的括号后面接 `{` 或 `=>`（如 `case (a): b => …`、`case (a): { if (b) { … } }`、`a = (b)` 换行接 `{ … }`）；去掉括号或补分号即可。

Go 检查器可能漏报，由复核脚本补上：

- 语法错误。Go 检查器只认得括号、引号、模板等没有配对或没有写完；其余错误由 `check-ts.mjs` 报 `unparsable-source`，
  `check-py.py` 则以退出码 2 结束；
- Python 里条件直接写成 `lambda` 的 `if`、`while`，以及只用 `\r` 换行的文件。

两边都可能多报或漏报，而代码本身很少见或通不过编译：

- 把 `await`、`yield`、`type`、`interface`、`infer` 等有语法含义的词当作普通变量名或类型名，如普通脚本里 `await`
  换行后接字符串；
- 与类型参数同形的 `<` 比较，如 `a<b[class { … }]>(c)`、`'…' as A | null < b > (c)`；
- 解析器接受、编译器随后会拒绝的代码，如 `var a,` 之后直接写 `export`。

改动规则时三处一起改，并在 `corpus_test.go` 加用例。`TestTypeScriptCompilerAgrees` 比较 Go 检查器与 `check-ts.mjs` 的结论；
`make web-check` 与 `make -C sdk/js check` 在安装依赖之后带 `COMMENTCHECK_REQUIRE_TS_COMPILER=1` 运行它，
这时缺少 Node 或 `typescript` 算失败，不算跳过。

## 嵌入目标

`//go:embed` 独占一行，写在包级 `var` 之前，与它之间只许有空行和 `//` 注释；该 `var` 只有一个名称、写明类型且不赋值，
文件必须导入 `embed`。目标是相对路径或通配符，不许为 `.`，也不许含 `..`。不满足时报 `prohibited-comment`。

- 默认构建的文件：`//go:embed` 的每个目标必须存在，且名称合法。
- 非默认构建的文件：目标不存在不报错；目标存在时名称仍须合法。

目标只能是普通文件，或含有可嵌入文件的目录；路径经过的目录不许另有 `go.mod`。

## 包级文件集合

同一目录的 Go 文件作为一个包检查，只检查含 `//go:embed` 指令注释的目录；
字符串或原始字符串里的 `//go:embed` 文本不算。文件集合取自 `go list -e -json` 的
`GoFiles`、`CgoFiles`、`IgnoredGoFiles`、`IgnoredOtherFiles`、`CFiles`、
`CXXFiles`、`MFiles`、`HFiles`、`FFiles`、`SFiles`、`SwigFiles`、
`SwigCXXFiles`、`SysoFiles`、`TestGoFiles`、`XTestGoFiles`、`EmbedFiles`，
对包文件集合检查：

- 大小写折叠后的重名（含完全相同的两项）；
- 不安全的参数名（首字符不是 ASCII 字母数字、`.`、`_`、`/` 或非 ASCII）；
- 工具链保留的 `_cgo_` 前缀（完整文件串匹配，故 `dist/_cgo_x` 可接受）。

只对**无斜杠**的 `EmbedFiles` 与其余文件列表去重，含斜杠的 `EmbedFiles` 不去重，
与工具链的包文件集合一致。默认上下文与 `-tags console` 上下文各取一次，
任一上下文不通过即报告。

## 已知限制

- 赋给变量、作为参数或返回值、传给真实命令的字符串与 here-document 按数据处理，不检查其中的文字或其他语言的注释。
- 字符串参与了别的运算就不算独立成句，例如 `'…'.trim()`、`'…' + '…'`、`!'…'`、`typeof '…'`、`['…']`、`'…', a`、
  `() => '…'`、`export default '…'` 与 `for ('…'; …)`。`web/` 的 `no-unused-expressions` 会拦下其中一部分，其余由审查者核对。
- YAML、TOML、JSON、SVG、Markdown 等数据与文档文件里的注释不检查。
- 包级检查只覆盖默认上下文与 `-tags console`；其他构建标签组合不检查。
- 包级检查只看文件集合，不判断包能否构建（例如 `package documentation`
  目录会被工具链整体排除）。
- `go list` 失败（目录不在模块内、环境没有 Go 工具链、命令超时）时，
  包级检查无法完成：commentcheck 把它当作检查错误报出并以退出码 2 结束，
  不再跳过。超时为 300 秒；进程被取消后最多再等 2 秒收尾，错误里带
  `go list` 的标准错误输出。
