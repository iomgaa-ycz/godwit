# 部署 Godwit

## 二进制与版本

Go 版本以仓库 `go.mod` 为准。普通构建的版本为 `dev`；交付二进制时显式注入版本，不需要修改源码：

```sh
CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=0.1.0" -o bin/godwit ./cmd/godwit
bin/godwit version
```

通过 `serve -config` 指定配置，`-log-level` 可取 `debug`、`info`、`warn`、`error`，默认 `info`。运行日志以 JSON 写到 stderr：先进内存队列，再由单独的协程写出，stderr 写不动时不拖住调用，队列满时丢弃新到的行。同一等级、同一消息的 Info 及以上日志每分钟只保留前 10 行，其余在这一分钟结束后汇成一行 `log lines suppressed: the same message came more often than the log keeps`（属性 `message`、`suppressed`）。两种丢弃都计入 `GET /admin/v1/counters` 的 `log` 槽（`lines_dropped`、`lines_sampled`），队列丢弃在 stderr 恢复后另有一行 `log lines were dropped: the log output fell behind the gateway`。进程退出时最多等 5 秒写完队列。不要把私有配置或凭据加入构建上下文、Git 或公开日志。

## 配置、账号与状态

下面是一种独立于源码目录的布局。启动前创建所有目录，并只让运行用户读写私有数据：

```text
/srv/godwit/config/config.yaml
/srv/godwit/data/accounts/example.json
/srv/godwit/data/state/
/srv/godwit/data/ledger/
/srv/godwit/data/pricing/
/srv/godwit/data/budgets/
```

`data_dir` 与其 `accounts/` 子目录都必须事先存在且可读，账号目录还须对 Godwit 进程可写；每个小写 `.json` 文件代表一个账号，文件名去掉后缀就是账号 ID。点文件和非账号条目不作为账号。可以先启动服务，随后经管理接口或命令行添加账号：目录中没有账号文件时照常启动并记录 `no accounts loaded` Warn；模型调用返回 404，错误原因码为 `model_not_found`，管理账号列表为空。有账号处于自动模型的「服务集未定」期间，未知模型改以 503 `no_sources` 结束，见下文「模型自动发现与自动模型」。账号目录不存在或不可读、任一账号文件无效（包括适配器拒绝其设置）仍拒绝启动。状态存储插件的 `dir` 是另一个显式配置值，不会自动跟随 `data_dir`，也必须事先存在。所有相对路径相对于进程工作目录；建议使用绝对路径。

从根目录 `config.example.yaml` 复制配置到私有目录，调整：

- `listen`：例如 `127.0.0.1:8317`；写 `:8317` 会监听全部接口。
- `data_dir`：例如 `/srv/godwit/data`。
- `plugins`：必须有入站、对应调用类型、鉴权及所需上游插件；默认还要求状态存储。
- `file` 插件的 `config.dir`：例如 `/srv/godwit/data/state`。
- `static-keys` 的 `config.keys`：每个调用方独立的 key 与项目授权。

调用方 key 由部署者生成并填入私有配置，它用于认证调用方，不是上游账号凭据。下面所有尖括号内容均为占位符：

```yaml
- id: static-keys
  config:
    keys:
      - id: example-caller
        key: "<随机调用方 key>"
        projects: [example-project]
```

`projects` 里的项目名不能是 `none`，也不能以 `~` 开头：`none` 保留给没有项目的调用，以 `~` 开头的名字保留给将来的个人项目。出现这两类项目名时服务拒绝启动；热加载时整次加载被拒绝，服务继续按旧配置运行。对由 `static-keys` 识别并判定的 key，`X-Godwit-Project` 为单个 `none` 或以 `~` 开头的值时返回 403 `project_not_allowed`；未被 `static-keys` 识别的 key 沿用既有鉴权顺序，后续鉴权插件可以放行或自行拒绝，无人判定则返回 401。由 `static-keys` 判定的被拒调用中，头为 `none` 的调用记录里，声明项目（`X-Godwit-Project` 声明的值）为空；头为 `~` 开头或其它值的被拒调用照常记录。这两个值区分大小写，`None` 不受限。

`static-keys` 还认 `no_project`：可写在 `keys` 旁作为所有 key 的缺省，也可写在单把 key 里覆盖缺省；取值 `allow`（不写时）或 `reject`。有效值为 `reject` 的 key 不带 `X-Godwit-Project` 调用时回答 400，原因码 `project_required`，`/v1/models` 同样如此。写 `null`、空串、`personal` 或其他值时插件启用失败。`projects` 为空又是 `reject` 的 key 会拒绝全部调用，启用时有一条告警。

主配置的 `projects:` 按项目名给出默认失败模式 `policy` 与截止时间 `deadline`（写法同失败模式表：时长、`none` 或 `0s`）。报了该项目、没带 `X-Godwit-Policy` 的调用先用项目的 `policy`，再用模型的，最后用 `standard`；没带 `X-Godwit-Deadline` 时先用项目的 `deadline`，再用失败模式表的，最后用调用类型默认。项目的 `policy` 必须是已定义的失败模式，否则启动失败、热载整次被拒；项目默认不在模型的 `policies` 里时调用回答 400 `policy_not_allowed`，启动与热载时有告警。项目名区分大小写，不能是 `none`，不能以 `~` 开头，不能有首尾空白；显式 null 加载失败。不在 `projects:` 里的项目照常可用。调用持有项目时，回答带 `X-Godwit-Project`。

项目还可写 `models`：该项目能用的模型名单，按模型名比较、不分大小写；不写表示不限。写了 `models` 的项目，调用名单外的模型回答 403 `model_not_allowed`，网关上没有的模型也是如此；回退只用名单内的模型，名单外的回退模型不会被尝试，额度恢复与 404 `model_not_found` 判定也只看名单内的模型。名单为空、有空名字或两个名字只差大小写或首尾空白时加载失败；项目同时写了 `policy`，而名单中某个模型的 `policies` 不含它时，启动失败、热载整次被拒。名单中没有账号服务的模型，以及名单内模型配置的、不在名单里的回退模型，启动与热载时各有一条告警。

项目还可写 `max_concurrency`（0～1000）、`queue_limit`（0～10000）与 `queue_wait`（整秒，0～3600），都是整数，0 或不写为不限；`queue_limit`、`queue_wait` 非零时 `max_concurrency` 必须大于 0，否则加载失败。报了该项目的调用在缓存查找之后、选账号之前申请项目位：在途数达到 `max_concurrency` 时按到达顺序排队，队长达到 `queue_limit` 或排队超过 `queue_wait` 时回答 429 `project_full`，带 `Retry-After: 1`；排队超过 15 秒、保活已提交 200 时改为流内错误。`on_full: wait` 的模式（如 `experiment`）不受 `queue_limit` 与 `queue_wait` 约束，但计入队长。BYOK 调用与缓存命中不占项目位；调用在等账号时继续占着项目位。热加载后三个限额立即作用于之后到门的调用：调大立即放行排队者，调小不收回已发的位，删除上限放行全部排队者。项目排队记为等待阶段 `project`，在途阶段为 `queued`，计入 `status.queued`。

项目还可写 `accounts`：该项目能用的账号 ID 名单（账号文件名去掉后缀），逐字节比较、区分大小写；不写表示不限。写了 `accounts` 的项目，调用只从名单内的账号中选源：名单外的账号对它不存在，不产生尝试、跳过记录与额度恢复询问，不参与 `Retry-After`、粘滞、满载让位与熔断半开探测；回退模型上同样只用名单内的账号；名单内没有账号服务请求模型及其回退时回答 404 `model_not_found`；停滞判定只看名单内账号上的成功。名单只约束写它的项目，别的项目和不报项目的调用照样能用这些账号。BYOK 调用不受名单约束。缓存命中的调用不选号，名单只在此前的 404 判定中起作用：名单内没有账号服务请求模型及其回退时，即使缓存里有回答也回答 404。热载改了名单后，新名单作用于之后到达的调用，已在途的调用沿用开始时的名单。名单为空、有空 ID 或同一 ID 写了两次时加载失败；名单里的 ID 此刻没有对应账号只在启动与热载后各记一条告警，之后用同一 ID 建号即自动生效。weighted 策略为写了名单的项目单独维护一组轮转，没写名单的调用仍共用模型的轮转。

不要在已有 `plugins` 列表之外另加一份顶层列表。一个普通 OpenAI 兼容账号的私有 JSON 形状如下：

```json
{
  "adapter": "openai-compat",
  "models": [{"name": "provider-model", "alias": "example-model"}],
  "credential": "<上游凭据>",
  "settings": {"base_url": "https://api.example.com/v1"},
  "max_concurrency": 4,
  "queue_limit": 16,
  "queue_wait": 60,
  "max_rpm": 30
}
```

`base_url` 是部署者指定的真实上游地址，上例域名仅为占位符。各适配器的设置不同；Chat 经 Messages 或 Responses 上游需要对应翻译插件。System One 需要 `typesafe-systemone` 入站、`systemone` 调用类型和 `typesafe` 上游插件。账号凭据、代理配置、登录令牌和状态均留在私有运行目录中。

默认配置 `allow_memory_only_state: false`，用于跨重启保存冷却、额度窗口和会话粘滞。账号表为空时仍读取已有状态并跳过未知账号，但不保存状态（包括停机保存），保留状态文件原内容；再次有账号后恢复正常保存。若有意采用内存状态，移除 `file` 插件并设置 `allow_memory_only_state: true`；重启后会失去这些状态。不要让两个进程共享同一个状态目录或订阅登录令牌目录。

## 流看门狗时长

账号文件可写两个可选顶层字段（与适配器无关，不放在 `settings` 中，与 `max_concurrency` 等准入字段并列）：`first_event_wait` 是首进展等待，`event_gap_wait` 是进展间等待，单位为秒，取值为 `1` 到 `3600` 的整数。省略或显式 `null` 表示未设，该层沿用调用类型给出的默认值（Chat 为首进展 240 秒、进展间 15 秒）。`0`、负数、非整数、字符串、布尔、对象、数组和大于 `3600` 的值都被拒绝；账号层不能关闭看门狗。调用类型本来不启用的那一层，账号写了也不会启用。模板账号可以写这两个字段。

校验失败时启动失败、热加载拒绝该文件，管理接口写入返回 400 `invalid_account`，`message` 为 `first_event_wait: invalid` 或 `event_gap_wait: invalid`；两个字段同时非法时报 `first_event_wait: invalid`。`accounts/update` 的 patch 以 `null` 删除已写的字段。

这两个字段是使用参数：仅修改它们的热加载不升代，不清冷却、额度、熔断，也不改变模型发现身份；热改从之后开始的一轮选号起生效，本轮已选出的候选与已开始的尝试（包括它的空回复再问与续写）保留原值。看门狗到期时的日志 `stream watchdog expired` 的 `wait` 字段是该尝试采用的等待时长。

自建上游在生成中途会停顿十几秒以上时，只放宽该账号的进展间等待，例如（地址为占位符）：

```json
{
  "adapter": "openai-compat",
  "models": ["example-model"],
  "credential": "<上游凭据>",
  "settings": {"base_url": "https://llm.internal.example/v1"},
  "event_gap_wait": 120
}
```

## 账号熔断与上游整体中断

一个账号接连失败，或近期失败率过高时会熔断：停用 60 秒，之后由下一个轮到它的调用去试；仍失败就拉长停用时间（连续失败开路时依次为 60、120、240、300 秒，失败率过高开路时从 120 秒起，最长 300 秒）。其间调用换用同模型的其他账号。

一次调用此刻没有任何可用账号时（全部熔断、熔断与限流混杂，或只有一个账号），其中熔断的账号提前到开路后 15 秒就可以再试。每个账号每 15 秒至多试一次，由真实调用承担，网关不另发探测请求；提前的尝试失败，不会让停用时间加长。因此上游或网络整体中断再恢复后，一般十几秒内就有账号恢复服务，不必重启；正在退避的 `experiment` 调用可能再晚一些，它的重试退避最长 30 秒。

上述因熔断而没有可用账号时（池中存在熔断账号、提前后等待不超过 15 秒），调用是等待还是立即失败看它生效的失败模式参数 `round_wait_max`：本轮所需等待超过上限即立即回答 503，否则等到可以再试时继续（仍受截止时间约束）。所有账号都处于更长的限流冷却时，仍按实际冷却时长与 `round_wait_max` 比较；账号并发与队列都满时由 `on_full` 决定。

| `round_wait_max` | 内置模式 | 因熔断无可用账号时的表现 |
| --- | --- | --- |
| 不小于 15 秒 | `standard`（30 秒）、`experiment`（30 分钟） | 等到可以再试时继续，仍受截止时间约束 |
| 小于 15 秒 | `online`（8 秒） | 还要等的时间超过上限就立即回答 503，由熔断给出的 `Retry-After` 至多 15 秒 |

`policies` 里自定义的模式同样按这个值比较。

确认上游已经恢复、不想再等时，可以手动解除一个账号的熔断：

```sh
bin/godwit accounts reset-breaker example
```

停用随即结束，重开计数清零，下一个轮到这个账号的调用会先试它：成功才关闭熔断，失败则重新停用 60 秒。回答里的 `reset` 为 `false` 表示没有可解除的熔断，账号没有熔断，或者已有调用正在试。HTTP 200 只说明操作完成，不说明账号已经恢复，命令行在 HTTP 200 时均以 0 退出。限流与额度造成的冷却不受影响，用 `accounts clear-cooldown` 解除。

在控制台「模型与账号」的账号表里，正在熔断的账号旁边有「解除熔断」按钮，效果相同。

## 模型自动发现与自动模型

