# commentcheck

`make comment-check` 拒绝 Go 源文件里的自然语言注释，只保留功能指令与 `//nolint:<linter>`。

## 嵌入目标

- 默认构建的文件：`//go:embed` 的每个目标必须存在，且名称合法。
- 非默认构建的文件：目标不存在不报错；目标存在时名称仍须合法。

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

- 包级检查只覆盖默认上下文与 `-tags console`；其他构建标签组合不检查。
- 包级检查只看文件集合，不判断包能否构建（例如 `package documentation`
  目录会被工具链整体排除）。
- `go list` 失败（目录不在模块内、环境没有 Go 工具链、命令超时）时，
  包级检查无法完成：commentcheck 把它当作检查错误报出并以退出码 2 结束，
  不再跳过。超时为 300 秒；进程被取消后最多再等 2 秒收尾，错误里带
  `go list` 的标准错误输出。
