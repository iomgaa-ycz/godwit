# 管理契约与共用用例

[openapi.yaml](openapi.yaml) 描述已启用管理接口的八十七个操作（八十三条路径）、请求与回答 Schema、鉴权和全部原因码。`x-cli` 列出各客户端子命令、参数格式及对应目标：请求体字段（`request-field`）、路径参数（`path-param`，必须是位置参数）或查询参数（`query-param`，必须是 flag）；`request-field: null` 表示该参数不进入请求。每个参数恰有一个目标。路由的方法、模式、路径参数名与每个查询参数的名字、类型、枚举和最小最大值都与服务端路由表逐项核对。客户端通过 HTTP 管理接口操作，不读取部署数据或连接上游。

两条实时流 `live_stream` 与 `my_live_stream` 成功时回答 `text/event-stream`，其余操作只回答 JSON。共用用例的回答都是 JSON，所以这两条路由只有各种拒绝的用例，成功的流由服务端测试逐帧按 `LiveFrame`、`MyLiveFrame` 与 `LiveBye` 校验。

每个 `cases/*.json` 都由 Go 处理器运行；除 `browser_only` 用例外，Python 同步与异步 SDK 和 CLI 也运行它：

- `fixture` 是服务端测试的前置夹具名，集中在 `internal/admin/contract_test.go`，数据独立于示例回答构造。以 `team`、`member` 开头的夹具在 `internal/admin/team_fixture_test.go`，两者状态相同：`team` 以管理员 `admin` 的身份请求，`member` 以普通成员 `alice` 的身份请求。
- `request` 是客户端实际发出的方法、路径、JSON 请求体与是否携带个人管理 API 令牌（`Authorization: Bearer gwa_...`）。`body: null` 表示没有请求体。路径可含路径参数的实际取值；用例按所属的契约路径模式归并。
- `server_request` 可选，写明服务端拒绝测试的实际输入。错误方法、未知路径、畸形或超大请求体、缺失令牌不能由公共客户端方法直接构造，因此与客户端请求分别记录。服务端回放运行此输入；SDK 与 CLI 仍验证 `request` 的发送，再回放同一示例错误回答。
- `server_request.raw` 表示原始字节文本；`raw_repeat` 表示重复相应次数的 `x`，用于超过 64 KiB 的请求。
- `expect` 包含状态码、完整示例回答体和需比较的 JSON Pointer；空 Pointer `""` 表示逐值比较整个文档。每个实际服务端回答和示例均校验对应回答 Schema。
- `request` 与 `server_request` 还可含 `host`（覆盖 Host）与 `headers`（请求头）。请求体中的 `{{password}}`、`{{bootstrap_token}}`、`{{token_id}}` 与头值中的 `{{session}}` 在回放时分别替换为测试夹具的密码、引导码、令牌 ID 与新建的会话令牌；夹具名为 `cookie` 或以 `_cookie` 结尾的用例才会预建会话（`member_` 开头的属于 `alice`，其余属于管理员）。团队夹具的路径与请求体还可含 `{{user:用户名}}` 与 `{{key:名称}}`，分别替换为该用户与该模型调用 Key 的 ID。`expect.headers` 列出必须逐值出现的回答头；`expect.cookies` 列出必须出现的 `Set-Cookie` 属性（名称、路径、`SameSite`、`HttpOnly`、`Secure`、`Max-Age`），值为 `token` 表示会话令牌，`empty` 表示清除用的空值。
- `browser_only: true` 的用例带浏览器来源头或会话 Cookie，只由 Go 处理器回放；SDK 与 CLI 不发出这类请求。过滤分两层：路由级是 `x-browser-only: true`（初始化、登录、退出、修改密码、签发个人 `gwa_` 令牌、团队用户的新建、改角色、重置密码与启用，管理员与本人模型调用 Key 的新建、派生、轮换与改权限，团队额度与本人额度的新建、修改、删除与清零，网页设置的价格的写入与清除，以及两条实时流，共二十九个操作，均设 `x-cli: {}`；其中初始化、登录、退出免凭据设 `security: []`，其余须持活跃浏览器会话，`gwa_` 凭据返 403 `browser_session_required`），用例级是 `browser_only`。其余用例在 SDK 回放时断言发出的请求没有 `Origin`、`Sec-Fetch-Site` 与 `Cookie`。
- `cli.files` 是临时私有 JSON 文件的内容；`cli.args` 中的 `@文件名` 在回放时替换为该文件的临时绝对路径。
- `cli.args` 是子命令参数列表，`cli.exit` 是退出码。测试注入本地服务地址和明显的假 `gwa_` 管理令牌，逐字节比较 `-json` 输出。

