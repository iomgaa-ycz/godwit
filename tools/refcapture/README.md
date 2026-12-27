# 参考对照采集

`refcapture` 是开发工具，只用 Go 标准库，不进入 Godwit 二进制。它运行固定版本的 magpie，通过本地假上游取得 S1–S5 样本；普通测试离线读取样本，不依赖参考仓库或网络。Token Plan **按参考实现对齐，未经实测**。

## 前提与命令

使用根 `go.mod` 的 Go 版本、Linux amd64（内核支持 PTRACE_GET_SYSCALL_INFO，5.3+）、允许父进程追踪子进程的 ptrace 权限、用户 systemd 和至少 5 GB 空闲磁盘。构建阶段可经现有代理下载 Go 模块；参考仓库必须已存在，工具不会克隆或更新它。先核对 `MemAvailable`：参考构建在独立 8G / 0 交换 scope 内运行，需另外留出主机余量。工具本身不限制整个执行会话。

从仓库根目录执行：

```sh
go run ./tools/refcapture -reference /path/to/read-only/magpie
# 再次运行构建、采集及比对；只忽略 generated_at，不改已有样本：
go run ./tools/refcapture -reference /path/to/read-only/magpie -check
```

`-out` 可指定其他样本目录，默认 `tools/refcapture/testdata`。成功日志记录耗时、每个文件的 SHA-256 和被拒绝的目标；失败非零退出。工具超时十分钟；SIGINT（Ctrl+C）和 SIGTERM 同样取消根 context，等待清理完成后以非零状态退出。构建结束或取消后，先同步停止本次具名 systemd scope 中的全部构建进程，再删除临时目录。若无法确认 scope 已停止，非零退出并保留临时目录供排查。参考运行结束或正常错误返回时终止并回收整个受追踪进程组，再删除临时目录；追踪进程异常终止时 EXITKILL 会终止被追踪进程。不要用 SIGKILL 中断采集；它无法执行清理。需要可靠接收信号时先用 `go build -o bin/refcapture ./tools/refcapture` 构建，再向 `bin/refcapture` 进程发送信号；`go run` 是外层 Go 驱动进程。

## 来源与采集方式

固定 magpie 提交 `ba319a7587923fc7a4ea3859658244d591261a59`（MIT，归属见根 `NOTICE`）。工具用 `git archive` 导出到系统临时目录，以 `CGO_ENABLED=0 go build -tags nogui -trimpath -buildvcs=false` 构建，不运行参考仓库的脚本、Makefile 或安装程序。

| 行为 | 固定提交中的出处 |
| --- | --- |
| 四种预设及地址、Token Plan key 与额度边界 | `internal/provider/presets.go:331–361` |
| DashScope 识别 | `internal/gateway/gateway.go:6205–6215` |
| 非流式 Chat 改上游流式 | `internal/gateway/gateway.go:3716–3724` |
| 无界面前台运行 `magpie serve` | `internal/cli/main.go:382`、`web_cli.go:170–189`、`providers_cli.go:1243` |
| 提供方独立代理与环境代理 | `internal/provider/proxy.go:15–51`、`internal/netproxy/netproxy.go:393–406` |

每个场景建立独立临时 HOME、配置、缓存及临时目录，执行 `magpie provider add <preset> <合成值> models=qwen3.6-plus`，为该合成配置写入本地 provider proxy，再以 `MAGPIE_ADDR=127.0.0.1:<临时端口>` 启动 `magpie serve`。采集结果记录客户端输入、假上游 SSE、参考发出的请求与客户端输出，以及来源提交、命令和生成时间。非流式响应剔除随机 ID 与时间；其余字段不手工编造或覆盖。

## 安全边界

运行时不继承环境凭据、代理绕过、HOME 或 CA 覆盖；关闭账号发现和统计，只提供明显的合成 key。临时 CA 仅通过子进程的 `SSL_CERT_FILE` 生效，不安装系统证书。HTTP/HTTPS/ALL 代理均指向本地拦截器。固定版本还有 DNS/LAN 自动绕过，因此仅设置环境代理不足以约束出站。工具通过 magpie 自己的 providers.json 为合成 provider 指定本地代理；CLI 添加和网关进程均受 Linux 系统调用追踪约束，所有线程/子进程只可 TCP 连接本轮 127.0.0.1/::1 的代理及网关端口，UDP/raw/Unix socket、其他 connect 和 datagram send 路径在执行前拒绝。DNS 查询同样不能外拨；后台请求仍由代理拒绝。日志记录拒绝数量，不记录 syscall 数据或真实凭据。追踪权限、内核或 ABI 不支持时非零退出，不降回仅环境代理；不修改宿主配置，不给整个会话套 cgroup。该约束专用于固定 Go 参考二进制，不作为任意恶意程序的通用沙箱。

拦截器没有上游传输或外部拨号功能：只终止三个场景主机的 443 TLS；Chat POST 和模型发现 GET 在进程内回答，其余主机、端口、方法、路径均拒绝，包括 models.dev 和 Anthropic 探测。样本只记 Bearer 是否与合成 key 一致，不记头原文。不得把工具用于真实凭据、真实上游或读取 `.env`。临时配置不会与主 checkout 共享。代理清理先停止受理新隧道，再关闭连接并等待已受理的处理器退出；Hijack 与连接登记之间的处理器也纳入等待。

## 比对与已知差异

`internal/e2e/chat/qwen_test.go` 将相同输入和假上游流交给 Godwit 的完整插件链，比较主机、路径、鉴权形态、正文/思考、工具参数、结束原因与用量。`plugins/upstream/openaicompat/dashscope_test.go` 补充主机边界、失败、大小限制和已有行为检查。

- magpie 的 Accept 为 `application/json, text/event-stream`；Godwit 沿用 `text/event-stream`。
- S2 中 magpie 原样转发流式输入，未加 `stream_options`；Godwit 沿用现有规则加 `include_usage: true`，测试明确验证两侧各自的值。
- S5 中 magpie 重建工具定义时补空 `description`；Godwit 保留客户端工具定义。比较工具类型、名称、参数 Schema 及返回的完整工具调用。
- 非流式用量比较 prompt/completion/total 数值；magpie 的零值细分字段与 Godwit 已有 IR 非内容字段不作相等要求。

本地测试（用户 systemd 可用时）：

构建取消与信号集成测试先探测用户 scope；缺少所需工具或 scope 不可用时明确跳过这两组测试，保留容器/CI 的常规检查路径。前提满足后，构建、信号及清理断言的失败仍使测试失败；代理和离线协议测试不依赖用户 systemd。

```sh
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test ./tools/refcapture ./plugins/upstream/openaicompat ./internal/e2e/chat
```
