# 管理契约与共用用例

[openapi.yaml](openapi.yaml) 描述已启用管理接口的七十一个操作（六十七条路径）、请求与回答 Schema、鉴权和全部原因码。`x-cli` 列出各客户端子命令、参数格式及对应目标：请求体字段（`request-field`）、路径参数（`path-param`，必须是位置参数）或查询参数（`query-param`，必须是 flag）；`request-field: null` 表示该参数不进入请求。每个参数恰有一个目标。路由的方法、模式、路径参数名与每个查询参数的名字、类型、枚举和最小最大值都与服务端路由表逐项核对。客户端通过 HTTP 管理接口操作，不读取部署数据或连接上游。

每个 `cases/*.json` 都由 Go 处理器运行；除 `browser_only` 用例外，Python 同步与异步 SDK 和 CLI 也运行它：

- `fixture` 是服务端测试的前置夹具名，集中在 `internal/admin/contract_test.go`，数据独立于示例回答构造。以 `team`、`member` 开头的夹具在 `internal/admin/team_fixture_test.go`，两者状态相同：`team` 以管理员 `admin` 的身份请求，`member` 以普通成员 `alice` 的身份请求。
- `request` 是客户端实际发出的方法、路径、JSON 请求体与是否携带个人管理 API 令牌（`Authorization: Bearer gwa_...`）。`body: null` 表示没有请求体。路径可含路径参数的实际取值；用例按所属的契约路径模式归并。
- `server_request` 可选，写明服务端拒绝测试的实际输入。错误方法、未知路径、畸形或超大请求体、缺失令牌不能由公共客户端方法直接构造，因此与客户端请求分别记录。服务端回放运行此输入；SDK 与 CLI 仍验证 `request` 的发送，再回放同一示例错误回答。
- `server_request.raw` 表示原始字节文本；`raw_repeat` 表示重复相应次数的 `x`，用于超过 64 KiB 的请求。
- `expect` 包含状态码、完整示例回答体和需比较的 JSON Pointer；空 Pointer `""` 表示逐值比较整个文档。每个实际服务端回答和示例均校验对应回答 Schema。
- `request` 与 `server_request` 还可含 `host`（覆盖 Host）与 `headers`（请求头）。请求体中的 `{{password}}`、`{{bootstrap_token}}`、`{{token_id}}` 与头值中的 `{{session}}` 在回放时分别替换为测试夹具的密码、引导码、令牌 ID 与新建的会话令牌；夹具名为 `cookie` 或以 `_cookie` 结尾的用例才会预建会话（`member_` 开头的属于 `alice`，其余属于管理员）。团队夹具的路径与请求体还可含 `{{user:用户名}}` 与 `{{key:名称}}`，分别替换为该用户与该模型调用 Key 的 ID。`expect.headers` 列出必须逐值出现的回答头；`expect.cookies` 列出必须出现的 `Set-Cookie` 属性（名称、路径、`SameSite`、`HttpOnly`、`Secure`、`Max-Age`），值为 `token` 表示会话令牌，`empty` 表示清除用的空值。
- `browser_only: true` 的用例带浏览器来源头或会话 Cookie，只由 Go 处理器回放；SDK 与 CLI 不发出这类请求。过滤分两层：路由级是 `x-browser-only: true`（初始化、登录、退出、修改密码、签发个人 `gwa_` 令牌、团队用户的新建、改角色、重置密码与启用，以及管理员与本人模型调用 Key 的新建、派生、轮换与改权限，共十七个操作，均设 `x-cli: {}`；其中初始化、登录、退出免凭据设 `security: []`，其余须持活跃浏览器会话，`gwa_` 凭据返 403 `browser_session_required`），用例级是 `browser_only`。其余用例在 SDK 回放时断言发出的请求没有 `Origin`、`Sec-Fetch-Site` 与 `Cookie`。
- `cli.files` 是临时私有 JSON 文件的内容；`cli.args` 中的 `@文件名` 在回放时替换为该文件的临时绝对路径。
- `cli.args` 是子命令参数列表，`cli.exit` 是退出码。测试注入本地服务地址和明显的假 `gwa_` 管理令牌，逐字节比较 `-json` 输出。

`reload` 只有每个来源都是 `applied` 且没有 `watch_errors` 时，CLI 才退出 0；有来源不是 `applied` 或有 `watch_errors` 时退出 4，`skipped` 的来源照常列在输出中。SDK 的 `ok` 与此一致，另以 `skipped` 列出跳过来源。`restore` 仅 `restored` 退出 0。`refresh-models` 的 `result` 为 `failed` 时退出 4。三者的 HTTP 200 均不保证业务成功。

三方回放的边界：Go 处理器回放全部用例，Python SDK 与 CLI 只回放非浏览器用例；浏览器真实行为（Fetch Metadata 支持差异、各 Docker 网络模式的实际对端地址）不在这些用例内验证。

检查使用仓库根的 `make check` 与 `make -C sdk/python check`，不访问真实上游。SDK 契约测试从本仓库读取共享文件，需要完整 checkout；wheel 运行时依赖 httpx 与 anyio（4.4 及以上）。

正式二进制只嵌入 OpenAPI 文件；共用用例由 `admintest` 辅助包在测试时从仓库读取。写账号用例额外覆盖预设合并、Merge Patch 删除与数组替换，以及文件冲突、补扫拒绝和恢复。