`reload` 只有每个来源都是 `applied` 且没有 `watch_errors` 时，CLI 才退出 0；有来源不是 `applied` 或有 `watch_errors` 时退出 4，`skipped` 的来源照常列在输出中。SDK 的 `ok` 与此一致，另以 `skipped` 列出跳过来源。`restore` 仅 `restored` 退出 0。`refresh-models` 的 `result` 为 `failed` 时退出 4。三者的 HTTP 200 均不保证业务成功。

三方回放的边界：Go 处理器回放全部用例，Python SDK 与 CLI 只回放非浏览器用例；浏览器真实行为（Fetch Metadata 支持差异、各 Docker 网络模式的实际对端地址）不在这些用例内验证。

检查使用仓库根的 `make check` 与 `make -C sdk/python check`，不访问真实上游。SDK 契约测试从本仓库读取共享文件，需要完整 checkout；wheel 运行时依赖 httpx 与 anyio（4.4 及以上）。

## 计价用例的夹具

计价字段的规则写在 `openapi.yaml` 各字段的 `description` 中。计价未启用时，回答中的计价字段一律为 `null`；下面没有列出的夹具都不启用计价。金额、价格与汇率均为虚构，成本也不由价格算出。

`calls_pricing` 与 `member_pricing` 用同一批调用。两者都以 2026-01-02T00:00:00Z 为当前时刻，进程启动时刻、用量单位与在途调用分别同 `calls_running` 与 `member`；记账币种为 `USD`，展示币种为 `CNY`，展示汇率为手写的 `7.1234`。每次调用历时 28.125 秒，第 `n` 次尝试在调用开始后 `4 × (n − 1)` 秒开始，没有等待与跳过，模型与上游模型都是 `m`，Key 为 `k1`；状态码与结束方式等其余字段见对应的 `call_detail-pricing_*` 用例。除注明的以外，调用在 2026-01-01 的 23 时开始，分钟数为编号减 50，成本记录的价格版本为 `00000000000b`，列表按开始时刻降序。

下表“尝试”一列依次为账号、失败类别、用量、实际成本、参考成本与价格来源，`-` 表示没有。账号 `a1`、`a2` 的适配器为 `up`，`a3` 为 `up2`；自带 key 的尝试没有账号。

