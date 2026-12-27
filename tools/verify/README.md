# verify

`godwit-verify` 对一个发布构建的 godwit 二进制做进程外的黑盒验证：起假上游与假 agent，按时间线注入故障，带负载停机，再只读记录文件逐条判定，并能对任何一次运行的目录离线重判。

工具只经公开面驱动网关（入口 HTTP、回答头、账本插件的 JSONL 文件、配置与账号文件、`/proc`），不导入网关的任何包；`imports_test.go` 在 `make check` 里守住这条边界，只允许标准库与本目录子树。

## 快速运行

`make verify-demo` 构建当前检出的网关与 `godwit-verify`，在只有回环的网络命名空间里对 Chat、Messages、Responses 三种入口各跑 `demo`、`controls`、`stall` 三个场景，各出一张三入口一致性表；任一项不被接受即非零退出。它要几分钟，不属于 `make check`，发布前手动运行。

`demo` 的一致性表逐件活比较三种入口的结局类别。偶尔某个入口的一次调用接连撞上三次注入故障，在 `standard` 下用完重试预算，结局为 `error:retry_exhausted`，另两个入口没有这一类，表里因此多出一行不同，命令非零退出；这取决于调度，大约二十几次出现一次。遇到时先看三份运行摘要：都写着全部判定被接受，且不同的只有这一类，就重跑一次 `make verify-demo` 核对；重跑仍不一致，或有判定不被接受，才是问题。

| 变量 | 作用 |
| --- | --- |
| `VERIFY_GATEWAY_CPUS` | 网关进程钉在这些核上（`taskset` 核表），缺省不钉 |
| `VERIFY_HARNESS_CPUS` | `godwit-verify` 自身钉在这些核上，缺省不钉 |

每次运行的摘要路径在该次运行结束时打印，临时目录在末尾打印；目录放在仓库之外，不会自动清理。

## 命令

```
godwit-verify run -scene NAME -ingress chat|messages|responses -godwit BIN -out DIR [-private DIR] [-gateway-cpus LIST] [-label TEXT] [-agents N] [-duration D] [-mode open|limits|multi]
godwit-verify check -dir RUN -out NEWDIR [-legacy]
godwit-verify parity -out FILE [-exploratory] RUN RUN RUN
godwit-verify scenes
```

- `run` 跑一个场景，`-out` 必须不存在；`-private` 放未脱敏的诊断，也必须不存在，缺省为 `<out>.private`，且不得与 `-out` 互相嵌套。
- `check` 读一个运行目录，把结论写进一个新目录，并与冻结的 `check.json` 逐字节比较，一致时打印 `matches the frozen check file byte for byte`。
- `parity` 比较同一场景在三种入口上的结论，要求二进制摘要、场景、种子、工作负载与判定版本相同；有不同行或未接受的行即退出 1。`-exploratory` 允许混合构建或不完整的入口集，输出标注“不是发布一致性”。
- 参数里出现多余的位置参数、未知入口或模式、与场景不符的入口，一律在启动网关之前以退出 2 拒绝；网关非零退出或被强杀同样不被接受。

## 场景

| 场景 | 用途 |
| --- | --- |
| `demo` | 90 秒演示：429、5xx、断流、吊销账号、两件活抢一池 |
| `smoke` | 开着全部限额的短测量，停机时仍有调用在途 |
| `controls` | 确定性对照：项目上限、群组、账号名单三条路径、内容之前与之后的掐断 |
| `stall` | experiment 的停滞窗口缩短后的行为与截止时间约束的轮间等待 |
| `stall-short` | 复现已知偏离：停滞窗口短于账号歇息时间时，调用立即 503 |
| `rpm-continuation` | 复现已知偏离：转译路径的续写与重问不占 RPM 预约（只在 Chat 上） |
| `held` | 扣留阶段的内存与保活节奏，缺省 200 个 agent |
| `tier` | 多小时的长测矩阵 |

`stall-short` 与 `rpm-continuation` 是预期偏离：失败的判定被精确的复现谓词认定后打印 `EXPECTED DEVIATION REPRODUCED (<场景名>)`，原始失败结论仍保留，复现不计入合规。

## 判定

17 条判定加 2 条只报告的测量（`queue_waits_ms`、`gateway_overhead_ms`）。每条判定的状态只有 `pass`、`fail`、`skip`、`info`；缺失、重复或未知的名称一律不接受，`skip` 只对声明为不适用的判定接受。

连接是精确的：每次发出前先记意图，意图、完成、账本调用与上游请求逐一对应，连接不上的拒绝一切依赖它的判定。容差全部在 `check.DefaultParams()`，并随运行写入 `scenario.json`。

## 隔离与安全

- `run` 在只有回环的网络命名空间里运行，隔离不可用时拒绝启动（`unshare -rn`，再 `ip link set lo up`）；`check` 与 `parity` 只读文件，不需要隔离。
- 网关进程默认继承 `godwit-verify` 的 CPU 亲和；`-gateway-cpus` 单独指定网关的核。
- 子进程只得到明确的最小环境，不继承调用者的环境与代理变量；负载客户端禁用重定向。
- 账号凭据一律是 `fake-<账号>`，调用者密钥是 `verify-caller-key`。
- 唯一被放过的出站尝试是 Codex 吊销后的令牌刷新：CONNECT 到黑洞被拒，只在对应的 401 之后 5 秒内、每个 401 至多一次。

## 运行目录

`scenario.json`、`meta.json`、`intents.jsonl`、`client.jsonl`、`upstream.jsonl`、`events.jsonl`、`samples.jsonl`、`outbound.jsonl`、`shutdown.json`、`data/`（网关实际使用的配置、账号与账本，路径相对运行根）、`godwit.log`（机器路径已脱敏）、`check.json`、`summary.md`。把整个目录搬到另一个根目录后 `check` 仍能离线重判。

## 已知限制

- goroutine 数从进程外读不到，摘要只报线程数。
- 直通路径上内容之后的断流，网关的原因码是 `no_sources`。
- Codex 令牌刷新地址写死为 `https://auth.openai.com`，所以吊销只能走有界的黑洞放行。
- Responses 冷启动调用的附加延迟与稳态分开报告。

## 测试

```
go test -race ./tools/verify/...
```

单测随 `make check` 运行。测试里有两处 `//nolint:gosec`，都在对假网关脚本的 `os.Chmod(…, 0o700)` 上（`internal/gateway/gateway_test.go` 与 `cmd/godwit-verify/main_test.go`）：脚本必须可执行，而 `os.WriteFile` 用 0o700 会被 G306 拒绝。生产代码没有任何 `//nolint`。
