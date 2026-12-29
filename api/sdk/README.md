# SDK 共用行为场景

各语言 SDK 的行为以两份共用材料为准：管理接口的回答格式见 [`api/admin/cases`](../admin/cases/)，其余行为（错误映射、重试、截止时间、控制头、身份头、脱敏、派生属性）见本目录的 `scenarios/`。每个 SDK 的测试都要跑完两份材料，并输出一份对账报告；`make sdk-check` 用 `tools/sdkparity` 把报告与契约双向比对，缺一项、多一项或跳过一项都算失败。

## 故障桩 `tools/sdkstub`

桩读入全部场景，按场景在真实 TCP 连接上作答，并判断 SDK 的表现是否符合场景。比较逻辑只在桩里有一份，各语言测试只负责照场景调用 SDK、上报观察结果。

```sh
go build -o /tmp/sdkstub ./tools/sdkstub
/tmp/sdkstub -scenarios api/sdk/scenarios
```

启动后标准输出打印一行 `{"control_url":"http://127.0.0.1:<端口>"}`，标准输入关闭时退出。控制接口：

| 请求 | 作用 |
| --- | --- |
| `POST /scenarios/{id}/runs` | 开始一次运行，返回 `{"run", "base_url"}`。每次运行有自己的端口 |
| `POST /runs/{run}/verify` | 请求体为观察结果，返回 `{"ok", "failures"}`，并结束这次运行 |

测试对每个场景做四件事：开始运行；用场景的 `client` 与返回的 `base_url` 构造客户端并注入虚拟时钟；执行 `call`；上报观察结果，要求 `ok` 为真。

## 场景文件

一个文件一个场景，文件名去掉 `.json` 即 `id`。未知字段、`id` 不符、前后矛盾的场景在桩启动时报错。

| 字段 | 含义 |
| --- | --- |
| `client` | 构造参数：`api_key`、`admin_token`，以及可选的 `project`、`policy`、`deadline_s`、`max_attempts`。没有写的参数用 SDK 默认值 |
| `call.operation` | `chat`、`systemone`、管理契约中的 `operationId`，或 `codex_login_wait` |
| `call.args` | 调用参数，见下 |
| `random` | 退避随机数的取值序列，用完后重复最后一个 |
| `attempt_s` | 每次尝试占用的虚拟秒数；尝试结束时由测试拨快时钟，没有写的为 0 |
| `sleep_lag_s` | 每次等待额外多用的虚拟秒数 |
| `secrets` | 除 `api_key`、`admin_token` 外不得出现在错误与日志里的文本 |
| `refuse` | 为真时端口上无人监听，连接被拒绝 |
| `server` | 依次给出每个请求的回答；多出的请求被直接断开并计入请求数 |
| `expect` | 预期结果 |

`call.args` 的写法：

- `chat`：`model`、`messages`、`project`、`policy`、`deadline_s`，其余采样参数放在 `params`。
- `systemone`：`model`、`state`、`questions`、`project`、`policy`、`deadline_s`。
- `codex_login_wait`：`session`、`interval_s`。
- 其他管理操作：路径参数与请求体字段用契约里的名字，查询参数放在 `query`。

`server` 每项的字段：

| 字段 | 含义 |
| --- | --- |
| `status`、`headers` | 状态码与响应头 |
| `body` 或 `body_text` | JSON 正文，或原样文本；文本可写成 `[{"text", "repeat"}]` |
| `retry_after_date_s` | 发送 HTTP 日期形式的 `Retry-After`，取当前时刻加这么多秒 |
| `delay_headers_ms`、`delay_body_ms` | 响应头之前、正文中途的真实停顿 |
| `fault` | 故障，见下 |

| `fault` | 连接在哪里断 |
| --- | --- |
| `reset_before_response`、`close_before_response` | 读完请求后重置或关闭，没有任何回答 |
| `torn_headers` | 响应头写到一半 |
| `torn_body`、`reset_body` | 正文写到一半后关闭或重置 |
| `torn_chunk` | 分块正文缺少结尾 |

`expect` 的字段：

