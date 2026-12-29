# Godwit 贡献指南

## 提交改动

1. Go 版本以 `go.mod` 为准。前端检查需要 Node 22.12 及以上与 npm 10.9 及以上；没有时 `make check` 跳过前端检查并打印提示。
2. 克隆后执行一次 `make install-hooks` 安装提交钩子。
3. 提交钩子对暂存内容做密钥扫描，拒绝提交 `reference/`、`data/` 与 `.env`，并检查 Go 文件格式。提交前运行 `make check` 并确认通过：格式、vet、lint、注释检查、带 race 的测试、转发性能短测试与漏洞扫描，有符合版本的 Node 时再加前端检查。GitHub Actions 对每个 Pull Request 运行同一条命令。
4. 向 `main` 发 Pull Request，一个 Pull Request 只做一件事。提交的贡献按仓库的 Apache-2.0 许可证授权。
5. 安全问题不要开公开 Issue，请在仓库 Security 页用 “Report a vulnerability” 私下报告。

## 代码零注释与公开信息边界

代码文件不保留说明注释。本节所称代码文件，指仓库中受版本控制的全部代码、脚本、样式与构建文件，包括 Go、TypeScript、JavaScript、Python、CSS、HTML、Shell（含提交钩子）、`Makefile` 与 `Dockerfile`，也包括测试文件和 `testdata` 等测试目录中的源文件。Markdown 文档、配置与数据文件、环境变量模板不属于代码文件，但同样须遵守下文的公开信息边界。行为用声明、命名、类型、断言、测试与 lint 表达；行注释、块注释、docstring 和注释掉的代码都不写，公开贡献者也不应新增注释来解释代码已经表达的内容。

`make comment-check` 检查全仓，`make check` 与 GitHub Actions 都会运行它，未登记的文件类型直接报错。只有三类注释可以保留：

- 工具必需的指令与生成文件标记，如 `//go:build`、`//nolint:<具体linter>`、`// @ts-expect-error <原因>`、Python 的 `# type: ignore[<错误码>]` 与首行 shebang。每种指令只认完整的精确写法，宽泛或整文件的禁用一律拒绝；
- 单行 `EXTERNAL: <事实或链接>`，只用于外部环境或第三方不可控、又无法用代码或测试表达的事实。各语言的条数有上限，只减不增；
- 对外 SDK 的公共 API 文档：`sdk/go/` 导出声明上的 Go Doc，以及 `sdk/js/src/` 对外导出符号上的 `/** … */`，用于生成使用者看到的接口说明。

完整的指令清单、格式与限制见 [tools/commentcheck/README.md](tools/commentcheck/README.md)。新增指令类型必须先为检查器增加精确语法支持，不得仅凭前缀放行。字符串（独立成句的除外）、文档文件和公开 Issue 不属于代码注释，但仍须遵守公开信息边界。

内部设计资料、ADR、路线图、评审记录和决策记录属于私有知识范围。公开代码、测试、示例、文档和 Issue 不得包含其编号、内容摘要、私有路径、评审经过或指向这些资料的索引，也不得公开整体架构、内部模块关系和设计理由。删除内部编号后改写保留其内容，仍然违反公开边界。

版权、许可证和公开来源归属统一由项目根目录的 `LICENSE` 与 `NOTICE` 承载，不在代码文件中保留版权头、许可证说明或来源归属注释。与参考项目逐段或逐行比较的内容不得进入公开代码或文档；公开标准和公开上游出处只在相应公开文档或许可证文件中说明。

能够在当前工作范围内解决的问题应直接完成，不以注释或 TODO 留作欠债。确属范围外的后续事项应先在 [GitHub Issues](https://github.com/iomgaa-ycz/godwit/issues) 查重，再提交公开 Issue，源码中不保留 TODO。Issue 的标题、正文和后续修改同样不得泄露内部设计、私有资料或秘密。