账号文件可写两个可选顶层字段（与适配器无关，不放在 `settings` 中）：`auto_models`（布尔，缺省 `false`）为 `true` 时以发现的列表补充该账号所服务的模型；`exclude_models`（字符串数组，缺省空）是排除模式，只作用于发现的名字。显式 `null` 等同省略；空数组在允许写这两个字段的账号上等同省略，模板账号写这两个字段（含空数组）一律被拒。

校验规则：`auto_models` 为 `false` 时 `models` 必须非空且 `exclude_models` 必须省略或为空；为 `true` 时 `models` 可省略或为空数组；模板账号不得写这两个字段；`auto_models` 为 `true` 的账号其适配器必须能列出模型；`exclude_models` 每一项非空、无首尾空白、不逐字节重复，`re:` 开头的项其后正则非空且可编译。任一条不满足时启动失败、热加载拒绝该文件，管理接口写入返回 400 `invalid_account`，`message` 为字段路径与规则类别（`models: required`、`exclude_models: requires auto_models`、`auto_models: forbidden for template`、`exclude_models: forbidden for template`、`auto_models: unsupported by adapter`、`exclude_models: invalid`）。五条规则在三条路径上同样执行，适配器能否列出模型在写入时按当前插件集合核对。

排除模式：以 `re:` 开头的项其后是 Go `regexp`（RE2），编译为 `(?i)^(?:<表达式>)$`；其他项是 glob，`*` 匹配任意一段字符（可为空、可含 `/`），必须匹配整个名字且不区分大小写。名字匹配任意一项即被排除。

发现目录是 `<data_dir>/discovery`，由部署者创建，Godwit 不创建它。目录不存在时好列表只保存在内存中，启动时记一条 Info，重启后需要重新发现；存在时规范化后使用，不加锁、不写探针；规范化失败时记 Warn 与计数，只在内存中，进程照常启动。是否使用该目录只在启动时决定。每个账号一个 `<账号ID>.json`，权限 0600，原子写出。

内置的 `openai-compat`、`anthropic`、`typesafe`、`codex` 适配器都能列出模型，其非模板账号参与发现：进程启动后立即发现一次；开启 `auto_models` 的账号按 60 分钟（±10%）刷新，失败后按 1 分钟（没有好列表）或 15 分钟（已有好列表）重试；未开启自动模型的账号每个列表身份每进程只后台发现一次，列表身份随适配器、凭据版本或 `settings` 内容改变时重新发现。后台同时最多 4 个拉取，每次 15 秒截止。拉取不占并发槽位、不占 RPM 预约、不计健康 EMA 与熔断、不产生冷却。凭据锁生效中的账号不参与后台发现；`refresh-models` 手动刷新不受凭据锁限制，也不占后台的 4 个名额。

已开启 `auto_models` 的账号（模板账号不能开启）在以下五条同时成立时服务集未定：适配器能列出模型、不在凭据锁中、当前列表身份下没有好列表、已结束的发现少于 3 次、当前列表身份开始不足 5 分钟。期间未知模型不回答 404 `model_not_found`，而是照现有流程以 503 `no_sources` 结束；服务集未定或已定都不改变账号此刻服务的模型。

## 编码 agent 入口

内置入站 `anthropic-messages` 服务 `POST /v1/messages`（Anthropic Messages），供 Claude Code 等 Messages 客户端接入。它要在 `plugins:` 中列出才启用，不接受配置，另需 `chat` 调用类型插件与 `anthropic` 适配器。路由只按路径匹配，查询串（如 Claude Code 带的 `?beta=true`）不影响；`/v1/messages/count_tokens` 等其他路径回答 404。

内置入站 `openai-responses` 服务 `POST /v1/responses`（OpenAI Responses），供 Codex 等 Responses 客户端接入。它要在 `plugins:` 中列出才启用，不接受配置，另需 `chat` 调用类型插件与 `codex` 适配器。路由只按路径匹配，查询串不影响；`/v1/responses/compact`、`/v1/responses/{id}`、`/v1/responses/{id}/cancel` 等其他路径与 `GET` 请求回答 404，不提供 WebSocket。

编码 agent 入口共同的规则：

- 账号：入口只用同协议的账号，不经翻译：请求体除模型名与各小节列出的改写外原样转发，上游回答原样转发。各入口用哪个适配器的账号，写在对应小节的“账号”一条。一个模型只由别的适配器的账号服务时，或项目的 `accounts` 名单只列了这类账号时，调用回答 404 `model_not_found`，这些账号不被调用。模型列表按 Chat 入口能否用上计算，列表里有的名字，这个入口不一定能调。BYOK key 经这个入口时只用该模型的第一个模板账号，不看协议：第一个模板须为对应协议的账号，否则调用回答 503，即使后面还有对应协议的模板；小节另有写明的，以小节为准。
- 治理：冷却、熔断、准入排队、RPM、额度、粘滞、截止、失败模式、停滞与项目设置照常生效，与 Chat 入口读写同一份账号状态。
- 请求体：顶层同一个键出现两次以上时回答 400，不发给上游。
- 错误：上游以请求错误（如 400）结束的调用，状态码与正文原样转回；其余错误由 Godwit 按入口协议的官方形状写出，原因码的位置写在对应小节的“错误”一条。
- 保活：流式调用 15 秒内没有输出时以 200 开始回答并写 `: keepalive`，之后的错误写在流内；非流式调用不写保活，上游的请求错误照原状态码与正文到达。
- 思考扣留：首个正文之前的思考按内核缺省扣住（最多 4 分钟或 1 MiB），这段时间客户端只收到保活，看不到思考输出。
- 粘滞：入口不给回合信息，`affinity: turn` 在这里等同不粘；缺省的 `auto` 照常按缓存量粘滞。

### Claude Code

- 接入：`ANTHROPIC_BASE_URL` 指向 Godwit 的模型监听地址（不带 `/v1`）；调用方 key 写在 `ANTHROPIC_API_KEY`（发 `x-api-key`）或 `ANTHROPIC_AUTH_TOKEN`（发 `Authorization: Bearer`）。
- 报项目：`ANTHROPIC_CUSTOM_HEADERS="X-Godwit-Project: <项目>"`，格式为 `Name: value`，多个头用换行分隔。带不了自定义头的客户端只能用 `no_project: allow` 的 key。
- 账号：Messages 入口只用 `anthropic` 适配器的账号。要让 Claude Code 用上 GLM、MiniMax、Kimi、DeepSeek 等的额度，另加一个 `adapter: anthropic`、`base_url` 指向该厂商 Anthropic 兼容端点的账号（示例配置 `anthropic` 一段，`auth_header`）。
- 错误：由 Godwit 写出的错误，原因码在 `error.details.error_code`。
- 请求体改写：发往上游前，`model` 换成账号的上游模型名，`stream` 改为 `true`，非流式调用的回答由 Godwit 从上游的流拼成一条 Message。上游模型是 Claude 系列时，按型号改写该型号不接受的 `thinking` 关闭写法，删去该型号拒收的 `temperature`、`top_p`、`top_k`。调用方以 `Anthropic-` 开头的请求头（凭据头除外）转发给上游，`anthropic-beta` 里以 `oauth-` 开头的值不转发。
- 失败模式：交互使用选 standard 或 online：在 `ANTHROPIC_CUSTOM_HEADERS` 里另起一行写 `X-Godwit-Policy: online`，或给项目设默认模式。standard 下的自愈是实测的；online 对上游 400 不重试，自愈由参数表推出，没有实测。experiment 下上游 400 要重试满 15 次才转回，Claude Code 的自愈（beta、思考签名、`effort`、`context_management` 被拒后改掉重发）缺省不会触发，被拒的值会留在之后每个请求里。一定要用 experiment 时设 `API_TIMEOUT_MS`，值要大于重试满 15 次的时长：900000 是按缺省退避、上游即刻回 400 测出的，自愈约 10 分钟；上游回 400 慢或调大了退避，要相应加大；它同时放宽 Claude Code 其余请求的超时。设了 `CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK` 时，15 秒后才到的 400 在任何模式下都不自愈。
- 空闲计时：Claude Code 的事件级看门狗缺省 300 秒，保活字节只能有限地推迟它，15 秒一次保活时，只有保活的流约 12.5 分钟后中止；experiment 用户用 `CLAUDE_STREAM_IDLE_TIMEOUT_MS` 调大（最多 30 分钟）。字节级看门狗被保活字节重置，不受影响。
- 重试：Godwit 的 `Retry-After` 超过 60 秒时，Claude Code 不再自动重试；无人值守的长任务设 `CLAUDE_CODE_RETRY_WATCHDOG=1`。Godwit 不转发 `x-should-retry` 与 `anthropic-ratelimit-unified-*`。
- `count_tokens`：回答 404，Claude Code 退回按字符估算，`/context` 显示的是估算值。

### Codex

- 接入：在 `~/.codex/config.toml` 加一个提供方并选用它。`base_url` 指向 Godwit 模型监听地址的 `/v1`；调用方 key 放在 `env_key` 所指的环境变量里，Codex 以 `Authorization: Bearer` 发送。

  ```toml
  model_provider = "godwit"

  [model_providers.godwit]
  name = "Godwit"
  base_url = "http://127.0.0.1:8317/v1"
  env_key = "GODWIT_API_KEY"
  http_headers = { "X-Godwit-Project" = "<项目>" }
  ```

- 报项目：`http_headers = { "X-Godwit-Project" = "<项目>" }`，或 `env_http_headers = { "X-Godwit-Project" = "<环境变量名>" }` 从环境变量取值。带不了自定义头的客户端只能用 `no_project: allow` 的 key。
- 账号：Responses 入口只用 `codex` 适配器的账号（ChatGPT 登录），OpenAI API key 的账号不能服务这个入口。`codex` 账号不接受调用方的上游 key，BYOK 经这个入口总是失败：第一个模板是 `codex` 账号时回答 400，否则回答 503。
- 错误：由 Godwit 写出的错误，原因码在 `error.code`，流内在 `response.error.code`。
- 空闲计时：保活注释不重置 Codex 的空闲计时，上游 5 分钟没有事件时 Codex 中止这次流。experiment 用户用 `model_providers.<id>.stream_idle_timeout_ms` 调大（缺省 300000）。
- 会话字段：Godwit 不保存回答。`previous_response_id`（非空字符串）、`conversation`（非 null）、`background: true` 回答 400 `unsupported_parameter`，每次请求要带完整上下文；空字符串、null 与 `background: false` 照常受理。Codex 经 HTTP 不发这些字段。
- 请求体改写：发往上游前，`model` 换成账号的上游模型名，`store` 改为 `false`，`stream` 改为 `true`，`instructions` 缺失或为 null 时写空字符串，不注入 Codex 官方提示词，账号的 `instructions` 设置不用于这个入口。删去 `max_output_tokens`、`max_completion_tokens`、`temperature`、`top_p`、`user`、`safety_identifier`、`prompt_cache_options`、`prompt_cache_retention`、`truncation`、`context_management`，这些设置不生效。`stream_options` 只留 `reasoning_summary_delivery`；`service_tier` 只留 `priority` 与 `ultrafast`；`web_search_preview` 工具改为 `web_search`；`input` 为字符串时改为一条 user 消息，删去 `item_reference` 条目与条目的 `id`（没有 `call_id` 的工具输出保留），`role: system` 改为 `developer`，空白的工具参数改为 `{}`，内容里的 `prompt_cache_breakpoint` 删去。没给 `prompt_cache_key` 时由 Godwit 生成；上游的 `session-id` 取它。调用方的请求头不转发。
- 非流式回答：取上游最后一个 `response.completed` 或 `response.incomplete` 帧里的 `response`。其中 `output` 缺失、不是数组或为空，而流里有 `response.output_item.done` 时，用这些条目按 `output_index` 补上 `output`（ChatGPT 后台的结束帧不列条目）。流式回答逐帧原样转发，结束帧不补。
- 加密推理：`reasoning.encrypted_content` 随 `input` 原样发回上游。换了账号时能否解密不受 Godwit 控制，上游拒收时它的 400 原样转回。

## 调用方模型列表

宿主在模型监听上保留 `GET /v1/models`（列出此刻可路由到的模型；报了项目时，按该项目的默认失败模式去掉调用会被拒的模型，并按它判断是否展开回退；项目写了 `models` 时只列名单内的模型，回退只看名单内的模型，名单外的模型检索回答 404；项目写了 `accounts` 时，不带上游 key 的列表只算名单内账号服务的模型）与 `GET /v1/models/{id}`（检索一个模型，未命中回答 404 `model_not_found`）。回答形状为 `{"object":"list","data":[{"id","object":"model","created":0,"owned_by":"godwit"}],"has_more":false,"first_id","last_id"}`；`data` 为空时不写 `first_id` 与 `last_id`；不分页，查询参数被忽略。列表只读内存，不访问上游；鉴权与调用逐字节一致，错误由 Chat 入站的 `WriteOutcome` 写出；方法不是 `GET` 时回答 405 并带 `Allow: GET`。集合中没有登记在 `POST /v1/chat/completions` 的入站时，两个路由都回答纯文本 404。插件不得在入站或 API 槽位注册 `/v1/models` 或以 `/v1/models/` 开头的路径。

## 调用历史

示例配置启用 `ledger` 插件。启动前创建 `/srv/godwit/data/ledger`，仅授予运行用户访问权限；`dir` 必填，不自动创建，也不自动跟随 `data_dir`。相对路径以启动工作目录为基准，`~` 表示当前用户主目录。该目录必须与账号目录、配置文件所在目录、状态存储目录分开，一个目录只供一个 Godwit 进程使用。锁或写入探测失败会拒绝启动或本次重新加载。

