# Godwit JavaScript/TypeScript SDK

`godwit-sdk` 0.1.0 是网关 HTTP 接口的薄客户端，覆盖 Chat、System One 与管理接口。要求 Node.js 22.12 及以上，只提供 ESM，自带类型声明，没有运行时依赖，许可证为 Apache-2.0。

对上游的重试、冷却、熔断和排队全部由网关完成，调用方无需自建。SDK 只在没有收到完整 HTTP 回答时有限重试，见[传输失败的重试](#传输失败的重试)。SDK 不切换地址、不缓存、不跟随重定向，也不读取任何环境变量，包括 `HTTP_PROXY` 等代理变量。

## 快速开始

尚未发布到 npm，先从仓库构建再安装：

```sh
make -C sdk/js build
(cd sdk/js && npm pack)
npm install /path/to/godwit/sdk/js/godwit-sdk-0.1.0.tgz
```

```ts
import { Godwit } from 'godwit-sdk'

const client = new Godwit({
  baseUrl: 'http://127.0.0.1:8317',
  apiKey: process.env.GODWIT_API_KEY,
  project: 'example-project',
  policy: 'standard',
  deadlineSeconds: 300,
})

const reply = await client.chat('example-model', [{ role: 'user', content: '你好' }], { temperature: 0.2 })
console.log(reply.text, reply.finish_reason)
console.log(reply.call_id, reply.gateway_model, reply.upstream_model)
```

TypeScript 项目需要安装 `@types/node`，并使用 `module: "nodenext"` 或 `moduleResolution: "bundler"`。

### 只在服务端使用

SDK 依赖 `node:http`，不能在浏览器里运行。也不要用其他方式在浏览器页面里以 Bearer 令牌调用管理接口：调用方 key 与管理令牌一旦进入页面，访问者就能取走，而且网关会拒绝带浏览器来源头的 Bearer 管理请求。浏览器里的管理操作用控制台完成。

## 构造参数

| 参数 | 含义 |
| --- | --- |
| `baseUrl` | 网关根地址，不加 `/v1`；只接受不含凭据、查询与片段的 HTTP(S) 地址 |
| `apiKey` | 调用方 key，`chat` 与 `systemone` 必需 |
| `adminToken` | `gwa_` 开头的个人管理 API 令牌，`client.admin` 必需；在控制台左下角身份菜单的「管理 API Token」创建 |
| `project` | 请求头 `X-Godwit-Project` |
| `policy` | 请求头 `X-Godwit-Policy`，见[选择失败模式](../../docs/migration.md#选择失败模式) |
| `deadlineSeconds` | 请求头 `X-Godwit-Deadline`，单位秒 |
| `maxAttempts` | 含首次的总尝试次数，默认 3；1 表示不重试 |
| `fetch` | 替换内置传输，主要用于测试，见[传输](#传输) |

`project`、`policy`、`deadlineSeconds` 可在每次调用的 `options` 里覆盖；写 `undefined` 或 `null` 等于不写。名称去掉首尾空白后必须非空，可以是中文。

参数错误在发送前以 `TypeError` 拒绝，例如空的项目名、非正数或非有限的截止秒数、请求体里的 `NaN`、不成对的 UTF-16 代理字符，以及缺少对应的凭据。错误信息不含凭据的值。

## 模型调用

`chat(model, messages, params?, options?)`：`params` 原样并入请求体。只支持非流式，传入 `stream` 会被拒绝。

`systemone(model, state, questions, options?)`：

```ts
const reply = await client.systemone(
  'example-model',
  { message: '今天天气很好' },
  { positive: { type: 'noul', instructions: 'Is the mood positive?' } },
)
console.log(reply.body.answers.positive)
```

回答的字段与网关一致，用下划线命名，缺失时为 `null`：

| 属性 | 内容 |
| --- | --- |
| `text`、`finish_reason`、`model` | 仅 `chat`：第一项回答的文本、结束原因与上游写的模型名；没有正文（例如工具调用）时 `text` 为 `null` |
| `input_tokens`、`output_tokens` | 用量；`chat` 另有 `cache_read_tokens` |
| `call_id`、`policy`、`gateway_model`、`upstream_model`、`account`、`upstream_request_id` | 取自回答头：调用编号、失败模式、实际服务的模型、上游模型名、账号（网关默认不给出）与上游请求编号 |
| `attempts` | SDK 为这次调用发出的请求数，含首次 |
| `body` | 完整的回答体 |

计价优先按 `gateway_model`。回答里的用量不含被网关丢弃的尝试。

## 取消

每个方法的 `options` 都接受 `signal`。取消会关闭连接，也会立即结束重试前的等待和登录查询之间的等待；调用以 `signal.reason` 拒绝，默认是名为 `AbortError` 的 `DOMException`。

```ts
const controller = new AbortController()
process.once('SIGINT', () => controller.abort())
await client.chat('example-model', messages, {}, { signal: controller.signal })
```

取消只是停止等待：请求可能已经到达网关并计费。要让网关自己放弃，用 `deadlineSeconds`。

## 错误

除参数错误与取消外，SDK 只抛出 `GodwitError` 的子类：

```ts
import { CallDeadlineExceeded, GatewayUnavailableError, GodwitError } from 'godwit-sdk'

try {
  await client.chat('example-model', messages)
} catch (error) {
  if (error instanceof GatewayUnavailableError) {
    console.log('稍后再投', error.reason, error.retryAfter)
  } else if (error instanceof CallDeadlineExceeded) {
    console.log('超过截止时间', error.callId)
  } else if (error instanceof GodwitError) {
    console.log(error.name, error.statusCode, error.code, error.callId, error.attempts)
  } else {
    throw error
  }
}
```

| 类 | 何时抛出 |
| --- | --- |
| `GatewayUnavailableError` | 网关当前没有可用来源；`reason` 说明原因，`retryAfter` 为建议等待的秒数 |
| `CallDeadlineExceeded` | 网关在截止时间放弃了调用 |
| `ResultInvalidError` | 上游有回答，但网关判定结果不可用 |
| `GatewayInternalError` | 网关内部错误 |
| `AuthenticationError`、`PermissionDeniedError` | 401、403 |
| `RequestRejectedError` | 请求被拒绝，含未跟随的重定向 |
| `ModelNotFoundError`、`ProjectFullError`、`BudgetExceededError` | `RequestRejectedError` 的子类：模型不存在；项目排队已满；调用所属的团队额度已达上限。后两者可看 `retryAfter` |
| `AdminError` | 管理接口的错误回答，`code` 为原因码 |
| `GodwitTransportError` | 没有收到完整回答，或回答无法解压；调用结果未知，可能已计费 |
| `ResponseFormatError` | 2xx 回答不是 JSON，或缺少必需字段、类型不符 |
| `GodwitError` | 网关给出了此版本不认识的结局，不要当作可以重试 |

模型没有参考价而被额度拒绝时抛 `PermissionDeniedError`，`code` 为 `model_unpriced`；额度的计数无法写入而被拒绝时抛 `GatewayUnavailableError`，`code` 与 `reason` 为 `budget_log_unwritable`。

公共字段为 `statusCode`、`outcome`、`code`、`callId`、`bodyText`、`reason`、`retryAfter` 与 `attempts`，没有值时为 `undefined`，`bodyText` 为空字符串。`retryAfter` 为 0 与 `undefined` 含义不同：前者是网关说可以立即再来，后者是没有给出。

`bodyText` 保留回答体的首尾，最多 2048 个字符。SDK 从错误的文字字段中去掉它知道的密钥（`apiKey`、`adminToken`，以及管理请求里的 `credential` 与 `proxy`），包括 JSON 转义与 URL 编码的写法。其他编码方式和只回显一部分的密钥不保证去掉，写入日志前仍要按自己的要求处理。

## 传输失败的重试

没有收到完整 HTTP 回答时（连接失败、中途断开、超时），SDK 把同一请求再发往同一地址。只用于 `chat`、`systemone` 与管理接口的读取；管理接口的写操作不重试。收到完整回答就不再重试，不论状态码，429 与 503 也一样，因为网关已经替你重试过。

- 第 k 次重试之前等待 `min(2^k, 30) × (0.5 + r)` 秒，`r` 为 [0, 1) 上的随机数。
- 设置了 `deadlineSeconds` 时，剩余时间不够等待就不再重试；重试的截止头改为剩余秒数。整次调用最多在本地等待 `deadlineSeconds` 加 30 秒。
- 每次重试以 `process.emitWarning` 发出一条 `GodwitRetryWarning`，例如 `chat attempt 1 of 3 failed with ECONNRESET; retrying in 1.500 s`，不含地址、密钥与内容。Node 默认把它写到标准错误，也可以用 `process.on('warning', …)` 接收。

断开的那次调用可能已在网关上完成并计费，重试是一次新的调用。不要在 SDK 之外再包一层立即重试。

### 与 OpenAI SDK 一起用

用 OpenAI 官方 SDK 直接连接网关时，关掉它自己的重试，否则会与网关的重试相乘；同时把超时调到足够长：

```ts
const openai = new OpenAI({
  baseURL: 'http://127.0.0.1:8317/v1',
  apiKey: process.env.GODWIT_API_KEY,
  maxRetries: 0,
  timeout: 30 * 60 * 1000,
  defaultHeaders: { 'X-Godwit-Project': 'example-project' },
})
```

## 传输

内置传输使用 `node:http` 与 `node:https`，复用连接，支持 gzip、deflate 与 brotli。连接与写入的超时为 10 秒，管理接口连续 150 秒没有数据即超时。

模型调用没有设置 `deadlineSeconds` 时不设读取超时。Node 自带的 `fetch` 在 300 秒没有响应头时放弃，慢的模型调用会因此失败，重发又会再次计费，所以 SDK 不用它。批处理建议总是设置 `deadlineSeconds`。

`fetch` 参数可以换成自己的实现，例如测试桩。SDK 照常检查状态、重试与取消，但连接、代理和超时由它自己决定；传入 Node 自带的 `fetch` 就会受到 300 秒的限制。它必须接受 `redirect: 'manual'`，并在回答中断时让读取回答体的过程抛出错误。

## 管理接口

```ts
const { admin } = new Godwit({
  baseUrl: 'http://127.0.0.1:8317',
  adminToken: process.env.GODWIT_ADMIN_TOKEN,
})

const { accounts } = await admin.accounts()
const failed = await admin.calls({ period: 'last:24h', outcome: 'exhausted', limit: 20 })
const restored = await admin.restore('example')
console.log(accounts.length, failed.total, restored.result, restored.restored)
```

路由、参数、回答结构与原因码见[管理契约](../../api/admin/openapi.yaml)。每个方法返回网关的回答，字段名不变：

| 方法 | 路由（省略 `/admin/v1`） |
| --- | --- |
| `accounts()`、`account(id)` | GET `/accounts`、`/accounts/{id}` |
| `createAccount(account, definition, { preset? })` | POST `/accounts/create` |
| `updateAccount(account, patch)` | POST `/accounts/update`；对象合并，数组替换，`null` 删除 |
| `deleteAccount(account)` | POST `/accounts/delete` |
| `clearCooldown(account)`、`resetBreaker(account)`、`restore(account)`、`refreshModels(account)` | POST `/accounts/clear-cooldown`、`/accounts/reset-breaker`、`/accounts/restore`、`/accounts/refresh-models` |
| `presets()` | GET `/presets` |
| `calls(filters?)`、`callsStats(filters?)`、`call(id)` | GET `/calls`、`/calls/stats`、`/calls/{id}` |
| `events(filters?)`、`event(id)` | GET `/events`、`/events/{id}` |
| `counters()`、`status()`、`config()`、`plugins()`、`pricing()`、`capabilities()` | GET 同名路由 |
| `myTokens()`、`revokeMyToken(id)` | GET `/my/tokens`、POST `/my/tokens/revoke` |
| `reload()` | POST `/reload` |
| `codexLoginStart(account, login?)`、`codexLoginRelogin(account)` | POST `/codex/login/start`、`/codex/login/relogin` |
| `codexLoginStatus(session)`、`codexLoginCancel(session)` | POST `/codex/login/status`、`/codex/login/cancel` |
| `codexLoginWait(session, { intervalSeconds? })` | 每隔 5 秒查询一次，直到登录结束 |

调用、统计与项目汇总里的 `*_cost_micros` 是整数，单位为记账货币 `currency` 的百万分之一；换算成 `display_currency` 时乘以字符串 `display_rate`，没有金额时为 `null`。网关未启用计价时，`pricing()` 抛 `AdminError`，`code` 为 `pricing_unavailable`。

`pricing()` 的 `price_origin` 与 `list_price_origin` 说明价格写在配置文件（`config`）还是控制台（`store`）；`overrides` 列出控制台里的全部设置，其中的价格按保存时的货币给出，计价插件不支持网页设置时为 `null`；`account_rates` 列出各账号的官方价倍率。

`resetBreaker(account)` 让熔断中的账号由下一次调用试一次，那次调用成功后熔断才关闭；`reset` 为 `false` 表示当时没有开路，什么都没有改变。

每个方法的最后一个参数都是可选的 `options`，可放 `signal`。初始化、登录控制台、创建管理令牌、新建与启用用户、改角色、重置密码，以及新建、派生、轮换调用方 key 和改它的权限，新建、修改、删除与重置团队额度，改价与查看实时流量，只能在浏览器里进行，SDK 不提供。

### 团队

管理员管理用户、组、项目与网关保存的调用方 key；`capabilities()` 的 `features.team` 说明网关是否启用了团队功能。

| 方法 | 路由（省略 `/admin/v1`） |
| --- | --- |
| `teamUsers()`、`teamUser(id)` | GET `/users`、`/users/{id}` |
| `disableUser(id)`、`changeUserAccess(id, changes)` | POST `/users/disable`、`/users/access` |
| `teamGroups()`、`teamGroup(name)` | GET `/groups`、`/groups/{name}` |
| `createGroup(name, settings?)`、`updateGroup(name, changes)`、`deleteGroup(name)` | POST `/groups/create`、`/groups/update`、`/groups/delete` |
| `teamProjects()`、`teamProject(name)` | GET `/projects`、`/projects/{name}` |
| `createProject(name, settings?)`、`updateProject(name, changes)`、`deleteProject(name)` | POST `/projects/create`、`/projects/update`、`/projects/delete` |
| `grantProjectMember(userId, project)`、`revokeProjectMember(userId, project)` | POST `/projects/members/grant`、`/projects/members/revoke` |
| `teamKeys({ owner?, include_archived? })`、`teamKey(id)`、`disableKey(id)` | GET `/keys`、`/keys/{id}`，POST `/keys/disable` |
| `budgets()` | GET `/budgets` |

```ts
await admin.createProject('lab/eval', { deadline: '90s', max_concurrency: 2 })
await admin.updateProject('lab/eval', { deadline: null, queue_limit: 10 })
```

`updateProject`、`updateGroup` 与 `changeUserAccess` 只改写出的字段：不写或写 `undefined` 保持原值，`null` 清除可为空的设置，列表整体替换。没有任何改动时在发送前以 `TypeError` 拒绝。名称里的 `/` 由 SDK 转义，照原样传入即可。停用用户会永久撤销其全部令牌与 key；停用 key 不可撤销，由它派生的 key 一并停用。

### 本人

普通成员与管理员都可以用自己的令牌查看本人的来源、项目、调用与 key：

| 方法 | 路由（省略 `/admin/v1`） |
| --- | --- |
| `mySources()`、`myProjects()`、`myProject(name)` | GET `/my/sources`、`/my/projects`、`/my/projects/{name}` |
| `myCalls(filters?)`、`myCallsStats(filters?)`、`myCall(id)` | GET `/my/calls`、`/my/calls/stats`、`/my/calls/{id}` |
| `myKeys({ include_archived? })`、`myKey(id)`、`disableMyKey(id)` | GET `/my/keys`、`/my/keys/{id}`，POST `/my/keys/disable` |
| `myBudgets()` | GET `/my/budgets`；`own` 为本人与本人 Key 的额度，`shared` 为整个网关或本人可用项目的共用额度，其中的用量是全体共用者的合计 |

额度的 `cap`、`used`、`reserved` 与 `estimated` 按 `metric` 计：`list_cost` 是 `cap_currency` 的百万分之一，`tokens` 是加权后的标准 token，`requests` 是调用次数。`token_weights` 的权重是十进制字符串。

### 判断结果

**HTTP 200 不代表操作成功。** 用下列派生属性判断；它们不可枚举，不会出现在 `JSON.stringify` 的结果里：

| 属性 | 含义 |
| --- | --- |
| `restore()` 的 `restored` | 仅当 `result` 为 `restored` 时为真。`uncertain` 表示可能已经生效，先核实再决定是否重试 |
| `reload()` 的 `ok`、`skipped` | 所有来源都已应用且没有监视错误；被跳过的来源。增删改账号的回答里 `reload` 也带这两个属性 |
| `revokeMyToken()` 的 `revoked` | 仅当 `result` 为 `revoked` 时为真 |
| `codexLoginStatus()` 等的 `terminal` | 状态不是 `pending` 或 `writing` 时为真 |

新版网关增加的字段和枚举值原样返回，不算错误；判断枚举值时请留出“其他”分支。`ADMIN_REASON_CODES` 列出此版本契约里的全部原因码，`AdminError.code` 可能是其中没有的新值。

```ts
const started = await admin.codexLoginStart('example', { models: ['example-model'] })
console.log(started.verification_url, started.user_code)
const login = await admin.codexLoginWait(started.session)
console.log(login.status, login.error)
```

## 开发

```sh
make -C sdk/js check   # 安装锁定的开发依赖、核对生成代码、类型检查、lint、构建与测试
make -C sdk/js gen     # 管理契约变化后重新生成 src/generated
make -C sdk/js build
```

需要 Node.js 22.12、npm 10.9 与 `go.mod` 要求的 Go 工具链；`GO=…` 可指定 Go 命令。测试回放[管理接口的共用用例](../../api/admin/cases/)与[共用行为场景](../../api/sdk/README.md)，并在临时目录里启动当前源码构建的网关，全部只访问 127.0.0.1。加 `REPORT=/绝对路径/js.json` 时另写一份对账报告，由 `tools/sdkparity` 与契约逐项比对。