| 字段 | 含义 |
| --- | --- |
| `invalid_argument`、`result`、`error` | 三者取一：发送前报参数错误、成功、抛出 SDK 错误 |
| `request` | 第一个请求的 `method`、转义后的 `path`、解码后的 `query`、除截止头外的全部 `X-Godwit-*` 头 `headers`、JSON 正文 `body` |
| `requests` | 桩收到的请求数 |
| `attempts` | SDK 上报的尝试次数，没有写时等于 `requests` |
| `deadlines_s` | 每个请求的 `X-Godwit-Deadline`；没有写时任何请求都不得带这个头 |
| `sleeps_s` | 每次等待的虚拟秒数，没有写时不得等待 |

`result` 与 `error` 里没有写的字段一律要求为空值，成功时的 `body` 必须等于最后一个回答的正文。`error.body_text` 没有写时须等于最后一个回答的正文；`error.body_json` 用于脱敏后重新序列化的正文，只比较 JSON 内容；`error.retry_after_s` 可写成 `{"min", "max"}`。

桩另外对每个场景检查：模型调用只带 `api_key`、管理调用只带 `admin_token`；没有 `Origin`、`Sec-Fetch-Site`、`Cookie`、`Proxy-Authorization`；重试的请求除截止头外与第一次完全相同；`body_text` 不超过 2048 个 Unicode 码点；密钥的原文、JSON 转义形式与 URL 编码形式都不出现在错误和日志里。

## 观察结果

| 字段 | 内容 |
| --- | --- |
| `invalid_argument` | 参数错误时为 `true` |
| `result` | 成功时给出，字段见下 |
| `error` | 失败时给出：`kinds`（从最具体到 `GodwitError` 的类型名）、`status_code`、`outcome`、`code`、`call_id`、`body_text`、`reason`、`retry_after_s`；该类型没有的字段填空值 |
| `attempts` | 模型结果与错误的尝试次数；管理成功结果为空值 |
| `sleeps_s` | 虚拟时钟记录的每次等待 |
| `text` | 错误与 SDK 日志所有可打印的文本，供脱敏检查 |

`result` 都含 `body`，另按操作含：

| 操作 | 字段 |
| --- | --- |
| `chat`、`systemone` | `input_tokens`、`output_tokens` 与身份字段 `call_id`、`policy`、`gateway_model`、`upstream_model`、`account`、`upstream_request_id`；`chat` 另有 `text`、`finish_reason`、`cache_read_tokens`、`model` |
| `restore` | `restored` |
| `reload` | `ok`、`skipped`（来源名列表） |
| `revoke_my_token` | `revoked` |
| `codex_login_status`、`codex_login_cancel`、`codex_login_wait` | `status`、`terminal`、`plan_type`、`error` |

## 不在场景里的行为

下列行为依赖语言或 HTTP 库，由各 SDK 自己的测试覆盖：内容编码解码失败、无法解析的 `Location`、取消、非有限或小于 1 纳秒的截止秒数、空字符串项目名、无法编码为 UTF-8 的字符串、读取超时。

## 对账报告

```json
{
  "language": "python",
  "operations": {"calls": {"method": "GET", "path": "/admin/v1/calls", "query": ["account"]}},
  "reason_codes": ["account_changed"],
  "passed": ["accounts-success"],
  "scenarios": ["chat-success"],
  "skipped": {"accounts-success": "原因"}
}
```

`operations` 取自 SDK 实际使用的路由表与查询参数，键为 `operationId`；`reason_codes` 取自 SDK 导出的常量；`passed` 与 `scenarios` 只列全部测试都通过的用例与场景；没有执行的列入 `skipped`。六个字段都必须出现。

```sh
go run ./tools/sdkparity api python.json go.json
```

操作、原因码与用例的预期取自 `api/admin`，不含 `x-browser-only` 路由和标记 `browser_only` 的用例。退出码：0 为没有差异，1 为有差异，2 为契约或报告无法读取；经 `go run` 执行时，非零退出码一律显示为 1。

SDK 方法名默认与 `operationId` 相同；契约里的 `x-sdk-name` 给出不同的名字，例如 `call_detail` 对应 `call`。