记录按本地日期追加到权限为 0600 的 `YYYY-MM-DD.jsonl`，过去日期压缩为 `.jsonl.gz`；迟到记录在下次整理时合入压缩文件。默认保留 30 个本地日期，最多每小时整理一次，整日删除且保留当天。账本不保存请求或回答内容；调用记录仍可能含项目、会话、账号标识与处理后的错误文本，应作为私有运行数据保存。写入不逐条同步磁盘，掉电可能失去末尾记录；磁盘满或权限改变会导致记录未保存，并产生失败计数及限量 Warn。

`retention_mib` 默认 0，仅按天数清理。需要限制磁盘占用时设置正整数 MiB 上限；超限从最早日期整日删除，当天文件计入用量但不会删除，因此它可能超过上限。可按每天调用数乘以单条记录大小估算容量，再以实际文件占用调整。以每秒 10 次、每条 1～2 KB 粗估，当天未压缩文件约 0.9～1.7 GB；保留量还取决于尝试次数与压缩效果。

`index_max_calls` 默认 1,150,000，限制内存中的调用摘要。账本索引由压缩块、事件投影、调用投影与每行终点组成，按真实账本实测每条约 830 字节，缺省上限约需 950 MB（存活堆），实际随尝试、等待与跳过的数量变化；部署者应按内存和查询所需时段调整。超过上限时从最旧的块（512 条）起丢弃，直到不超过上限；文件仍保留到清理期限，查询会报告实际覆盖的时间窗。账号变化与进程记录由 `index_max_events_mib` 单独限制（见下）。重启后后台重建索引，完成前查询不可用。缺省值按平时内存 1 GB 推出：空账本空闲常驻约 21 MB，每条调用摘要连同堆碎片约占 894 字节，`(1024 MB − 21 MB) ÷ 894 字节` 约 117 万条，取 115 万条，比 7 天 100 万条多约一天的量。按自己账本的每条占用与内存预算调整；调大时同时调大 `GOMEMLIMIT`（见下文）。重启后的重建按计算名额并行，100 万条在 16 核机器上约 6 秒、4 核约 14 秒。移除 `ledger` 插件后网关仍能服务，停止保存调用历史。

主配置 `records.detail_limit` 决定每条调用记录保留多少项尝试、等待与跳过明细，缺省 64，必须是 2～96 的偶数。超过上限时保留前一半与后一半，中间各项归并进有界简报，因此调用级计数仍然精确；该项可热加载，已开始的调用保留开始时的上限，非法值拒绝启动与热加载。

`max_line_mib` 默认 2，取值 1～8 的整数，写入与扫描使用同一上限。超过上限的行整条不写入，计入写入失败；磁盘上超过上限的行在重建索引时被跳过，计入跳过行数。调小后，早先合法的较大行会被跳过；调回较大值并重建索引即可重新读取，不要因此删除数据。最坏单行随 `detail_limit` 增长，保守估算下 64 约 0.96 MiB、96 约 1.34 MiB，因此 `max_line_mib: 1` 时建议 `detail_limit` 不超过 64，否则最大的记录可能被整条拒写。当生效配置不同于缺省（`max_line_mib` 不为 2 或 `index_max_mib` 不为 0）时，启用插件会记一行 Info 日志，写明生效的 `max_line_mib` 与建议的 `detail_limit` 上限；缺省配置不记这行。

`index_max_mib` 默认 0（不限），取值非负整数，与 `index_max_calls` 同时生效：先按条数裁剪，再按已压缩索引块的字节数从最旧的块丢弃，直到不超过上限。被丢弃的块自身超过上限时，每块记一次维护失败。它只统计已压缩的索引块，不含尚未打包的最新摘要，也不是进程总内存的上限。裁剪不删除磁盘记录；查询状态会报告是否裁剪过调用摘要及累计条数。

账号池事件的推导读取账本随每个调用摘要块保存的一份投影，投影与压缩块同属账本索引，同样不计入 `index_max_mib`，也不是进程总内存的上限。统计、筛选、排序、调用列表与调用详情读取账本随每块保存的另一份调用投影，同样不计入 `index_max_mib`；列表与详情只解码页里的行。常见流量下两份投影每条约 320～530 字节（事件投影约 140～210、调用投影约 190～310），账本索引常驻内存约为压缩块的 3.9～4.9 倍，缺省 115 万条上限时两份投影约多占 370～610 MB；全部调用重试且简报项全满时，两份投影约 2.2 KB/条（事件约 520 字节、调用约 1.6 KB），账本索引常驻内存约为压缩块的 8.7 倍。理论上界按 `index_max_calls` 乘以每条记录的明细上限估算：`records.detail_limit` 为 64、明细与简报全满时，两份投影合计约 38 KB/条（事件约 9 KB、调用约 29 KB），明细部分随 `detail_limit` 线性增长。内存紧张时调小 `index_max_calls`。每次调用都重试且都带简报、索引接近 100 万条时，一次推导会超出 `events.budget` 的缺省上限，事件路由、带事件条件的调用查询与调用详情回答 503 `ledger_failed`；此时调小 `index_max_calls`，或按需调大 `events.budget` 的对应项。以上是存活堆。Godwit 启动时给 Go 运行时设内存软上限：环境变量 `GOMEMLIMIT` 非空时照它（写 `off` 不设上限）；否则取 1600 MiB，进程所在的 cgroup v2 设了内存上限时取其九成与 1600 MiB 中的较小者。启动日志 `godwit started` 的 `memory_limit` 与 `memory_limit_source` 写明生效的字节数与来源。缺省值下，索引接近存满缺省上限时，500 个 200 KB 流式调用同时查控制台，常驻约 1.6 GB；此后安静时常驻停在软上限附近，不回到启动后的约 0.9 GB。软上限不是硬上限，存活堆超过它时进程照样使用更多内存，GC 占用的 CPU 可达一半。调大 `index_max_calls` 时把 `GOMEMLIMIT` 设为不小于“约 21 MB + `index_max_calls` × 每条占用 + 工作集”，工作集在 500 个 200 KB 流式调用同时查控制台时约 600 MB，按自己的并发与回答大小增减；容器的内存上限应不小于 `GOMEMLIMIT` 的 10/9。从未设软上限的版本升级时，若此前调大过 `index_max_calls`，按上式设好 `GOMEMLIMIT` 再升级，否则索引接近软上限后转发会明显变慢。

`index_max_events_mib` 默认 64，取值为不小于 1 的整数，单位 MiB，限制账号状态变化与进程记录的内存索引，与 `index_max_mib`、`index_max_calls` 互不影响。内存中按压缩块保存这些记录，计量包含压缩块、尚未打包的最新记录与块元数据，不是进程总内存的上限。账号池事件推导第一次读到一个已封口的事件块时，把它解码成一张进程表挂在块上，此后复用；进程表同样不计入 `index_max_events_mib`，从不查事件的实例没有这部分内存。每条记录约 112 字节加去重后的字符串，为压缩块的 3.1～6.2 倍，缺省上限 64 MiB 时按实测最易压缩的分布折算约 400 MB；真实流量下 30 天约 5,000 条事件记录，进程表不到 1 MB。超过上限时从最旧的块起整块丢弃到上限的四分之三；只剩一块且总量不超过上限时保留该块，该块自身超过上限时丢弃并记一次维护失败；磁盘记录不删除。被丢弃之后更早的事件，在提供更早事件的历史读取能力之前不可见，凡影响事件回答的地方必须标为不完整，不得当作完整。查询状态会报告事件是否被裁剪过、被裁条数（按记录累计，仅作诊断，不一定等于不可见记录数）与最早可见时刻。保留期删除之后，状态中的事件条数可能大于实际可见条数。调小上限后重启会重建索引并重置裁剪记录。

Windows 同样使用独占锁；压缩或删除前关闭相关文件。应把目录放在本地可写文件系统中，并确保磁盘容量充足。内部查询服务已提供，调用历史的管理 HTTP 路由尚未开放。

## 计价与成本