| 编号 | 项目 | 结局 | 尝试 | 用意 |
| --- | --- | --- | --- | --- |
| 51 | `alpha` | 成功 | a1 / - / 1000 / 1200 / 1500 / account_model | 2025-12-31 23:00 开始；价格版本 `00000000000a`；一次成功 |
| 52 | `alpha` | 成功 | a1 / transient / 40 / 300 / 400 / catalog；a2 / - / 100 / 900 / 1000 / account_default | 换号后成功，失败的一次有成本 |
| 53 | `beta` | 重试用尽 | a1 / source_dead / 10 / 50 / 50 / catalog；a2 / source_dead / - / - / - / - | 未恢复，一次失败没有用量 |
| 54 | `beta` | 已取消 | a2 / - / 20 / 70 / 100 / catalog | 调用方断开，被停止的尝试没有失败类别 |
| 55 | `alpha` | 内部错误 | a1 / - / 30 / 90 / 90 / highest_known | 内部错误，没有失败类别 |
| 56 | `gamma` | 成功 | a3 / - / 60 / - / - / - | 全部无价 |
| 57 | `beta` | 成功 | a3 / transient / 20 / - / - / -；a1 / - / 100 / 600 / 600 / model_default | 失败的一次无价 |
| 58 | `beta` | 重试用尽 | a1 / transient / 25 / 250 / 260 / catalog；a3 / source_dead / 5 / - / - / - | 未恢复，失败成本是下限 |
| 59 | `beta` | 成功 | a2 / - / 50 / 500 / - / account_model | 有实际价而没有参考价 |
| 60 | `alpha` | 成功 | 没有尝试 | 2025-12-30 23:00 开始；缓存命中，用量 42，没有成本记录 |
| 61 | `beta` | 成功 | - / - / 80 / - / - / - | 自带上游 key，没有成本记录 |
| 62 | `beta` | 重试用尽 | a1 / transient / - / - / - / -；a2 / transient / - / - / - / - | 没有用量，没有成本记录 |
| 63 | `beta` | 成功 | a2 / - / - / - / - / - | 成功而没有报告用量，没有成本记录 |
| 64 | `delta` | 成功 | a1 / - / 70 / - / - / - | 没有成本记录 |
| 65 | `alpha` | 成功 | a1 / transient / 15 / - / - / -；a2 / - / 35 / 350 / 350 / catalog | 第 1 次尝试的成本丢失 |
| 66 | `delta` | 成功 | a1 / - / 90 / 7000 / 7000 / catalog | 成本记录的币种为 `CNY` |
| 67 | `alpha` | 重试用尽 | a1 / transient / 10 / 100 / 100 / catalog；第 6 次 a1 / source_dead / - / - / - / - | 第 2 至 5 次尝试的明细被省略：`a1` 两次，用量共 8，成本与参考成本都是 40；`a3` 两次，用量共 6，无价。类别都是 `transient`，状态码 500 |
| 68 | `beta` | 成功 | a2 / - / 10 / 0 / 0 / model_default | 价格写成 0 |
| 69 | `alpha` | 成功 | a1 / transient / 8 / 30 / 40 / catalog；a3 / - / 12 / - / - / - | 失败的一次有价，成功的一次无价 |

`member_pricing` 把项目 `alpha`、`beta`、`gamma`、`delta` 依次换成 `shared`、`eval`、`~alice`、`departed`，把账号 `a1`、`a3` 换成 `vip-1`，`a2` 换成 `own-1`，调用都属于 `alice` 的 `laptop`。另有一次成功的调用 70，项目为 `hidden`，属于 `bob` 的 `bob-key`，成本 999，不得出现在成员的回答中。

其余启用计价的夹具：

| 夹具 | 内容 |
| --- | --- |
| `calls_pricing_display_off` | 同 `calls_pricing`，展示折算关闭 |
| `pricing` | 汇率与目录均为在线取得；账号 `a1` 至 `a3` 服务四个上游模型，价格、写在哪里与账号倍率见 `pricing-success`；网页设置四条，其中一条此刻不能折算；配置与网页设置中写了不存在的 `gone-1`、`gone-2`；另有一个模板账号，不得出现 |
| `pricing_unsupported` | 计价插件不支持网页设置；账号 `a1` 服务模型 `up-m` |
| `pricing_stale` | 在线来源，距上次成功拉取已超过时限，两种拉取最近都失败过；没有账号 |
| `pricing_builtin` | 内置汇率与内置目录，成本流水只在内存；没有账号 |
| `pricing_config_rate` | 记账币种为 `CNY`，汇率手写，价格折算用到该汇率；没有账号 |
| `pricing_display_off` | 展示折算关闭；没有账号 |
| `pricing_cross_rate` | 记账币种 `EUR`（汇率手写）与展示币种 `JPY`（在线取得）都不是 `USD`；没有账号 |
| `pricing_failure` | 读取价格表时发生内部错误 |
| `gateway_capabilities_pricing` | 同 `gateway_capabilities`，另启用计价插件 |

## 网页设置价格用例的夹具

设置与清除只写 `price_overrides` 存储并取得当前价格表的版本，所以这些夹具的价格表固定为 `00000000000b`，不随写入变化。记账币种为 `USD`；账号有 `a1`、`a2` 与模板账号 `tpl`，`gone` 不存在；当前时刻为 2026-01-02T00:00:00Z。下表的夹具名省略了末尾的 `_cookie`。

| 夹具 | 内容 |
| --- | --- |
| `pricing_overrides` | 启用计价；已有四条设置，依次写入：账号 `a1` 的模型 `Vendor/Up-M`、账号 `a2` 的倍率、所有账号的模型 `up-n`、账号 `gone` 的全部模型 |
| `pricing_overrides_full` | 同上，另有所有账号的价格，合计 1,000 条 |
| `pricing_overrides_not_convertible` | 同 `pricing_overrides`，任何价格都不能折成记账币种 |
| `pricing_overrides_rebuild_failure` | 同 `pricing_overrides`，写盘之后价格表重建失败 |
| `pricing_overrides_unsupported` | 同 `pricing_overrides`，计价插件不支持网页设置 |
| `pricing_overrides_off` | 同 `pricing_overrides`，没有启用计价 |

修订号是管理存储的事件序号，四条设置依次为 3、4、5、6，再写一次得到 7；`pricing_overrides_full` 再写一次得到 1003。

## 解除熔断用例的夹具

`breaker_open`、`breaker_half_open` 与 `breaker_closed` 分别是账号 `a` 的熔断在解除之前的状态；解除之后的状态由夹具直接给出，见同名用例。账号不存在与模板账号用 `account_not_found` 与 `template_account`。

## 实时流用例的夹具

`live_full` 表示当前用户已达到连接上限，`live_stopping` 表示网关正在停机；两者由两条实时流共用，可再加 `_cookie`。

## 额度用例的夹具

额度字段的规则写在 `openapi.yaml` 各字段的 `description` 中。没有列在本节的夹具都不启用额度，两条读路由与八条写路由回 `budgets_unavailable`。上限、用量、价格与汇率均为虚构。

本节的夹具都在 `team`、`member` 的状态上增加下列内容，当前时刻仍为 2026-01-02T00:00:00Z：

- 时区 `Asia/Shanghai`，`unpriced` 为 `deny`，权重为缺省值，计数流水写在文件中且没有错误；记账币种 `USD`，展示币种 `CNY`，展示汇率为手写的 `7.1234`。
- 管理员另有一把 Key `root`。
- 账号的模型映射（调用方名 → 上游名）：`own-1` 为 `m` → `m-large`、`n` → `n-small`；`std-1` 为 `m` → `m-large`、`n` → `n-small-1230`、`vip-model` → `vip-model`；`vip-1` 为 `m` → `m-large`、`VIP-Model` → `vip-model`；`vip-2` 为 `fast` → `m-large`；模板账号 `relay` 为 `only-direct` → `only-direct`，不得出现在任何回答中。只有上游名 `m-large` 与 `n-small` 有参考价。
- 存储规则由夹具以下表的 ID 直接写入。除注明的以外，`created_at` 与 `updated_at` 都是 2026-01-01T09:00:00Z。`warn` 表示 `enforce` 为 `false`，“归属”是 `managed_by`。计数由夹具直接给出，取值见 `budgets-success`；与规则的内容无关，也不由调用算出。