启用 `pricing` 插件后，godwit 为每次上游尝试算出成本，附到调用账本，供管理接口与命令行查询。它只记账，不拦截也不限制调用；预算仍由调用方控制。需要由网关执行上限时，另外启用 `budgets` 插件，见[团队额度](#团队额度)。插件不在 `plugins` 里时，网关、账本与管理接口照旧工作，成本字段全部为 `null`。成本要附到账本上才能查询，因此要同时启用 `ledger`。

```yaml
- id: pricing
  config:
    dir: "/srv/godwit/data/pricing"
    display_currency: CNY
    models:
      my-local-model: {input: 0, output: 0, cache_read: 0, cache_write: 0}
    accounts:
      example-relay:
        price_rate: 0.8
        models:
          example-model:
            currency: CNY
            input: 111
            output: 222
            cache_read: 11
            cache_write: 133
```

示例里的价格都是虚构的。配置里不接受 `null`（不需要的键直接省略）。各字段的缺省值与合法范围如下，另见 [config.example.yaml](../config.example.yaml)：

- `dir` 与 `memory_only: true` **必须且只能写一个**，同时写或都不写会拒绝启动与热加载。
- `retention_days`：成本流水保留整天数，正整数（`>= 1`），缺省 `90`。
- `currency`：记账币种，3 位大写字母，缺省 `USD`。
- `display_currency`：展示币种，3 位大写字母或空串 `""`（关闭展示折算），**缺省 `CNY`**；省略该项时仍默认按 `CNY` 折算，不会关闭汇率拉取。
- `exchange_rates`：键为 `USD` 以外的 3 位大写字母，值为 1 美元兑换该币种的数量，纯十进制数（不带正负号和科学计数法），最多 6 位小数，范围 `0.000001`～`1000000`。
- `accounts.<账号>.price_rate`：官方目录价乘数，纯十进制数，最多 3 位小数，范围 `0`～`1000`，缺省 `1`。
- `catalog_url`、`fx_url`：须为带主机名的 `http://` 或 `https://` 网址，不得含用户信息或 `#` 片段。

### 价格怎么写

单价按每百万 token 计，须为纯十进制数（不带正负号和科学计数法），最多 6 位小数，书写值与折算为记账币种后的值均须在 `0`～`1000000` 之间。`input`、`output`、`cache_read`、`cache_write` 四项必填，免费写 `0`；单条价格的 `currency` 省略时继承顶层 `currency`。`cache_write_1h` 可省略：对于名称含 `claude`（不区分大小写）的具名模型，当同档 `cache_write > 0` 时自动取 `2 × input`（同样受 `1000000` 上限约束）；其余模型、`accounts.<账号>.models."*"` 兜底价或 `cache_write == 0` 时取同档 `cache_write`。

按上下文长度分档的 `tiers` 可省略；写出时须按 `above` 严格递增，每档必填 `above`（`1`～`9007199254740991` 的正整数）以及 `input`、`output`、`cache_read`、`cache_write`（`cache_write_1h` 可省略，规则同基础档）。分档按单次尝试的提示词 token 总数 `input_tokens + cache_read_tokens + cache_write_tokens` 判定，**严格大于（`>`）**`above` 时命中，取命中的最高档并将其单价应用于**整次尝试的全部 token**（整笔换档，非超额累进）。

查价用的是实际发往上游的模型名，取下面第一个命中的：

| 次序 | 价格 | `price_source` |
| --- | --- | --- |
| 1 | `accounts.<账号>.models.<模型>` | `account_model` |
| 2 | `accounts.<账号>.models."*"` | `account_default` |
| 3 | `models.<模型>` | `model_default` |
| 4 | 官方目录价 × `accounts.<账号>.price_rate`（缺省 1） | `catalog` |
| 5 | 其他账号为这个模型写明的价格中最高的一个 | `highest_known` |

五项都没有时，这次尝试没有价格，金额为 `null`，不会当成 `0`。`price_rate` 只乘官方目录价，不乘手写价。编码套餐账号上的模型按对应的官方 API 价计算，得到的是名义金额，不是套餐实付。

**协议价写在 `accounts` 里，不要写在 `models` 里。** 普通成员能看到自己调用的参考成本，它由 `models` 的手写价和官方目录价算出，除以用量就能还原单价。`accounts` 下的价格与 `price_rate` 只有管理员看得到。

改价热加载，只影响之后开始的调用：一次调用从开始到结束，包括重试、换账号、换模型和续写，都用开始时的那一版价格。每次调用记下 `price_version`，同一版本号就是同一张价格表。写错的配置拒绝启动；热加载时整次拒绝，原来的价格继续生效。

**通过管理接口设置的价格优先于配置文件里同一目标的价格。** 启用 `admin` 后，管理员可以在浏览器会话里用 `POST /admin/v1/pricing/overrides/set` 设价，用 `POST /admin/v1/pricing/overrides/delete` 清除，不必改配置文件。控制台的「设置 → 价格」就是这两个接口的页面，见[控制台页面](#控制台页面)。`gwa_` 管理令牌不能改价，也没有对应的命令与 SDK 方法。目标有四种，与上表前四项一一对应：

| 目标 | 写法 | 填写 |
| --- | --- | --- |
| 某账号的某个模型 | `account` 与 `upstream_model` | `price` |
| 某账号的全部模型 | `account`，`upstream_model` 写 `"*"` | `price` |
| 所有账号的某个模型 | 只写 `upstream_model` | `price` |
| 某账号的官方目录价倍率 | 只写 `account` | `price_rate` |

- 次序不变，先看目标再看来源：给某账号的全部模型设了价，配置文件里写明的该账号某个模型的价格更具体，仍然优先。
- 接口回答成功之后到达的调用就用新价，在途的调用不受影响。清除后回到配置文件里同一目标的设置；配置文件没有时，倍率回到缺省的 `1`，价格按上表顺序继续往下查。写明的 `0` 是免费，与没有价格不同。
- 接口里的单价是整数，以所填币种的百万分之一为单位：每百万 token 2 美元写 `"currency": "USD"` 与 `2000000`。倍率写成字符串，如 `"0.8"`。`set` 与 `delete` 都必填 `expected_revision`（新建写 `null`，修改或清除写当前 `revision`，并发冲突回 409 `revision_conflict`），`price` 里的 `currency` 必填（不能像配置文件那样省略），完整字段与错误码见[管理契约](../api/admin/openapi.yaml)。价格按填写的币种保存，计价时换算成记账币种。设置存放在 `admin.state_dir`，重启与热加载都不会清掉，最多 1,000 条。
- `godwit pricing show` 的 `SOURCE` 一列只对手写或覆盖来源（`account_model`、`account_default`、`model_default`）在名称之后标出 `(store)` 或 `(config)`，对应非 `null` 的 `price_origin`；`catalog`（含按倍率折算）与 `highest_known` 的 `price_origin` 为 `null`，不带括号。`GET /admin/v1/pricing` 的 `overrides` 列出全部管理接口设置，`account_rates` 列出倍率不为 `1` 或经管理接口设置过的账号及其来源，`list_price_origin` 仅在 `list_price_source` 为 `model_default` 时非 `null`。

### 访问哪些外部网站

缺省配置下，插件会访问两个公开网址，每小时检查一次是否需要刷新：

| 数据 | 配置项与缺省网址 | 何时拉取 |
| --- | --- | --- |
| 官方价目录 | `catalog_url`：`https://models.dev/api.json` | 距上次成功超过 24 小时；遇到查不到价的模型时最快 6 小时一次 |
| 汇率 | `fx_url`：`https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml` | 距上次成功超过 12 小时，且价格或展示用得到自动汇率 |

请求是不带认证信息的 `GET`，`User-Agent` 固定为 `godwit`，不含部署、账号、模型或用量信息。代理取自环境变量 `HTTP_PROXY`、`HTTPS_PROXY` 与 `NO_PROXY`，不使用主配置和账号文件的 `proxy`。拉取在后台进行，不阻塞启动和调用；失败时继续用手上的数据。

- 不想联网：把 `catalog_sync` 与 `fx_sync` 设为 `false`，只用编译进二进制的价格与汇率。它们随版本更新，自己的价格可以写在配置里。
- 使用内网镜像：把 `catalog_url` 与 `fx_url` 指向格式相同的副本。
- 不需要折算：须显式写 `display_currency: ""`（省略时默认按 `CNY` 展示，仍会请求汇率）；当 `display_currency: ""` 且所有价格（含通过管理接口设置的）只用到 `USD` 或写在 `exchange_rates` 里的币种时，不会请求汇率。

自动汇率有 11 种货币：`AUD`、`CAD`、`CHF`、`CNY`、`EUR`、`GBP`、`HKD`、`INR`、`JPY`、`KRW`、`SGD`。其他币种（例如 `TWD`）要写在 `exchange_rates` 里，值为 1 美元兑换的数量；写出的汇率优先于自动汇率。

### 数据来源

官方价目录来自 [models.dev](https://github.com/anomalyco/models.dev)（MIT 许可证），只取模型原厂自己的条目。汇率由[欧洲央行欧元参考汇率](https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html)换算成美元基准，原始数据可以从欧洲央行网站免费取得。欧洲央行在工作日发布参考汇率，周末与休市日沿用上一个发布日的值；它只供参考，godwit 也只用它估算和展示金额，不用于结算。版权与许可证全文见 [NOTICE](../NOTICE)。

### 目录、流水与查看

`dir` 与 `memory_only: true` 须二选一：`dir` 须事先建好，写 `memory_only: true` 则不留流水。目录要与账本、状态存储、账号、配置文件所在目录和 `admin.state_dir` 都分开，只供一个 Godwit 进程使用。记账币种 `currency`（缺省 `USD`）写进这个目录后不能再改，要换币种就换一个新目录。

目录里的 `cost-YYYY-MM-DD.jsonl` 是成本流水：每次有用量的尝试一行，每个价格版本第一次出现之前先写一行完整的价格表，任意一行都能单独复算。流水权限 0600，按整天保留 `retention_days` 天，缺省 90。写入每秒或每 256 行同步一次磁盘，进程被强行结束时最多丢失末尾几行，重启后从新的一行接着写；写失败和队列满只计数并告警，不影响调用。另有 `models.json` 与 `fxrate.json` 两个缓存。

`godwit pricing show` 或 `GET /admin/v1/pricing` 列出当前每个账号、每个模型生效的价格与来源，价格表和汇率的更新时刻，以及流水的写入失败与丢弃计数。`godwit calls list`、`calls show`、`calls stats` 带出金额；自带上游 key 的调用与缓存命中不计费。统计里的 `unpriced_calls`（已启用计价，但至少有一次有用量的尝试查不到价格，需补充模型价格）与 `cost_missing_calls`（启用计价前的历史调用，或成本记录因超长被剥离/丢失）任一不为 0 时，合计是下限。金额的单位是微单位，即记账币种的百万分之一。

启用计价后，账本里每条调用多占约 20 字节内存。`index_max_calls` 的缺省值不变，按它存满 115 万条时，空闲常驻实测约 1014 MB。流水同步磁盘的速度有上限，本机实测持续超过约每秒 7,000 次有用量的尝试时，队列会满，多出的流水行被丢弃并计数；账本里的成本不受影响。

## 团队额度

启用 `budgets` 插件后，godwit 按固定周期累计参考成本、标准 token 或调用次数，用满后拒绝新的调用。规则可以作用于整个网关、一个项目、一个人、一个人在某个项目里，或一把 Key（含它派生的子 Key）。插件不在 `plugins` 里时，网关和计价的行为都不变。

```yaml
- id: pricing
  config:
    dir: "/srv/godwit/data/pricing"
- id: budgets                # 写在 pricing 之后
  config:
    dir: "/srv/godwit/data/budgets"
    timezone: Asia/Shanghai
    rules:
      - id: all-daily-spend
        metric: list_cost
        cap: 111             # 记账币种的主单位，例如 111 美元
        cycle: day
        enforce: false       # 只计数，不拒绝
      - id: example-project-weekly-tokens
        project: example-project
        metric: tokens
        cap: 222000000
        cycle: week
```

示例里的数值都是虚构的。配置各项如下；不认识的键与非法值拒绝启动，热加载时整次拒绝，不需要的键直接省略：

- `dir` 与 `memory_only: true` **必须且只能写一个**。写 `memory_only: true` 时不落盘，重启后计数从零开始。
- `timezone`：IANA 时区名，决定天、周、月从哪一刻起算，缺省为服务器本地时区。
- `retention_days`：计数流水保留天数，整数，缺省 `90`，最小 `32`。
- `unpriced`：`deny`（缺省）或 `allow`，见下文“参考价与缺价的模型”。
- `on_write_error`：`degrade`（缺省）或 `deny`，见下文“目录、备份与恢复”。
- `token_weights`：标准 token 的权重，见下文“标准 token”。
- `rules`：至多 500 条，每条的键见下节。

### 规则怎么写

| 键 | 必填 | 取值 |
| --- | --- | --- |
| `id` | 是 | 1～64 个字符，取 `A-Z a-z 0-9 . _ -`，不能重复，不能以 `bud_` 开头。被拒绝的调用方会看到它 |
| `project` | 否 | 项目名。没有报项目的调用不命中项目规则 |
| `key_id` | 否 | 调用方 key 的 ID，同时覆盖它的子 Key；不能与 `project` 同写 |
| `model_pattern` | 否 | 只管这些模型，写法见下文 |
| `metric` | 是 | `list_cost`（参考成本）、`tokens`（标准 token）、`requests`（调用次数） |
| `cap` | 是 | 上限，`0` 表示全部拒绝。`list_cost` 按记账币种的主单位书写，最多 6 位小数；其余为整数 |
| `cycle` | 是 | `hours`、`day`、`week`（周一起）、`month`、`total`（不重置） |
| `cycle_hours` | `cycle` 为 `hours` 时必填 | 1～168。从 1970-01-01T00:00:00Z 起每隔这么多小时一段，不是从第一次调用起算 |
| `enforce` | 否 | 缺省 `true`。`false` 时照常计数，只是不拒绝，另记 `would_reject_calls`（本来会拒绝多少次） |
| `note` | 否 | 至多 200 字节的说明 |

`project` 与 `key_id` 都不写时，规则管整个网关。配置里不能按人写规则，因为人只存在于 `admin.state_dir`；按人的规则由管理员经管理接口建立。

**两种来源。** 除配置文件外，管理员可以建立存储规则（至多 500 条），成员可以给自己的 Key 加规则（每把 Key 至多 8 条，每人至多 32 条）。两者存在 `admin.state_dir`，写路由只接受浏览器登录会话，`gwa_` 令牌、命令行与 SDK 只能读。配置文件里的规则只能改文件，经接口修改回答 409 `config_read_only`，但管理员可以把它的计数清零。成员只能动自己建立的规则，动不了管理员加在他 Key 上的规则。

**多条规则叠加。** 一次调用命中的每条 `enforce: true` 的规则都必须还有余量，调用才放行，因此加规则只会更严。例如给一个项目写“全部模型每周 222,000,000 标准 token”，再写“`example-large-*` 每天 33 次”：大模型用满 33 次后当天被拒，其他模型不受影响，大模型的用量同时计入两条。一条规则命中多个模型时，这些模型共用一个上限；要让每个模型各有上限，就分别写规则。

改规则、改上限都热加载，已有的计数不变；上限调到已用量以下时，新的调用立即被拒，在途的调用照常完成。新加的规则从计数流水补算本周期已有的用量，补算完成前 `backfilling` 为 `true`。

### 模型写法与别名

`model_pattern` 有四种写法，都不分大小写，后三种都须匹配整个名字：

| 写法 | 例 | 命中 |
| --- | --- | --- |
| 不写 | — | 全部模型 |
| 精确名 | `example-large-2` | 这一个模型 |
| 含 `*` | `example-large-*`、`*/example-*` | `*` 代表任意一段字符，可以为空，可以含 `/` |
| `re:` 加 RE2 表达式 | `re:example-(large\|medium)-.*` | 整个名字匹配该表达式的模型 |

比较用的是**调用方写的模型名**，不是上游模型名。账号把上游的 `example-large-2` 以别名 `big` 提供时，规则 `example-large-*` 管不到用 `big` 发出的调用。`godwit budgets list -json` 给出每条规则此刻命中的模型（`matched_models`）和漏掉的别名（`uncovered_aliases`），写完规则看一眼。要连别名一起管，用 `re:(example-large-.*|big)`，或给别名另写一条。

准入只看请求的模型；用量计入实际回答的模型。model-a 用满后，请求 model-a 的调用被拒，即使它本来可以回退到 model-b；请求 model-b 而回退到 model-a 的调用照常完成，用量记在 model-a 的规则上。

### 标准 token

`tokens` 规则的单位是标准 token：把一次尝试的各类 token 按 `token_weights` 加权求和。没写出的键取缺省值：

```yaml
token_weights: {input: 1, output: 5, cache_read: 0.1, cache_write: 1.25, cache_write_1h: 2}
```

例如输入 1,000、输出 500、缓存读取 20,000、缓存写入 4,000（其中 1,000 为 1 小时缓存），是 1,000 + 2,500 + 2,000 + 3,750 + 2,000 = 11,250 标准 token，它与调用列表里直接相加的 token 合计不是一个数。五项都写 `1` 时就等于直接相加，`cache_read: 0` 表示不计缓存读取。权重取 `0`～`1000`，最多 3 位小数，不能全为 `0`。改权重只影响之后结束的尝试，已经计入的不重算。

标准 token 不区分模型的贵贱。要让大模型用得更快，用 `list_cost`，或给大模型单独加一条规则。

### 参考价与缺价的模型

`list_cost` 规则累加的是[计价](#计价与成本)算出的参考成本：先取所有账号通用的价格（通过管理接口设置的，其次是 `pricing.models.<上游模型名>`），再取官方目录价。账号自己的协议价与 `price_rate` 不参与，也不会出现在额度的回答、拒绝说明和日志里。它是同等用量的官方价，不是实付。

模型没有参考价时算不出金额。缺省的 `unpriced: deny` 拒绝命中 `list_cost` 执行规则的这类调用，回答 403 `model_unpriced`；写 `allow` 则放行，金额按 0 计并累加 `unpriced_attempts`。能服务它的账号里只要有一个上游模型名有参考价，就不算缺价；只给某个账号写的价格不算参考价。`GET /admin/v1/budgets` 的 `unpriced_models` 列出缺价的模型与对应的上游模型名，按**上游模型名**补上所有账号通用的价格即可：用 `POST /admin/v1/pricing/overrides/set` 设置（只写 `upstream_model`），下一个调用就放行；或者写进 `pricing` 的 `models`：

```yaml
- id: pricing
  config:
    dir: "/srv/godwit/data/pricing"
    models:
      example-upstream-model: {input: 11, output: 55, cache_read: 1.1, cache_write: 13.75}
```

普通成员能从参考成本反推出全局价，这里写公开的官方价，不要写协议价。`tokens` 与 `requests` 规则不依赖价格，没有启用 `pricing` 也能用；配置里有 `list_cost` 规则而没有启用 `pricing` 时拒绝启动。

### 怎么计数，什么时候拒绝

| 情形 | 次数 | token 与参考成本 |
| --- | --- | --- |
| 成功的调用 | 1 | 每次有用量的尝试都计入，含重试、换账号、续写中失败而有用量的尝试 |
| 失败或中途断开，但上游报过用量 | 1 | 计入报过的用量 |
| 失败且没有用量，或被网关拒绝 | 0 | 0 |
| 成功但上游没有报用量 | 1 | 按该规则近期的平均输出估算，计入 `used` 并单列在 `estimated` |
| 缓存命中 | 1 | 0 |
| 调用方自带上游 key | 1 | 计 token，不计参考成本 |

调用到达时先按估算占住一份预留（`reserved`），结束后换成实际用量。已用加预留达到上限时拒绝新的调用，在途的调用不会被打断，因此最后可能略微超出上限。预留按没有缓存估算输入：缓存读取占九成的长对话，本机实测预留约为实际用量的 4～5 倍，快到上限时会比实际早一点开始拒绝，在途调用结束后即恢复。

token 与成本计入尝试结束时所在的周期，次数计入调用结束时所在的周期。到达周期终点后各项计数从零开始，不提供滚动窗口。缓存命中不经过准入，额度用满后仍然回答。

| 原因码 | 状态码 | `Retry-After` | 何时 |
| --- | --- | --- | --- |
| `budget_exceeded` | 429 | 到本周期结束的秒数；`total` 规则没有 | 有规则已满。多条已满时报告最晚重置的一条 |
| `model_unpriced` | 403 | 无 | 命中 `list_cost` 执行规则，而模型没有参考价，或该规则此刻不能计金额 |
| `budget_log_unwritable` | 503 | 无 | `on_write_error: deny` 且计数流水正写不进去 |

`budget_exceeded` 的回答另带 `X-Should-Retry: false`，OpenAI 与 Anthropic 的官方 SDK 认这个头，不再自动重试；Godwit 的三个 SDK 抛出单独的“额度用尽”异常。说明里只有规则 ID、指标、周期与重置时刻，不含上限、已用量与金额。这类调用在账本里结局为 `refused`，可以用 `godwit calls list -outcome refused -code budget_exceeded` 找出来。

### 编码套餐账号怎么起步

编码套餐按月付费、按时间窗给额度，没有逐笔账单。`tokens` 与 `requests` 的计数在套餐账号上是准确的；`list_cost` 是名义金额，适合比较轻重，不等于套餐花费。额度规则管的是团队内部怎么分，上游套餐用尽时的冷却与换账号仍由账号池处理。

先全部写 `enforce: false`，看一两个周期的 `used` 与 `would_reject_calls`，再逐条改成 `true`：

```yaml
rules:
  - id: all-daily-spend            # 看清每天的正常水平
    metric: list_cost
    cap: 111
    cycle: day
    enforce: false
  - id: example-project-5h-tokens  # 一件活用不光大家的 5 小时窗口
    project: example-project
    metric: tokens
    cap: 44000000
    cycle: hours
    cycle_hours: 5
    enforce: false
  - id: example-agent-hourly-calls # 挡住反复发请求的失控 agent
    key_id: example-agent
    metric: requests
    cap: 333
    cycle: hours
    cycle_hours: 1
    enforce: false
```

按人分的上限（每人每 5 小时、每周多少标准 token，最贵的模型再单独一条）由管理员建立存储规则，同样先不执行。上游套餐的 5 小时窗口通常从第一次使用起算，与这里固定划分的 5 小时段不对齐，所以它保证的是“每段最多用这么多”。

### 插件的先后

`budgets` 要写在 `pricing` 之后：它读取 `pricing` 为每次尝试算好的参考成本。次序反了会拒绝启动，热加载时整次拒绝并保留旧配置。

更换记账币种（`pricing` 的 `currency`）时，额度目录要一起换成新目录：一个目录只装一种币种的金额，币种不一致时拒绝启动与热加载。旧币种下建立的 `list_cost` 存储规则不会换算，显示 `problem: currency_changed`，命中它的调用按 `unpriced` 处理，换币种时应删掉重建。

### 目录、备份与恢复

`dir` 须事先建好，只供一个 Godwit 进程使用，并且**必须是单独的目录**：不能与 `ledger`、`pricing`、`file` 插件的目录和 `admin.state_dir` 相同，也不要用账号目录或配置文件所在目录。网关只检查 `admin.state_dir`，相同时拒绝启动与热加载；**与 `ledger`、`pricing`、`file` 的目录相同时网关不检查，要由部署者自己保证**，否则文件会互相混杂，保留期清理与备份也会乱。

目录里有四种文件，权限 0600：

| 文件 | 内容 |
| --- | --- |
| `count-YYYY-MM-DD.jsonl` | 计数流水，按 UTC 日期分文件：每次有用量的尝试一行，每次计入次数的调用一行。含项目、Key 与用户的 ID、模型名和用量，不含请求与回答内容、账号名和实际成本 |
| `snapshot.json` | 每条规则的当前计数，有变化时每 60 秒写一次，停机时再写一次 |
| `meta.json` | 格式版本与目录的币种 |
| `budgets.lock` | 锁文件 |

流水每行约 400 字节，一次成功的调用约两行，不压缩：每天 1 万次调用、保留 90 天约需 750 MB。流水每秒或每 256 行同步一次磁盘，进程被强行结束时最多少计末尾一批。启动时读快照，再补上快照之后的流水；没有快照时从流水重算，本机实测 100 万行约需 2.5 秒，规则全部作用于整个网关的最重情形约 7 秒，期间照常接受调用，但计数暂时偏低。

- **备份**：停机后复制整个目录最稳妥。不停机时先复制 `meta.json` 与 `snapshot.json`，再复制 `count-*.jsonl`，不要反过来。规则本身在配置文件与 `admin.state_dir` 里，要一起备份。
- **恢复**：停机，把备份放回 `dir` 再启动。备份之后的用量不在其中，计数会偏低。只丢了 `snapshot.json` 时直接启动即可；整个目录丢失时，换一个空目录，各规则从零计起。
- **写入失败**：磁盘满或权限不对时，流水先留在内存队列里（至多 65,536 行，再多的丢弃并计入 `write_errors`），写入恢复后补上；内存中的计数不受影响。`degrade` 期间照常计数与拒绝，只告警；`deny` 期间命中执行规则的新调用回答 503 `budget_log_unwritable`，恢复后自动解除。两种取值都不影响没有命中规则的调用。状态见 `GET /admin/v1/budgets` 的 `count_log`：`write_errors` 与 `failing_since`。

### 查看

```sh
bin/godwit budgets list
bin/godwit my budgets list -json
```

金额的单位是微单位，即 `cap_currency` 的百万分之一。成员能看到作用于自己和自己 Key 的规则，以及整个网关和所在项目共用的规则，共用规则的用量是全体合计；看不到其他人的个人规则。`gwa_` 令牌的权限在签发时固定，升级前签发的令牌不含读额度的权限，需要重新签发。

### 升级与回退

升级前要备份 `admin.state_dir`，备份、升级与回退的步骤见[管理状态的升级与回退](#管理状态的升级与回退)。回退到没有额度的版本时，还要从 `plugins` 里删掉 `budgets`，否则旧版本报 `configured but not registered` 并拒绝启动。额度目录可以留在原处，再次升级时接着用，回退期间的调用不计入。

只想停用额度而不回退版本时，从 `plugins` 里删掉 `budgets` 即可，热加载生效，不必动管理状态。

## 启动与停机

```sh
bin/godwit serve -config /srv/godwit/config/config.yaml -log-level info
```

收到 SIGINT 或 SIGTERM 后先停止接收新请求，再等待在途调用，最后保存状态并停止插件。`shutdown_wait` 默认 `15m`，可以热改。服务管理器的停止超时应大于 `shutdown_wait` 加上后台恢复停止、最终存盘及插件停止的时间，建议额外预留至少一分钟；否则服务管理器可能提前杀死进程。Docker 也应为 `docker stop` 设置相应的等待时间。

## 管理身份、状态目录与远程管理

管理接口与模型接口共用监听。省略整个 `admin` 节即关闭管理接口，相关路由返回 404。启用时必须指定已存在的持久化目录 `admin.state_dir`（原 `admin.secret_env` 已废弃，配置文件仍含该项时拒绝启动且不回显任何值）：

```yaml
admin:
  state_dir: /var/lib/godwit/admin
  allow_remote: false
```

`admin.state_dir` 存放管理员账号、argon2id 密码哈希、追加式 `fsync` 审计变更日志（`audit.jsonl`）、快照（`snapshot.json`）与个人 `gwa_` 管理 API 令牌哈希，以及通过管理接口设置的额度规则与价格，不引入 SQLite。上述文件（权限 `0600`）包含历次密码哈希与令牌哈希，属于敏感私有部署数据，切勿提交到 Git、随排障包外发或共享给无关用户。首次使用可通过两种方式初始化首位管理员：停机执行 `godwit admin init -config <配置文件>`，或在首次启动后从权限为 `0600`、30 分钟内有效的 `<state_dir>/bootstrap-token` 读取一次性引导码并在 `/admin/` 页面完成初始化（日志只提示文件路径与过期时刻，绝不打印引导码）。忘记最后一名管理员密码时，停机执行 `godwit admin reset-password -config <配置文件> -username <用户名>`。

默认只允许 TCP 对端为回环地址、Host 也是本机名且没有转发头的直接请求。密码登录按 `(对端地址, 用户名)` 联合键 5 次失败封禁 15 分钟，按用户名全局滑窗 15 分钟 10 次失败锁定 15 分钟；引导码与未知/无效 Bearer 凭据按对端地址 5 次失败封禁 30 分钟；封禁回答统一返回 403 `banned` 并附 `Retry-After` 头。已过期或已吊销的已知 `gwa_` 令牌返回 401 且不计入地址封禁。调用方 key 与 `gwa_` 管理令牌物理隔离，不能互换。

### 管理状态的升级与回退

**升级前先停机备份 `admin.state_dir`**，不论是否启用额度与计价。这一版本把其中的快照写成第 4 版格式：

- 第一次通过管理接口设价，或创建、修改、删除、清零额度规则时，立即改写；
- 做过其他管理改动（用户、项目、Key、令牌等）时，最迟在正常停机时改写；
- 只升级、不做任何管理改动时，不改写。

更早的版本不认识第 4 版格式，会以 `open management state: unsupported admin snapshot version 4` 拒绝启动。

回退到旧版本时：

1. 停机。旧版本没有的插件要从 `plugins` 里删掉，否则报 `configured but not registered` 并拒绝启动；
2. `admin.state_dir` 换回升级前的备份。升级后对用户、项目、Key、额度规则和价格的改动不在备份里，要重新做；
3. 启动旧版本。

### 远程访问与 HTTPS

远程管理、容器端口映射或同机反向代理转发通常不满足直接回环条件。确需这些方式时，设置 `allow_remote: true`，并让浏览器与客户端经 TLS 反向代理访问；只在受控网络暴露后端监听。Godwit 本身的监听为 HTTP，TLS 在代理处终止。`allow_remote: true` 时，页面请求、凭据敏感路径（`bootstrap`、`sign-in`、`sign-out`、`my/password`、`my/tokens`、`users`、`users/reset-password`、`users/enable`，不限方法与来源头）以及带浏览器来源头或会话 Cookie 的全部接口请求均要求“外部 HTTPS”：连接本身是 TLS，或 TCP 对端属于 `trusted_proxies` 且带有且仅有一个值为 `https` 的 `X-Forwarded-Proto`。不满足时返回 403 `insecure_transport`。其余只带 `Authorization: Bearer gwa_...`、不带浏览器来源头与会话 Cookie 的 CLI 与 SDK 请求是否经 TLS 由部署者保证。

`trusted_proxies` 是可选的 CIDR 或单个 IP 列表，三种状态含义不同：省略表示使用默认集合（`127.0.0.0/8`、`::1/128`、`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`fc00::/7`）；`[]` 表示不信任任何代理；写出列表表示只信任所列对端。只有 `allow_remote: true` 且省略时，启动日志才以 Info 记录所用的默认集合。非法条目使配置在启动或热加载时被拒绝，错误指向所在行。整个 `admin` 节（含此项）改动后必须重启。

部署者须保证：

- TLS 在代理处终止；网关不设置 HSTS，由代理承担；
- 代理删除或覆盖外部传入的 `X-Forwarded-Proto`，不得追加或原样转发；
- 代理保留经允许列表验证的外部 `Host`，不得改写为上游地址，否则同源比较会误拒合法请求；`allow_remote: true` 时网关不校验 `Host`，DNS 重绑定与任意 `Host` 由代理防护；
- 后端监听只接受来自该代理的管理流量，这是硬要求：默认集合信任整个私网，同网段任意主机只要能直连监听就能声称 HTTPS，“不暴露到公网”不足以阻止；
- 代理按来源地址限制访问范围，并不得剥离网关返回的安全响应头；
- 代理不缓冲 `/admin/v1/live/stream` 与 `/admin/v1/my/live/stream`：两条路由是一直不结束的事件流，缓冲会让客户端迟迟收不到更新。回答带 `X-Accel-Buffering: no`，nginx 据此不缓冲，其他代理须对这两个路径关闭缓冲；没有变化时网关每 10 秒写一行心跳，代理的读超时应不小于 30 秒；
- 不开放远程管理时，代理屏蔽 `/admin` 与 `/admin/`；
- 容器端口映射或 NAT 下，Godwit 看到的对端地址是网桥或网关地址，不是真实客户端，也不满足回环条件；发布到宿主回环地址只限制宿主入口。默认集合含 RFC 1918 私网，网桥与 NAT 之后的私网对端通常已被信任；若实际对端落在默认集合之外（如 CGNAT 或链路本地地址），须显式配置。在 Linux 上以默认 bridge 网络和 `-p 127.0.0.1:端口:端口` 发布时，宿主本机发出的请求在容器内的对端是网桥网关地址（默认 `172.17.0.1`）；`--network host` 且 `listen` 为回环地址时，对端是 `127.0.0.1`。

`trusted_proxies` 中 IPv4 映射地址的前缀长度按 IPv6 书写并减去 96（`::ffff:10.0.0.0/104` 即 `10.0.0.0/8`），`::ffff:0.0.0.0/96` 等于信任全部 IPv4，不要这样写。会话 Cookie 的同名同路径 Cookie 若被同域其他站点覆盖，浏览器只会反复得到 401；同一域名下不要放不受信任的应用。

页面平面匿名可取，只含静态壳，不含部署数据。`trusted_proxies` 写成 `null`、空值或 `none` 时拒绝启动，不会回退到默认集合。

多个来源经同一代理会共用对端地址计数，一个来源输错（含控制台登录失败）可能封禁全部远程管理请求；建议在代理层限制登录尝试速率。

### 浏览器会话与来源检查

浏览器控制台通过 `POST /admin/v1/sign-in` 登录：请求体为 `{"username":"…","password":"…"}`。成功后服务端在内存中保存主体化会话，回答 `{"result":"signed_in","expires_at":…,"must_change_password":…}` 并设置 `godwit_admin_session` Cookie（`HttpOnly`、`SameSite=Lax`、`Path=/admin`，经外部 HTTPS 时带 `Secure`）。会话滑动续期 12 小时，全局最多 1024 条且每用户最多 16 条；进程重启后所有会话失效。`POST /admin/v1/sign-out` 清除会话与 Cookie。个人 `gwa_` 管理 API 令牌仅可在活跃浏览器会话中经 `POST /admin/v1/my/tokens` 签发，签发时固化权限集且明文仅返回一次。

两种凭据互不混用：带浏览器来源头（`Origin` 或 `Sec-Fetch-Site`）的 `/admin/v1/…` 请求只认会话 Cookie，不带的只认 `Authorization: Bearer gwa_...`（原 `X-Godwit-Admin-Secret` 已移除），因此脚本与 CLI 不受 Cookie 影响。浏览器请求的 `Origin` 必须与请求的 Host 同源（按实际 scheme 比较，默认端口等价），`Origin: null` 或跨源一律 403 `cross_origin`；同源页面发出的 `Sec-Fetch-Site: same-origin` 通过。所有管理接口回答带 `Cache-Control: no-store`；页面与接口回答都带 `X-Frame-Options`、`Content-Security-Policy: frame-ancestors 'none'`、`X-Content-Type-Options`、`Referrer-Policy` 与 `Permissions-Policy` 头。

### 控制台页面

页面由同一监听在 `/admin/` 下提供（`/admin` 重定向到 `/admin/`），仅支持 GET 与 HEAD；未启用管理接口时整个 `/admin` 返回 404。以 `-tags console` 构建的二进制嵌入 `web/dist`；默认构建只返回一个占位页面，不含控制台资源。静态资源按路径分档缓存：`assets/` 下为长期不变，HTML 为 `no-cache`，其他 1 小时。隐藏文件、`package.json`、`package-lock.json` 与 `.map` 一律 404，无扩展名的路径回落到 `index.html`。本文不声明浏览器兼容矩阵，该项尚未验证。

常用的页面操作：

- **概览**（管理员首页）：窗口不小于 1024×680 像素时一屏放下。中间是实时流量：此刻各项目的调用分布在哪些账号上、在途与排队各多少、实时吞吐和可用账号数。推送断开时页面写明正在重连，读数改为每 15 秒更新一次。下方左栏是「要你处理」，启用账号池事件时可以切到「最近的事」；右栏是近期项目。
- **工作台**（成员首页）：顶部的实时条只统计本人的调用，画出自己的项目在用哪些模型；没有在途调用时只占一行。
- **模型与账号**：正在熔断的账号旁边有「解除熔断」按钮，按下即生效；「恢复额度」会消耗该账号一次官方重置次数，按下后先让你确认。上游额度的重置时间和花费明细收在浮层里，把指针移到数字上，或在触屏上点一下就能看到。
- **设置 → 价格**（启用 `pricing` 时）：可以给模型或账号填单价、给账号设官方价倍率、把模型一键设为免费，也可以恢复默认，即回到配置文件里的设置，配置文件没写就用官方价，都没有就回到未设价格。页面底部的「导出 YAML」展开后列出全部网页设置，可以复制到配置文件的 `pricing` 插件里。

网关重启后会话失效，页面会回到登录页，登录后回到原来的位置。

管理路由固定为（标注“仅浏览器”的路由不提供 CLI 与 SDK 命令）：

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | `/admin/v1/bootstrap` | 仅浏览器：持一次性引导码初始化首位管理员 |
| POST | `/admin/v1/sign-in` | 仅浏览器：JSON `{"username","password"}` 建立会话并设置 Cookie |
| POST | `/admin/v1/sign-out` | 仅浏览器：清除会话与 Cookie |
| POST | `/admin/v1/my/password` | 仅浏览器：修改本人密码，清 `must_change_password` 并撤销全部浏览器会话 |
| POST | `/admin/v1/my/tokens` | 仅浏览器：签发个人 `gwa_` 管理 API 令牌（明文仅返回一次） |
| GET | `/admin/v1/my/tokens` | 列出本人全部 `gwa_` 令牌元数据（不含明文与哈希） |
| POST | `/admin/v1/my/tokens/revoke` | JSON `{"id"}` 吊销本人指定 `gwa_` 令牌 |
| GET | `/admin/v1/capabilities` | 探测初始化态、会话主体、启用特性与有效权限集合 |
| GET | `/admin/v1/status` | 网关概览：版本、进程标识、按调用阶段的计数、账号计数、无可调用来源的模型、运行中的项目与最近一次重新加载请求 |
| GET | `/admin/v1/config` | 生效配置（已去除密钥）：模型与失败模式表、项目设置、调用方密钥清单（不含密钥值，含 `no_project`）、认证插件与各开关 |
| GET | `/admin/v1/plugins` | 按槽位列出声明了该槽位的插件，含是否内置与当前是否启用 |
| GET | `/admin/v1/accounts` | 查看非模板账号状态，含上限、权重、优先级、预设、状态与可调用性 |
| GET | `/admin/v1/accounts/{id}` | 查看单个账号：同样的状态字段，加账号文件内容（不含 `credential` 与 `proxy`）及其与运行中配置的一致性 |
| GET | `/admin/v1/counters` | 查看治理计数 |
| GET | `/admin/v1/pricing` | 生效的价格表：记账币种与展示汇率、价格与目录的版本和更新时刻、每个上游模型的参考价与各账号的价格及来源、通过管理接口设置的价格与倍率、成本流水的计数；没有启用计价时回答 503 `pricing_unavailable` |
| POST | `/admin/v1/pricing/overrides/set` | 仅浏览器：管理员设置或替换一个目标的价格或倍率 |
| POST | `/admin/v1/pricing/overrides/delete` | 仅浏览器：管理员清除一个目标的设置 |
| GET | `/admin/v1/budgets` | 全部团队额度：规则、本周期的已用与预留、标准 token 的权重、计数流水状态与没有参考价的模型；没有启用额度时回答 503 `budgets_unavailable`，其余三行额度路由相同 |
| POST | `/admin/v1/budgets/{create,update,delete,reset}` | 仅浏览器：管理员新建、修改、删除存储规则，清零任一规则 |
| GET | `/admin/v1/my/budgets` | 作用于本人的额度：`own` 为本人与本人 Key 的规则，`shared` 为全体或本人所在项目共用的规则 |
| POST | `/admin/v1/my/budgets/{create,update,delete,reset}` | 仅浏览器：成员管理自己加在本人 Key 上的规则 |
| GET | `/admin/v1/calls` | 按筛选条件分页列出调用：已结束的取自账本，`segment=running` 取在途调用；每行含阶段、结局、尝试摘要与用量 |
| GET | `/admin/v1/calls/stats` | 按筛选条件对已结束的调用做汇总：`total` 给出调用数、分段、结局、错误码、尝试、切换、排队与等待、用量等指标；带 `dimension` 时 `groups` 按该维度分组，缺值的项目和声明项目归入 `none`，其余维度缺值归入键为 `null` 的组；`account`、`adapter`、`category` 等多键维度下一次调用整条计入其所在各组，各组之和可以不等于 `total`，尝试数与等待只算匹配的尝试和等待；`adapter`、`category` 分组不含 `waits` 键；用量的 `unit` 取该组该计量的贡献调用所属调用类型当前声明的单位，类型已移除或单位不一致时为 `null`；`buckets` 按结束时刻分桶 |
| GET | `/admin/v1/calls/{id}` | 查看单个调用（在途或已结束）：行字段加尝试明细、尝试路径、错误文本与摘要；`{id}` 可写成 `id@进程启动时刻` 以指定进程 |
| GET | `/admin/v1/live/stream` | 仅浏览器：管理员的实时事件流，给出此刻全部在途与排队的调用按项目、模型、账号的分布；每个用户跨两条实时流合计至多 4 条，全体管理员至多 32 条，超出回答 429 `live_streams_full` 并附 `Retry-After` |
| GET | `/admin/v1/my/live/stream` | 仅浏览器：本人调用的实时事件流，不含账号与他人的调用；每个用户跨两条实时流合计至多 4 条，全体用户至多 128 条，超出同上 |
| GET | `/admin/v1/events` | 按时间窗与筛选分页列出账号池事件（额度耗尽、限流、上游故障、凭据锁定、首包慢）：每项含起止、涉及的账号与模型、每个账号在事件里的时段、失败模式、受影响的项目与调用数、恢复状态；回答带 `partial` 与本次所用的 `events_config` |
| GET | `/admin/v1/events/{id}` | 查看单个事件对各项目的影响：按项目、影响类别、原因码与失败模式分组计数，每组附可用于 `calls` 的筛选条件，另给各类合计 |
| GET | `/admin/v1/presets` | 列出固定上游预设，含认证方式、计量方式、建议模型、充值入口、低余额线与分组 |
| POST | `/admin/v1/accounts/create` | JSON `{"account","preset"?,"definition"}` 新建账号 |
| POST | `/admin/v1/accounts/update` | JSON `{"account","patch"}` 按 RFC 7396 修改账号 |
| POST | `/admin/v1/accounts/delete` | JSON `{"account":"example"}` 删除账号文件 |
| POST | `/admin/v1/accounts/clear-cooldown` | JSON `{"account":"example"}` 解除冷却 |
| POST | `/admin/v1/accounts/reset-breaker` | JSON `{"account":"example"}` 解除熔断，下一次调用会先试这个账号 |
| POST | `/admin/v1/accounts/restore` | JSON `{"account":"example"}` 请求恢复额度 |
| POST | `/admin/v1/accounts/refresh-models` | JSON `{"account":"example"}` 立即重新发现该账号的模型并等待结果 |
| POST | `/admin/v1/reload` | 立即重新加载并返回逐来源结果 |
| POST | `/admin/v1/codex/login/start` | 发起设备码登录，返回会话、网址、短码与期限 |
| POST | `/admin/v1/codex/login/relogin` | JSON `{"account":"example"}` 为已有 Codex 账号发起设备码重新登录，回答同 start |
| POST | `/admin/v1/codex/login/status` | JSON `{"session"}` 查询登录 |
| POST | `/admin/v1/codex/login/cancel` | JSON `{"session"}` 取消等待中的登录 |

#### 读路由的参数与迁移

路径中的 `{id}` 恰好是一个非空段，取解码后的值，不折叠大小写。路径按精确段优先于参数段匹配；路径存在而方法不符回答 405，路径不存在回答 404，二者都先于参数检查。每个 GET 读路由都严格检查查询串与请求体：同名参数重复、未声明的参数、空值（含 `?a` 与 `?a=`）、非法 UTF-8 或非法百分号编码、布尔值不是 `true`/`false`，以及非空的 GET 请求体，一律回答 400 `bad_request`。除 `calls`、`calls/stats` 与 `events` 外，读路由都不接受查询参数；这三个路由的参数见下。

`status`、`config`、`plugins` 三个网关读路由都不接受查询参数。`status` 的 `in_flight` 与 `queued` 按调用阶段计数，前者是已开始未结束且处于等待（轮间等待、额度恢复、续写停顿）或正在尝试的调用，后者是等待项目位、准入名额或请求速率预留的调用；它们与账号的 `admission` 口径不同，不能相加或比较。明细以无其他筛选的 `GET /admin/v1/calls?segment=running` 为准：同一时刻、同一批在途调用下，读完全部分页后，`queued` 等于 `rows[].phase` 为 `queued` 的行数，`in_flight` 等于 `waiting` 与 `attempting` 的行数，两数之和等于分页前的 `total`（加 `phase=queued` 或 `phase=in_flight` 时，各自的 `total` 等于对应的数），`running_projects` 等于 `rows[].project` 去掉空值、去重、按 UTF-8 字节序排序后的结果；两次请求之间调用可能结束、开始或换阶段，跨请求的差值不是计数错误。`status` 的 `last_reload` 只反映最近一次 `POST /admin/v1/reload` 及其补扫结束的时刻（毫秒精度）；账号写操作触发的补扫与自动补扫不更新它，尚无重新加载请求时为 `null`。配置文件无效时，`last_reload` 与重新加载回答里该来源的 `reason` 只是固定词表中的一个短语，能定位时附行号（如 `unknown field (line 15)`，行按 YAML 读取器的换行规则计数），不含文件里写的任何内容，也不含路径；账号文件无效固定为 `account file is invalid`；词表见接口契约。`models_without_callable` 含此刻没有可调用账号提供的模型，用 `/v1/models` 的拼写，范围与模型列表不同（含按聊天协议不可达的账号的模型，且不按调用方收窄）。`config` 的密钥清单来自认证插件的列出服务：`keys_listed` 与 `keys_complete` 说明清单是否读到、是否完整，读取失败时 `keys` 为空并在 `keys_error` 给出原因，从不使用部分清单；回答不含任何密钥值、代理地址与管理配置。`plugins` 只列声明了槽位的插件，不含运行状态，失败见治理计数。

`GET /admin/v1/accounts/{id}` 的 `file_status` 取值：`current`（文件内容与运行中配置一致）、`changed`（文件已改但尚未生效，或运行中没有登记）、`missing`、`unreadable`、`invalid`；后三种时 `file` 为 `null`。账号 ID 无效或不在账号表中回答 404 `account_not_found`，模板账号回答 400 `template_account`。`accounts` 与 `accounts/{id}` 的回答顶层都有 `snapshot_at`（RFC 3339 UTC，九位小数），是该次请求唯一一次取的读取时刻，额度窗口重置、熔断到期与账号状态都以它为准；熔断打开且 `open_until` 不晚于它时，`state` 为 `half_open`、`recovers_at` 为 `null`，`breaker` 对象仍给出熔断表中的原值。

既有路由有六组预期变化，其余行为不变；最后两组是没有兼容期的改名，读取这些字段的脚本须同步修改：

| 请求 | 此前 | 现在 |
| --- | --- | --- |
| `GET /admin/v1/accounts?x=1`、`/counters?x=1`、`/presets?x=1`，或重复、空值、非法 UTF-8 参数，或带非空请求体 | 200，忽略 | 400 `bad_request` |
| `GET /admin/v1/accounts/{create,update,delete,clear-cooldown,restore,refresh-models}` | 405 `method_not_allowed` | 按账号 ID 读取：账号不存在回答 404 `account_not_found` |
| `POST /admin/v1/accounts/restore` 回答中的 `quota` | 适配器返回的原始读数 | 与 `accounts` 同一口径：`resets_at` 不晚于本次回答时刻的窗口回答 `used_percent=0`、`resets_at=null`；`result` 不是 `restored` 时仍为 `null` |
| `POST /admin/v1/reload` 回答与账号写操作回答的 `reload` 中，配置文件无效来源的 `reason` | 配置错误的原文，截断到 512 字符 | 固定短语，能定位时附行号；不含文件内容与路径，词表见契约 [openapi.yaml](../api/admin/openapi.yaml) 的 `ReloadSource.reason`；按旧错误文本匹配的脚本须同步修改 |
| `GET /admin/v1/counters` 中翻译插件的 `slot` | `translate` | `translator`，与插件槽位名一致，其余取值不变 |
| `GET /admin/v1/accounts` 中每个账号的 `in_flight`、`queued` | 两个并列整数 | 改为 `admission: {"active": 整数, "queued": 整数}`，取值与口径不变，是账号级准入计数，不能与 `status` 按调用阶段的计数相加或比较；回答顶层新增 `snapshot_at` |

`GET /admin/v1/calls` 的筛选参数与契约一致，全部可选：时间窗口用 `period`（`today`、`7d`、`30d`、`all`、`last:<n><s|m|h|d>` 或 `YYYY-MM-DD..YYYY-MM-DD`，优先于 `start_time`/`end_time`，默认 `7d`；`start_time`/`end_time` 须是写全各位的 RFC 3339 时刻，即使给了 `period` 也会校验，晚于当前时刻的 `start_time` 回 400），按调用、项目、密钥、会话、模型、账号、适配器、结局、终止原因、状态码、错误类别、标记、准入方式、跳过原因、阶段、重试情况等字段筛选，用 `sort_by`、`order`、`offset`、`limit`（1–500）排序分页。`segment=running` 只返回在途调用，忽略时间窗口，并拒绝所有时间参数；`phase` 只在此时可用。不带事件条件时在途调用不依赖账本，账本未启用时仍回答 200；查询已结束调用在账本未启用、尚未就绪或读取失败时分别回答 503 `ledger_unavailable`、`ledger_not_ready`、`ledger_failed`。`GET /admin/v1/calls/stats` 接受与列表相同的筛选参数（不含 `phase`、`measure`、排序与分页，`segment` 不含 `running`）加 `dimension`（`project`、`declared_project`、`model`、`key_id`、`policy`、`policy_source`、`outcome`、`code`、`account`、`adapter`、`category`）与读数参数 `while_full`，不统计在途调用，账本不可用时的 503 与列表一致。`event` 取 `GET /admin/v1/events` 给出的事件 ID，只列属于该事件的调用；`event=none` 只列不属于任何事件的调用；`event_impact`（`absorbed`、`waited`、`unsaved`、`other`、`moved`、`still_waiting`）只列在事件中受该类影响的调用，与 `event` 同给时须是同一事件；`moved`、`still_waiting` 只描述在途调用，只在 `segment=running` 时匹配，用于已结束调用与 `calls/stats` 时结果为空；`event=none` 不能与 `event_impact` 同给。事件 ID 格式不对回答 400，格式正确但不存在回答空列表。带这两个参数时，列表与 `segment=running` 都依赖账本，不可用时回答 503；`events.running` 为 `false` 时 `segment=running` 回答空列表。行的 `events` 只在带这两个参数时和 `calls/{id}` 中计算，其余为 `null`；`[]` 表示不属于任何事件，计算后仍为 `null` 表示无法判定（在途且无明细、未记录失败模式等）。`calls/stats` 接受同样两个参数。`while_full=<项目>` 回答“该项目用满并发上限期间，其他项目准入排队等多久”：只留项目不是它、且有账号准入或 RPM 等待段开始时它正用满的调用，`waits` 只统计这些段，不加等待分桶；其他项目的调用有被省略的等待段、有等待分桶，或某段用满名单因体积被截断而不含它时，`waits_partial` 为 `true`。`while_full` 不接受 `none`，调用列表不接受它。带这两个参数的列表与统计，以及计算了 `events` 的 `calls/{id}`，推导超出 `events.budget` 的任一预算或回答超过 `output_bytes` 时回答 503 `ledger_failed`，原因只写入 Error 日志。`calls/{id}` 的调用不存在回答 404 `call_not_found`，且不接受查询参数。无法判定的调用不匹配任何事件条件，包括 `event=none`。

`GET /admin/v1/events` 的参数全部可选：时间窗与 `calls` 相同（缺省 `7d`），事件的活跃区间与时间窗相交即列出，进行中的事件按结束于此刻计；`account`、`model`（不区分大小写）要求事件涉及该账号或模型；`project` 要求受影响的项目含它，`project=none` 选有无项目调用受影响的事件；`ongoing=true` 或 `false` 只给进行中或已结束的事件；`kind` 是逗号分隔的类型码（`quota_exhausted`、`rate_limited`、`upstream_down`、`credential_locked`、`slow_first_token`），至多五项，不接受空项与空格；`sort_by=start|end`（缺省 `start`，进行中的事件按此刻结束排序）、`order`（缺省 `desc`）、`offset`、`limit`（1–500，缺省 100）。`GET /admin/v1/events/{id}` 不接受查询参数，ID 格式不对回答 400 `bad_request`，找不到回答 404 `event_not_found`。两条路由都依赖账本，账本未启用、尚未就绪或读取失败时分别回答 503 `ledger_unavailable`、`ledger_not_ready`、`ledger_failed`；推导超出 `events.budget` 的任一预算或回答超过 `output_bytes` 也回答 503 `ledger_failed`，原因只写入 Error 日志。`partial` 为 `true` 表示已知证据不完整（例如内存索引被裁剪、账本写入失败、观察队列有丢弃），为 `false` 不证明完整；`window.clipped` 为 `true` 表示内存索引已裁掉请求起点之后的记录：此时 `window.from` 是裁剪后记录仍完整的最早时刻，晚于 `requested_from`，列表只给在它之后仍活跃的事件，更早结束的事件即使还能在 `period=all` 或详情中看到也不列出；时间窗整个早于裁剪位置时 `from` 晚于 `to`，列表为空。`period=all` 的 `window.from` 是最早事件的起点，索引有裁剪时 `clipped` 为 `true`。详情的 `window.from` 恒为事件的 `started_at`，`clipped` 为 `true` 时也不推后。`events_config` 与 `GET /admin/v1/config` 的 `events` 同形，是这次推导所用的设置。

同名写路径仍只接受 POST；对它们用其他方法（如 `DELETE`）仍回答 405。

恢复与重新加载即使 HTTP 200 也可能没有成功。SDK 的 `restored` 和 `ok` 属性体现业务结果；`uncertain` 表示恢复动作可能已执行，应先核实上游与账号状态再决定是否重试。手动解除冷却保留凭据锁与熔断状态；熔断用 `reset-breaker` 解除，见[账号熔断与上游整体中断](#账号熔断与上游整体中断)。

客户端子命令复用以上接口，契约与原因码见 [openapi.yaml](../api/admin/openapi.yaml)。在客户端环境中安全注入个人 `gwa_` 管理令牌 `GODWIT_ADMIN_TOKEN` 后执行：

```sh
bin/godwit presets
bin/godwit accounts add example -preset openai -models upstream-model=example-model
bin/godwit accounts update example -settings '{"base_url":"https://api.example.com/v1"}'
bin/godwit accounts delete example
bin/godwit accounts list
bin/godwit accounts show example -json
bin/godwit accounts clear-cooldown example -json
bin/godwit accounts reset-breaker example -json
bin/godwit accounts restore example -json
bin/godwit accounts refresh-models example -json
bin/godwit counters
bin/godwit budgets list
bin/godwit my budgets list -json
bin/godwit calls list -period last:24h -outcome exhausted -json
bin/godwit calls list -segment running
bin/godwit calls show 123456 -json
bin/godwit calls stats -period 7d -dimension project -json
bin/godwit events list -period 7d -kind rate_limited,quota_exhausted -sort-by end
bin/godwit events show ev-rate_limited-1767308400000-0123456789abcdef0123456789abcdef -json
bin/godwit status
bin/godwit config show -json
bin/godwit plugins list
bin/godwit reload -json
```

预设包括 `glm-coding`、`glm-coding-intl`、`minimax-token`、`minimax-token-intl`、`openai`、`deepseek`、`kimi-code`、`kimi-code-intl`、`qwen`、`qwen-cn`、`qwen-token-plan`、`bailian-token-plan`、`anthropic`、`codex`，只提供适配器与公开的设置初值，模型由 `-models` 指定。自定义上游可用 `-adapter`、`-settings '<JSON 对象>'`、`-proxy`；模型逗号分隔，`上游名=别名` 指定调用方名称。预设不会启用相应插件，插件必须已在配置中启用。

MiniMax Token Plan 可用以下命令添加（密钥由终端提示输入）：

```bash
bin/godwit accounts add example-minimax -preset minimax-token -models MiniMax-M2
```

国际端点用 `minimax-token-intl`。预设使用 `openai-compat`，分别连接 `https://api.minimax.cn/v1` 与 `https://api.minimax.io/v1`，并显式设置 `plan: "minimax-token"`；旧国内主机 `api.minimaxi.com` 仍被接受。也可用 `anthropic`，将 `base_url` 设为同一主机的 `/anthropic` 并加同一 plan；只接受 HTTPS 官方主机且不带端口。账号使用后后台至多每分钟查询一次 `/v1/token_plan/remains`，账号列表展示 `general` 的滚动与周窗口；视频等桶忽略。按量计费账号省略 plan，不查询套餐额度。正文内的 `<think>` 原样保留。

千问四种预设均使用 `openai-compat`，不设置 `plan`，也不查询额度：

| 预设 | `base_url` |
| --- | --- |
| `qwen`（国际按量） | `https://dashscope-intl.aliyuncs.com/compatible-mode/v1` |
| `qwen-cn`（国内按量） | `https://dashscope.aliyuncs.com/compatible-mode/v1` |
| `qwen-token-plan` | `https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1` |
| `bailian-token-plan` | `https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1` |

```sh
bin/godwit accounts add example-qwen -preset qwen -models qwen3.6-plus,qwen3.6-flash
bin/godwit accounts add example-qwen-cn -preset qwen-cn -models qwen3.6-plus,qwen3.6-flash
bin/godwit accounts add example-qwen-plan -preset qwen-token-plan -models qwen3.6-plus
bin/godwit accounts add example-bailian-plan -preset bailian-token-plan -models qwen3.6-flash
```

国内与国际 key 分开；Token Plan key 以 `sk-sp-` 开头，只被各自主机接受。Token Plan **按参考实现对齐，未经实测**，无额度查询。模型名由部署者指定，预设不带模型列表。对 HTTPS DashScope 官方主机，调用方非流式请求自动改为上游流式、完整收取后汇总；正文、`reasoning_content`、工具调用、结束原因和用量沿用现有 Chat 格式。流中途错误按流式失败分类，不把部分回答当成功；自建代理域名不自动识别。`enable_thinking` 与 `top_p` 透传，不新增参数重试。


`add -definition <私有 JSON 文件>` 提交定义，定义没有 `credential` 时从 stdin 读取；终端关闭回显，管道读取全部内容并去掉末尾换行。`update -patch <私有 JSON 文件>` 提交 Merge Patch，只有 `-credential` 开关才从 stdin 读取新凭据。同一字段不能同时出现在文件与参数中。`add` 与 `update` 另有 `-auto-models`（布尔，`-auto-models=false` 关闭）与 `-exclude-models <模式,…>`（逗号切分），对应 `definition`/`patch` 的 `auto_models` 与 `exclude_models`；含逗号的模式写进 `-definition` 或 `-patch` 文件。新建与导入账号在请求既不含非空 `models`、也不含 `auto_models` 时，由服务端在校验前补写 `"auto_models": true`，前提是账号不是模板账号且适配器能列出模型，否则以 `models: required` 失败；Codex 登录在同样情况下也补写，`codex` 适配器不能列出模型时以 `auto_models: unsupported by adapter` 失败；`update` 不补写。对象递归合并、数组整体替换、`null` 删除字段；删除必填字段会被拒绝。凭据不要放在命令参数或命令历史中。

写操作先校验，再以 0600 权限原子写账号文件并等待热加载。被拒绝时，仅在文件仍是此次写入的版本时恢复原内容；超时或监视器停止时文件已写入，应查询账号状态或 `reload` 确认。成功体含 `account`、`result: applied`、`reload`，不回显账号定义。账号 ID 不能以点开头；删除 Codex 账号保留登录令牌目录记录。离线仍可手工维护账号文件。新建以硬链接独占发布，账号目录所在文件系统须支持硬链接，否则返回 `account_write_failed`。管理接口写入与手工编辑或其他写账号工具不协调；使用管理接口时不要同时编辑同一账号文件，修改、删除与失败恢复仍可能覆盖最后一次比对之后的外部保存。

`-url` 覆盖 `GODWIT_URL`；均未给出时连接 `http://127.0.0.1:8317`。令牌只取 `GODWIT_ADMIN_TOKEN`，没有令牌参数。成功时默认表格写 stdout；非 2xx 的人可读模式只向 stderr 写原因码与诊断，`-json` 仍向 stdout 写原始回答。客户端不重试、不跟随重定向，不读取环境代理，单次 HTTP 请求上限为 150 秒。退出码为 0 成功、1 连接或格式等失败、2 用法错误、3 管理错误回答、4 HTTP 成功但业务未成功。

CLI 的 `reload` 只要有来源不是 `applied` 或存在 `watch_errors` 就退出 4，`skipped` 的来源照常列在输出中；账号增删改回答附带的重新加载按同一判断。SDK 的 `ok` 继续要求全部为 `applied`。`restore` 除 `restored` 外均退出 4。`accounts refresh-models` 的 `result` 为 `failed` 时退出 4；它同步等待这次发现，最长阻塞约 15 秒，撞上该账号已在进行的拉取时加入它，撞上已被放弃仍占位的拉取时回答 409 `discovery_in_progress`。旧的顶层启动与版本参数不再受理，启动脚本须使用 `serve`，版本查询使用 `version`。

DeepSeek 账号可交互添加：

```sh
bin/godwit accounts add example-deepseek -preset deepseek -models deepseek-flash,deepseek-v4-pro
bin/godwit accounts list
```

预设为 `openai-compat` 的 `base_url: "https://api.deepseek.com/v1"` 和 `plan: "deepseek"`。此 plan 仅接受 HTTPS 官方主机、无端口和 `/v1` 路径（允许末尾斜杠），`anthropic` 不接受。账号使用后后台至多每分钟查询 `/user/balance`；列表显示各币种总额，管理接口 `quota.balances` 保留币种、总额、赠送、充值字符串及上游顺序，无余额时省略该字段。上游不可用时记录一个耗尽的 `balance` 窗口，下次成功查询为可用时清除该窗口。

不论是否带 plan，HTTPS `api.deepseek.com`（无端口）的模型请求均补齐工具调用及紧跟工具结果的助手消息中缺失或为空的 `reasoning_content`（一个空格），将 `max_completion_tokens` 改为 `max_tokens`（两者都有时保留后者），并将工具 schema 的 `pattern` 中 NUL 转义 `\0` 改为 `\u0000`。修补保留其余字段字节和顺序；中转或其他主机不做这些修补。不支持 `/beta` 续写或自动缩小输出上限重试。

Kimi Code 会员账号可交互添加：

```sh
bin/godwit accounts add example-kimi -preset kimi-code -models k3.1-pro
bin/godwit accounts list
```

预设为 `openai-compat` 的 `base_url: "https://api.kimi.com/coding/v1"` 和 `plan: "kimi-code"`；国际站用 `kimi-code-intl`（`https://api.kimi.ai/coding/v1`）。此 plan 仅接受 HTTPS 官方主机 `api.kimi.com` 或 `api.kimi.ai`、无端口和 `/coding/v1` 路径（允许末尾斜杠），`anthropic` 不接受。账号使用后后台至多每分钟查询一次 `<base_url>/usages`；列表展示周窗口与各短窗口。模型可手写 `models`，也可写 `"auto_models": true` 让 Godwit 发现上游 `/models` 列出的模型，两者可同时存在。

不论是否带 plan，HTTPS 的 `api.kimi.com`、`api.kimi.ai`、`api.moonshot.cn`、`api.moonshot.ai`（无端口）的模型请求均做四项改写：工具 schema 中带 `enum` 或 `const` 却无 `type` 的子 schema 补 `type`，`$ref` 指向的无 `type` 目标补 `type`；锁定采样的模型（`kimi-for-coding*`、`k3*`、`kimi-k2.5` 及以后）删除 `temperature` 与 `top_p`；消息的 `reasoning_details` 不外发、思考改放 `reasoning_content`；去掉空的 assistant 轮并修正工具消息配对。改写保留其余字节与顺序；中转或其他主机不做这些改写。开放平台主机只识别、不做验收承诺。不支持 Anthropic 入口、开放平台余额、`partial` 续写与 Kimi 搜索。

Codex 登录使用 `godwit codex login example [-models <名称,…>] [-auto-models] [-exclude-models <模式,…>] [-proxy <值>] [-settings <JSON 对象>]`；`-models` 可省略，是否必须由服务端按账号文件规则决定，命令行不另作检查。服务必须已运行并启用管理接口及 `codex` 插件。网址与短码显示在 stderr；在任意设备的浏览器中于 15 分钟内完成授权。认证请求从服务端发出，按账号参数或当前全局代理配置出站；未指定 `-proxy` 时不在新账号文件中写该字段。客户端每 5 秒查询，成功显示账号与套餐；`failed`、`expired`、`cancelled` 退出 4。中断时请求取消；已进入 `writing` 的写入继续完成，应再查询账号确认。

已有的 `codex` 账号重新登录使用 `godwit codex relogin example`：只替换账号文件的 `credential`，模型、代理等其余字段不动；登录到的必须是账号原来的 OpenAI 账号（账号文件里读不出原来的登录身份时无法核对，会放行），否则以 `failed`、`account_mismatch` 结束且什么都不写。不带 `-models`、`-proxy` 等选项，轮询与退出码同 `login`。

会话只在进程内存，重启即丢失；同时最多 8 个等待或写入中的会话，同一账号只允许一个。终态保留 1 分钟，之后查询返回 `login_session_not_found`。写入成功复用账号新建与热加载；`write_uncertain` 须先查账号或 `reload` 确认。

已有官方 `auth.json` 可通过 `godwit codex import example [-models <名称,…>] [-auto-models] [-exclude-models <模式,…>] /private/path/auth.json` 导入。文件只在本地读取并经管理接口发送，不出现在 CLI 输出。导入后登录仅供 Godwit 使用，首次续期使原处的 refresh token 作废；不要同时在官方客户端使用同一登录。

## 热加载

配置文件和账号目录由监视器观察，保存后自动尝试加载；整个来源验证通过才替换，失败时保留当前版本。空文件可能只是编辑器写入的中间态，会跳过；它不会关闭已有配置。删除最后一个账号会生效并记录上述 Warn，此后模型调用返回 404 `model_not_found`；放入有效账号文件后可继续服务。需要确认时可调用管理 `reload()`，逐项检查结果及 `watch_errors`。

| 配置 | 生效方式 |
| --- | --- |
| `listen`、`data_dir`、整个 `admin` 节 | 改动拒绝热加载，必须重启 |
| Go 环境代理变量 | 启动时读取，改变后重启 |
| `forward_all_headers`、`expose_account_header`、`allow_direct_keys`、`models`、`policies`、`projects`、全局 `proxy` | 热加载，已开始的调用保留原快照 |
| `plugins`、账号文件、账号 `proxy` | 经验证后热加载 |
| `records`（`detail_limit`） | 热加载，已开始的调用保留原快照；非法值拒绝热加载并保留旧配置 |
| `events`（事件参数） | 热加载；非法值拒绝热加载并保留旧配置；不重建账本插件 |
| `shutdown_wait` | 热加载，停机使用当时生效值 |

`events` 段的缺省值写在 `config.example.yaml`，未写的键取缺省。`GET /admin/v1/config` 的 `events` 给出生效值，时长按 Go 的写法回显，例如 `60s` 回显为 `"1m0s"`，`merge_gap` 为 0 回显为 `"0s"`。`events` 内的 `null`、未知键、重复键与非法值拒绝启动和热加载；该段内（含 `events` 键本身）不使用锚点、别名、自定义标签与合并键，也不把 `events` 放进合并来源。只改 `events` 不会重建插件。事件参数改变后，依据旧参数得到的事件标识可能不再有效。

`events` 各键的含义：`slow_first_token.enabled` 与 `threshold` 决定是否生成首包慢事件及其阈值；`merge_gap` 是同一类型相邻片段合并成一个事件的最大间隔；`running` 为 `false` 时事件只按已结束调用推导，在途调用不计入影响；`budget` 是一次推导的计数上限（状态与进程记录、片段、关联、调用摘要、在途调用、明细项、候选边、命中、影响组）与回答编码后的字节上限 `output_bytes`，任一超出时该次请求回答 503 `ledger_failed`，不返回部分结果。命令行最多读取 16 MiB 的回答，`output_bytes` 不宜调到 16 MiB 以上；需要更大的回答时用 SDK，或缩小 `limit`。事件推导读取账本内存中的全部可见记录：账号状态与进程记录受 `index_max_events_mib` 限制，调用摘要受 `index_max_calls` 与 `index_max_mib` 限制；被裁掉的更早记录不可见，回答以 `partial` 与 `window.clipped` 标出。

`expose_account_header` 默认 false；启用后，适用的非 BYOK 回答才会带账号 ID。无论 `forward_all_headers` 是否打开，上游伪造的 `X-Godwit-*` 头都不会转交。`forward_all_headers` 打开也继续过滤连接专用头和敏感头。

## Docker

根 `Dockerfile` 多阶段构建静态二进制：先在 Node 阶段按 `web/package-lock.json` 安装前端依赖、生成契约类型并构建控制台，再由 Go 阶段 `COPY --from` 取得 `web/dist` 并以 `-tags console` 编译，使 `web` 嵌入包改为嵌入构建产物。二进制因此在 `/admin/` 下提供该控制台。以非 root UID/GID 10001 运行。配置与数据分别挂载到 `/config` 和 `/data`，默认命令为 `serve -config /config/config.yaml`。Node、Go 与 Alpine 三个基础镜像都按多架构索引摘要固定，可分别用构建参数 `NODE_IMAGE`、`GO_IMAGE`、`RUNTIME_IMAGE` 替换为同一摘要的镜像源。运行层基于 Alpine，另含 Godwit 二进制、CA 证书，以及 `/usr/share/licenses/godwit/` 下的 `LICENSE`、`NOTICE` 与 `THIRD-PARTY-NOTICES.md`；构建上下文只纳入 Go 与前端源码、许可证与声明文件，排除 `.env*`、部署数据、参考仓库和 Git 元数据。

历史发布的 `ghcr.io/iomgaa-ycz/godwit:0.1.0` 镜像早于 `admin.state_dir` 身份模型，使用本仓库当前配置时请按以下命令从源码自行构建镜像（构建基础镜像、Go 模块和 npm 源需要网络）：

```sh
docker build --build-arg VERSION=dev -t godwit:dev .
docker run --rm --name godwit --stop-timeout 960 \
  -p 127.0.0.1:8317:8317 \
  --mount type=bind,src=/srv/godwit/config,dst=/config,readonly \
  --mount type=bind,src=/srv/godwit/data,dst=/data \
  godwit:dev
```

容器内配置将 `listen` 设为 `:8317`，`data_dir` 设为 `/data`，管理状态目录设为 `/data/admin`，状态插件 `dir` 设为 `/data/state`，账本插件 `dir` 设为 `/data/ledger`，启用计价时计价插件 `dir` 设为 `/data/pricing`，启用团队额度时额度插件 `dir` 设为 `/data/budgets`。启动前在宿主数据目录中创建 `admin/` 与 `ledger/`，启用计价时再加 `pricing/`，启用团队额度时再加 `budgets/`；这些目录通过数据卷出现在容器的 `/data/admin`、`/data/ledger`、`/data/pricing` 与 `/data/budgets`，不会随 `data_dir` 自动创建或改名。宿主的私有文件必须对 UID 10001 可读，账号、管理状态、状态、账本、计价、额度及登录令牌目录必须可写；只读挂载配置目录后，仍可从宿主编辑其中的文件。上例仅把模型监听发布到宿主回环地址；容器管理访问仍须遵守上面的 `allow_remote` 与 TLS 要求。按上例以 `-p` 发布时，管理请求的对端是网桥网关而非回环地址，`allow_remote: false` 下控制台页面与 `/admin/v1/…` 都返回 403 `remote_disabled`，模型接口不受影响。只在本机使用控制台时，Linux 上可改用 `--network host`，并把 `listen` 设为 `127.0.0.1:8317`；需要从其他机器访问时，按上文“远程访问与 HTTPS”配置 TLS 反向代理与 `allow_remote: true`。

镜像标签、包仓库上传与实际部署由部署者分别管理；构建成功后，还应在目标环境验证卷权限、TLS 入口和停止等待时间。