| ID | 来源与归属 | 作用域 | 模型 | 指标、上限与周期 | 用意 |
| --- | --- | --- | --- | --- | --- |
| `all-month-spend` | 配置 | 全局 | 全部 | `list_cost` 500000000 USD，月，`warn` | 已用超过上限而不拒绝；所有模型都受金额规则约束 |
| `eval-7h-requests` | 配置 | 项目 `eval` | 全部 | `requests` 40，7 小时 | 已用与预留合计恰好等于上限 |
| `bud_global_total` | 存储，管理员 | 全局 | 全部 | `tokens` 9007199254740991，累计 | 没有终点 |
| `bud_gone_month` | 存储，管理员 | 项目 `gone` | 全部 | `requests` 1000，月 | 项目不存在 |
| `bud_hidden_week` | 存储，管理员 | 项目 `hidden` | `vip-*` | `list_cost` 3000000 USD，周 | `alice` 不可用的项目 |
| `bud_shared_week` | 存储，管理员 | 项目 `shared` | `re:(m\|vip).*` | `tokens` 200000000，周 | 正在补算；有别名没有覆盖；`alice` 看不到表达式 |
| `bud_alice_day` | 存储，管理员 | 用户 `alice` | `n` | `list_cost` 2000000 USD，天 | 备注不给成员 |
| `bud_bob_month` | 存储，管理员 | 用户 `bob` | 全部 | `list_cost` 50000000 USD，月 | 他人的规则 |
| `bud_carol_week` | 存储，管理员 | 用户 `carol` | 全部 | `requests` 70，周 | 用户已停用 |
| `bud_alice_eval` | 存储，管理员 | 用户 `alice` 与项目 `eval` | 全部 | `requests` 300，月，`warn` | 两项作用域 |
| `bud_alice_shared` | 存储，管理员 | 用户 `alice` 与项目 `shared` | `vip-*` | `tokens` 5000，天 | 没有命中 `alice` 可用的模型，不给成员 |
| `bud_bob_key_own` | 存储，成员 | Key `bob-key` | 全部 | `requests` 20，天 | 他人 Key 的规则 |
| `bud_ci_none` | 存储，成员 | Key `ci` | `gpt-*` | `requests` 10，周 | 没有命中任何模型 |
| `bud_laptop_admin` | 存储，管理员 | Key `laptop` | `re:(m\|fast\|vip-model)` | `requests` 100，天 | 管理员加在成员 Key 上的规则 |
| `bud_laptop_eur` | 存储，成员 | Key `laptop` | 全部 | `list_cost` 10000000 EUR，月 | 记账币种已更换 |
| `bud_laptop_own` | 存储，成员 | Key `laptop` | `N*` | `list_cost` 8000000 USD，周 | 2026-01-01T04:00:00Z 建立，06:30:00.250Z 修改，12:00:00Z 清零 |
| `bud_laptop_re` | 存储，成员 | Key `laptop` | `re:(m\|n)` | `tokens` 3000000，天 | 成员自己写的表达式原样返回 |
| `bud_old_admin` | 存储，管理员 | Key `old` | 全部 | `tokens` 1000，月 | Key 已停用 |
| `bud_old_own` | 存储，成员 | Key `old` | 全部 | `requests` 5，累计 | Key 已停用；2026-01-01T01:30:00Z 建立 |
| `bud_root_own` | 存储，成员 | Key `root` | 全部 | `requests` 200，周 | 管理员为本人 Key 建立的规则 |

写入经真实的管理存储。写入后夹具的计数服务立即反映新的规则：新建的规则计数全为 0，周期起点早于当前时刻的非 `total` 规则 `backfilling` 为 `true`；修改不影响计数，`cap_reached` 按新的上限重算；清零后除 `reserved` 以外的计数归零，`counted_since` 为当前时刻。

夹具名由身份 `team` 或 `member` 与下表的后缀组成，可再加 `_cookie`：

| 后缀 | 在上文的状态之上的变化 |
| --- | --- |
| `_budgets` | 没有变化 |
| `_budgets_no_pricing` | 没有启用计价，没有规则 `all-month-spend` |
| `_budgets_empty` | 没有任何规则 |
| `_budgets_settings` | 时区 `America/New_York`，`unpriced` 为 `allow`，非缺省权重，计数只在内存；规则换为用例 `budgets-success-settings` 列出的四条，`bud_alice_month` 属于用户 `alice` |
| `_budgets_degraded` | 计数流水正在写入失败；规则换为用例 `budgets-success-degraded` 列出的一条 |
| `_budgets_expired` | `alice` 另有已到期的 Key `expired`，其上有成员规则 `bud_expired_own`（`requests` 6，天） |
| `_budgets_admin_full` | 归属管理员的存储规则已有 500 条 |
| `_budgets_admin_full_no_pricing` | 同上，另没有启用计价，没有规则 `all-month-spend` |
| `_budgets_key_full` | Key `laptop` 上归属成员的规则已有 8 条，`alice` 名下不足 32 条 |
| `_budgets_key_full_no_pricing` | 同上，另没有启用计价，没有规则 `all-month-spend` |
| `_budgets_user_full` | `alice` 名下归属成员的规则已有 32 条，每把 Key 都不足 8 条 |
| `_budgets_rate` | `alice` 在最近一分钟内已成功写入 10 次 |
| `_budgets_key_full_rate` | 同时具备 `_budgets_key_full` 与 `_budgets_rate` |

`gateway_capabilities_budgets` 同 `gateway_capabilities`，另启用额度插件。

正式二进制只嵌入 OpenAPI 文件；共用用例由 `admintest` 辅助包在测试时从仓库读取。写账号用例额外覆盖预设合并、Merge Patch 删除与数组替换，以及文件冲突、补扫拒绝和恢复。
