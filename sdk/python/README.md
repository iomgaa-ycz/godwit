# Godwit Python SDK

Godwit SDK 0.1.0 是网关 HTTP 接口的薄客户端，支持同步与异步的 Chat、System One 与管理路由方法。要求 Python 3.12+，运行时依赖为 httpx 与 anyio（4.4 及以上），许可证为 Apache-2.0。

对上游调用的重试、冷却、熔断和并发排队全部由网关服务端完成，调用方无需自建；SDK 不对网关给出的完整回答重试，避免与网关重复，只在没有收到完整 HTTP 回答时有限重试，见[传输失败的重试](#传输失败的重试)。三种失败模式的行为与选择见 [选择失败模式](../../docs/migration.md#选择失败模式)。

SDK 不切换地址、不缓存、不跟随重定向，也不读取 `HTTP_PROXY` 等代理环境变量。它不启动 Godwit 进程；调用方继续维护自己的预算、成本账本和断点。

## 安装与离线开发

在已有 setuptools、build、ruff、mypy、pytest、pytest-asyncio、pyyaml、jsonschema、httpx 与 anyio 4.4 及以上，并装有 `go.mod` 所要求的 Go 工具链的环境中，从仓库根目录执行：

```sh
make -C sdk/python check
make -C sdk/python build
python -m pip install sdk/python/dist/godwit_sdk-0.1.0-py3-none-any.whl
```

`check` 执行 ruff 格式检查、ruff lint、严格 mypy、注入传输的离线测试，以及[共用行为场景](../../api/sdk/README.md)；场景用到的本机故障桩 `tools/sdkstub` 由测试用 Go 编译并启动，只监听 127.0.0.1。加 `REPORT=/绝对路径/python.json` 时，`check` 另写一份对账报告；根目录的 `make sdk-check` 用它与管理契约、共用用例和场景逐项比对。`build` 使用 `python3 -m build --no-isolation`，生成 wheel 与 sdist，不安装依赖。检查和构建都可离线完成；安装 wheel 时若缺少 httpx 或 4.4 及以上的 anyio，需要预先准备相应依赖包；环境已锁定 4.4 以下的 anyio 时，先升级 anyio。构建工具与安装命令本身不负责创建 Python 环境。

## 客户端

```python
import os
from godwit import Client

with Client(
    base_url="http://127.0.0.1:8317",
    api_key=os.environ["GODWIT_API_KEY"],
    project="example-project",
    policy="standard",
    deadline_s=300,
) as client:
    reply = client.chat(
        "example-model",
        [{"role": "user", "content": "你好"}],
        temperature=0.2,
    )
    print(reply.text, reply.finish_reason)
    print(reply.call_id, reply.gateway_model, reply.upstream_model)
```

`base_url` 为服务根地址，不加 `/v1`，只接受不含凭据、查询与片段的 HTTP(S) 地址。模型调用必须提供调用方 `api_key`；管理调用另用 `admin_token`，值为 `gwa_` 开头的个人管理 API 令牌，登录控制台后从左下角身份菜单的「管理 API Token」创建。可以只设置 `admin_token` 创建管理客户端；没有对应凭据的方法在发送前抛 `ValueError`。两种凭据都须为非空的可打印 ASCII 字符且不含空格，错误信息不会回显它们。

`project`、`policy`、`deadline_s` 是可省略的构造默认值，也可逐次覆盖。单次参数为 `None` 时继承默认值，不会清除它。项目名与模式名按 Go 的空白规则去掉首尾空白后必须非空，保留合法的 Unicode 与制表符；非法 HTTP 控制字符被拒绝。截止秒数须为正有限数，并能表示为非零的 int64 纳秒时长。无效控制值在发送前抛 `ValueError`。

| 参数 | 请求头 |
| --- | --- |
| `project` | `X-Godwit-Project` |
| `policy` | `X-Godwit-Policy`（见[选择失败模式](../../docs/migration.md#选择失败模式)） |
| `deadline_s` | `X-Godwit-Deadline` |

项目必须在调用方 key 的 `projects` 授权内，模式必须是服务端已配置且允许的模式。SDK 不提供缓存控制头或 BYOK 参数。

连接、写入与连接池等待超时为 10 秒。有 `deadline_s` 时首次请求的读取超时为该值加 30 秒；未设置时不设读取超时，可能长时间挂起，包括 TCP 半开时，建议批处理显式设置期限。管理方法读取超时为 150 秒。重试请求的截止头、超时与整次调用的本地时限见[传输失败的重试](#传输失败的重试)。

异步方法参数、返回对象和异常与同步相同；`AsyncClient` 需要在 asyncio 事件循环中使用：

```python
import os
from godwit import AsyncClient

async def classify():
    async with AsyncClient(
        "http://127.0.0.1:8317",
        api_key=os.environ["GODWIT_API_KEY"],
        deadline_s=300,
    ) as client:
        return await client.systemone(
            "example-model",
            {"message": "今天天气很好"},
            {"positive": {"type": "noul", "instructions": "Is the mood positive?"}},
        )
```

同步客户端也可显式 `close()`，异步客户端用 `await aclose()`。`transport` 可选，接受相应的 httpx 同步或异步传输对象，用于测试注入。

## 模型方法与返回值

`chat(model, messages, *, project=None, policy=None, deadline_s=None, **params)` 请求 `POST /v1/chat/completions`。采样等 `params` 原样进入 JSON 请求体。传入任何 `stream` 关键字都会抛 `ValueError`，包括 `stream=False`，本版本仅支持非流式。

`ChatResponse` 包含：

| 属性 | 内容 |
| --- | --- |
| `text`、`finish_reason` | 第一项回答的文本与结束原因；正文缺失或为 null 时 `text=None`，空字符串保留为 `""` |
| `input_tokens`、`output_tokens`、`cache_read_tokens` | 输入、输出、缓存读取用量；缺失为 `None` |
| `model` | 回复体里的上游原模型名，不验证它是否等于请求模型 |
| `body` | 解析后的完整回复体，含工具调用、思考等未提取字段 |

完成判定由网关执行。工具调用、拒答、仅有思考内容的回答，以及网关接受的有输出用量的空轮次，都可以没有正文；SDK 保留其完整 `body`、结束原因与用量。

`systemone(model, state, questions, *, project=None, policy=None, deadline_s=None)` 请求 `POST /v1/systemone`，JSON 为 `{"model", "state", "questions"}`。返回 `SystemOneResponse`，包含完整 `body`、`input_tokens`、`output_tokens`，回答位于 `reply.body["answers"]`。

两种结果都包含下列身份属性，头缺失时为 `None`：

| 属性 | 来源 |
| --- | --- |
| `call_id` | `X-Godwit-Call-Id` |
| `policy` | `X-Godwit-Policy` |
| `gateway_model` | `X-Godwit-Model`，调用方可见的实际服务模型 |
| `upstream_model` | `X-Godwit-Upstream-Model`，发给上游的模型名 |
| `account` | `X-Godwit-Account`，默认关闭，BYOK 不提供 |
| `upstream_request_id` | 优先 `Request-Id`、`X-Request-Id`，再取其他 `-Request-Id` 头，含 `X-Typesafe-Request-Id` |

结果对象不可变；完整 JSON 的对象递归转换为只读映射，数组为 tuple。缓存重放没有模型与账号头；服务端流式保活头也有身份边界，详见根 README。计价优先按 `gateway_model`，上游型号用 `upstream_model`；回答用量不包含被丢弃尝试的全部消耗。

两种结果另有 `attempts`，为 SDK 为得到该回答发出的尝试次数，含首次，见[传输失败的重试](#传输失败的重试)。

## 传输失败的重试

没有收到完整 HTTP 回答时，SDK 把同一请求再发往同一地址；完整回答指状态行、响应头与回答体全部收到。回答体的数据流正常结束即为收全；读取回答体时出错的，只有 204、304 回答（没有回答体），以及不带 `Transfer-Encoding`、`Content-Length` 有效且已收足该长度的回答，算已收全。注入 `transport` 时，回答体提前结束须由它抛出 httpx 的传输错误，正常结束的回答按完整回答处理。会重试的失败：连接失败；连接、写入、连接池等待或读取超时；连接在回答之前被关闭或重置；状态行或响应头不完整；响应头已到而回答体未收全时断开。最后一种不论响应头的状态码是 2xx、4xx 还是 5xx，这个不完整回答的状态码与 `Retry-After` 都不被使用。重试只用于 `chat`、`systemone` 与 GET 类管理方法；POST 类管理方法（账号增删改、解除冷却、恢复、刷新模型、重新加载、Codex 登录，以及用户、分组、项目与 Key 的各写方法）不重试。

不重试的情形：收到完整回答，不论状态码，包括 429 和带 `Retry-After` 的 503；回答体收全之后才发生的错误，例如收足声明长度后再读出错、204 或 304 回答读取时出错、关闭连接时 httpx 报告的 `CloseError`，抛出 `GodwitTransportError`；响应头已到、错误不在读取回答体时发生，例如重定向回答的 `Location` 头无法解析（此时不读取回答体），抛出 `GodwitTransportError`；回答的内容编码无法解码（如声明 gzip 而正文不是 gzip），抛出 `GodwitTransportError`；2xx 回答解码后不是合法 JSON 或缺少必需结构，抛出 `ResponseFormatError`；其他 httpx 错误。httpx 以外的异常不经 SDK 转换，原样传播，例如默认传输关闭连接时底层抛出的 `OSError`。

构造参数 `max_attempts` 是含首次的总尝试次数，默认 3，可取任意不小于 1 的整数，设为 1 即关闭重试。第 k 次重试之前等待 `min(2 × 2^(k−1), 30) × (0.5 + r)` 秒，`r` 为 [0, 1) 上的随机数。

设置了 `deadline_s` 时，SDK 从首次发送前开始计时：剩余时间不足一次等待的重试不再发起，等待之后剩余时间已用完的也不发送，直接抛出 `GodwitTransportError`；发出的重试以发送前的剩余秒数作为 `X-Godwit-Deadline`。发送之后的连接池等待、连接与传输不从该次的截止头中扣除，但计入此后的剩余时间；网关为各次尝试计时的合计可能超过 `deadline_s`。整次调用另有本地时限，为 `deadline_s` 加 30 秒，每次尝试的各项超时不超过本地剩余时限。`AsyncClient` 在本地时限到期时取消进行中的请求或等待，并抛出 `GodwitTransportError`；`Client` 无法取消进行中的请求，不保证在本地时限内返回。到期只是停止等待，请求可能已经到达网关并计费。没有 `deadline_s` 的模型调用与管理方法只受尝试次数限制。

`AsyncClient` 的调用被外部取消时，SDK 抛出 `asyncio.CancelledError`，不再发起新的尝试，也不撤销这次取消。调用开始前已请求、未撤销且尚未送达的取消，SDK 在发出第一个请求之前让出一次事件循环使其送达，不发送请求。注入的 `transport` 在清理时把取消改写为 `httpx.HTTPError` 及其子类的，SDK 按当前任务的取消计数识别，同样抛出 `CancelledError`，不重试、不写重试日志，抛出的异常不带被改写出的 httpx 异常；不重试的 POST 类管理方法与 `max_attempts=1` 的调用也是如此。本地时限到期与外部取消同时发生时，抛出 `CancelledError`。

这一识别有两个前提。其一，注入的 `transport` 自己发出的取消（含其内部取消作用域、任务组与超时发出的取消）在返回或抛出之前都已撤销，否则 SDK 把留下的取消计数当作外部取消。其二，调用进行期间，不要撤销调用开始前就已发出的取消：调用方不要对当前任务调用 `Task.uncancel()`，注入的 `transport` 及其内部使用的取消作用域、任务组与超时也不得撤销这些取消。包在调用外面的 `asyncio.timeout`、`asyncio.TaskGroup` 与 anyio 取消作用域在调用结束后才退出，不受影响；`transport` 内部使用的作用域须自行确认，例如 Python 3.13.9 的 `asyncio.TaskGroup` 因组内异常退出时，会撤销并重新请求调用开始前的取消。调用期间撤销了调用开始前的取消时，此后新来的取消可能被当作传输失败，请求会被重发并可能再次计费。调用开始前已经撤销的取消不在上述入口保证之内：在 Python 3.12 上它仍可能在 `transport` 中送达，`transport` 原样抛出时照常传播，改写成可重试的 `httpx.HTTPError` 时请求可能被重发。SDK 识别出取消后抛出的是新的 `CancelledError`，原取消携带的消息不保留：调用外层的 anyio `fail_after` 到期、`transport` 又改写了这次取消时，调用方得到的是 `CancelledError` 而不是 `TimeoutError`，`move_on_after` 也不会吞下它（anyio 4.9.0、4.16.0 下实测；`asyncio.timeout` 不受影响）。`transport` 吞下取消后交回完整回答，或把取消改写为 `httpx.HTTPError` 及其子类以外的异常时，SDK 不作识别。

每次决定重试时，SDK 在日志记录器 `godwit` 上写一条 WARNING，例如 `chat attempt 1 of 3 failed with ConnectError; retrying in 1.500 s`，只含操作名、尝试序号、总次数、httpx 异常类名与等待秒数，不含地址、密钥、请求与回答内容；记录之后若剩余时间已用完、本地时限到期或调用被取消，这次重试不会发出。应用未配置日志时，这条记录由 Python 写到标准错误。模型结果与所有 SDK 异常的 `attempts` 为 SDK 发出的尝试次数，含首次与连接池等待时就失败的尝试，不等于网关的调用次数或上游的计费次数；管理方法的成功结果不带该字段，其重试只见于日志。

重试发送首次生成的同一请求，只改 `X-Godwit-Deadline` 与超时；首次发送之后修改传入的消息等对象，不影响重试。回答读到一半断开时，网关上的那次调用可能已经完成并计费；重试是一次新的调用，有自己的 `call_id`，模型调用可能因此重复消耗额度。重试用尽后抛出 `GodwitTransportError`，结果可能未知；是否在作业层面重投由调用方按业务幂等决定，不要在 SDK 之外再包一层立即重试。

## 异常

所有 SDK 异常继承 `GodwitError`。公共属性为 `status_code`、`outcome`、`code`、`call_id`、`body_text` 与 `attempts`（SDK 发出的尝试次数，直接构造的异常为 `None`）。没有回答时状态和头信息为 `None`，正文为空。诊断正文保留首尾，总长最多 2048 字符；异常字符串只含固定类型和状态。服务端仍负责不输出其私有凭据与代理信息。

### 诊断脱敏边界

SDK 对已知的 `api_key`、`admin_token` 逐字匹配并替换三种形式：原文、`json.dumps` 生成的 JSON 字符串转义形式、`quote(key, safe="")` 生成的整体 URL 编码形式。正文可解析为合法 JSON 时，先解码一层，再对字段名和字符串值做匹配；解析失败时仍只匹配上述字面形式。

这不能视为全面脱敏保证。其他编码或转义形式，例如畸形 JSON 中的部分 Unicode 转义或 `\/`、部分或小写 URL 编码、HTML 实体、非 UTF-8 编码正文，以及只回显部分 key，都不保证被替换。正文的字符解码取决于 HTTP 客户端；非 UTF-8 正文能否匹配还取决于响应是否正确声明编码。响应头派生的 `call_id`、`outcome` 只做上述字面匹配，不做 JSON 解码；管理接口 `code` 则对从 JSON 正文中解析出的错误码做字面匹配，不再解码嵌套的转义内容。这些字段同样不保证全面替换。

将 `body_text` 等诊断字段写入日志、数据库或报告前，应按自身要求另行处理；只记录 `code`、`call_id` 等必要结构字段时，也须核验其来源和内容，不能因其结构化就认定不含密钥。

### 模型异常映射

模型调用异常的 `code` 只取 `no_sources`、`retry_exhausted`、`stalled`、`deadline_exceeded`、`result_invalid`、`internal_error` 六个原因码；另有 `model_not_found`，只在结局为 `refused` 或没有结局头、状态码为 404 且错误体 `code` 为 `model_not_found` 时取，此时抛出 `ModelNotFoundError`（`RequestRejectedError` 的子类，没有 `reason` 与 `retry_after_s`）。另有 `project_required`，只在结局为 `refused` 或没有结局头、状态码为 400 且错误体 `code` 为 `project_required` 时取，异常为 `RequestRejectedError`。另有 `model_not_allowed`，只在结局为 `refused` 或没有结局头、状态码为 403 且错误体 `code` 为 `model_not_allowed` 时取，异常为 `PermissionDeniedError`。另有 `project_full`，只在结局为 `refused` 或没有结局头、状态码为 429 且错误体 `code` 为 `project_full` 时取，此时抛出 `ProjectFullError`（`RequestRejectedError` 的子类，`retry_after_s` 取自 `Retry-After`，缺失时为 `None`；SDK 不自动重试它）。团队额度另有三个原因码，同样只在结局为 `refused` 或没有结局头且状态码相符时取：429 的 `budget_exceeded` 抛 `BudgetExceededError`（`RequestRejectedError` 的子类，`retry_after_s` 取自 `Retry-After`，缺失时为 `None`），403 的 `model_unpriced` 抛 `PermissionDeniedError`，503 的 `budget_log_unwritable` 抛 `GatewayUnavailableError`，其 `reason` 为该原因码。错误体的其他字符串 `code`（例如 `server_overloaded`、`rate_limit_exceeded`，或结局为 `request_rejected` 的上游 `model_not_found`）不会作为原因码，异常的 `code=None`。

模型失败按结局头、原因码、状态码的顺序映射：

| 依据 | 异常 |
| --- | --- |
| `refused` 或无结局头的 404，且错误体 `code` 为 `model_not_found` | `ModelNotFoundError` |
| `refused` 或无结局头的 429，且错误体 `code` 为 `project_full` | `ProjectFullError` |
| `refused` 或无结局头的 429，且错误体 `code` 为 `budget_exceeded` | `BudgetExceededError` |
| `refused` 或无结局头的 403，且错误体 `code` 为 `model_unpriced` | `PermissionDeniedError` |
| `refused` 或无结局头的 503，且错误体 `code` 为 `budget_log_unwritable` | `GatewayUnavailableError` |
| `exhausted`、`stalled`；或 `no_sources`、`retry_exhausted`、`stalled`；或无上述信息的 503 | `GatewayUnavailableError` |
| `deadline_exceeded` 结局或原因码 | `CallDeadlineExceeded` |
| `result_invalid` 结局或原因码 | `ResultInvalidError` |
| `internal_error`；或无上述信息的其他 5xx | `GatewayInternalError` |
| `refused`、`request_rejected` 中的 401，或无上述信息的 401 | `AuthenticationError` |
| 同类的 403 | `PermissionDeniedError` |
| 其他拒绝及无结局/原因码的 3xx、其他 4xx，含 422 | `RequestRejectedError` |
| 未收到完整 HTTP 回答，重试已用尽、不适用、截止预算不足或本地时限到期；回答收全后发生传输错误；内容编码无法解码（见[传输失败的重试](#传输失败的重试)） | `GodwitTransportError` |
| 2xx 但无法解析或缺少必需结构 | `ResponseFormatError` |

SDK 不跟随重定向；未带结局头与合法原因码的 3xx 回答映射为 `RequestRejectedError`。

显式 `refused` 或 `request_rejected` 不因状态为 5xx 而变成网关暂不可用。未知显式结局返回 `GodwitError`，防止把不认识的结果自动当成可重试。

`GatewayUnavailableError` 额外包含 `reason` 和 `retry_after_s`。原因优先取错误体中六个合法原因码之一或 `budget_log_unwritable`，其次取结局头，两者缺失为 `None`。缺少或非法的 `Retry-After` 得到 `None`，不是 0；合法 0 表示无需由这个头增加等待。调用方自行决定是否延期重投，SDK 不对完整回答重试。`CallDeadlineExceeded` 与 `ResultInvalidError` 不应被通用的立即重试循环吞掉。

## 管理方法

管理方法的路由、请求与回答 Schema、错误原因码见 [统一管理契约](../../api/admin/openapi.yaml)，离线测试回放仓库 [共用用例](../../api/admin/cases/)。契约测试须在完整仓库 checkout 中执行，测试解析 YAML 与校验 Schema 额外使用预装的 pyyaml、jsonschema（`test` 可选依赖），不会增加 SDK 运行时依赖。

管理回答须必需字段齐全、类型正确，否则抛 `ResponseFormatError`。新版网关增加的字段、能力、权限和枚举值不算错误：多出的字段原样保留在返回的映射或 `body` 里，未见过的枚举值按原字符串返回。调用方判断枚举值时应留出“其他”分支；派生属性 `restored`、`revoked`、`ok` 遇到未知值为假。

`godwit.ADMIN_REASON_CODES` 是按字母排序的管理错误原因码元组，与管理契约中非浏览器专用路由声明的原因码一致。`AdminError.code` 保留服务端给出的值，因此也可能是元组之外的新原因码。

```python
import os
from godwit import Client

with Client(
    "http://127.0.0.1:8317",
    admin_token=os.environ["GODWIT_ADMIN_TOKEN"],
) as client:
    accounts = client.admin.accounts()
    counters = client.admin.counters()
    running = client.admin.calls(segment="running")
    failed = client.admin.calls(period="last:24h", outcome="exhausted", limit=20)
    recent = client.admin.events(sort_by="end", limit=5)
    if recent["events"]:
        detail = client.admin.event(recent["events"][0]["id"])
    status = client.admin.status()
    cleared = client.admin.clear_cooldown("example")
    restored = client.admin.restore("example")
    reloaded = client.admin.reload()
    print(restored.result, restored.restored)
    print(reloaded.ok, reloaded.skipped, reloaded.watch_errors)
```

以上写操作必须针对管理员有意操作的账号执行，解除冷却不会解除凭据锁或熔断；解除熔断只是让下一次调用试一次该账号，那次调用成功后熔断才关闭；恢复操作可能消耗上游恢复资源。管理方法只发送 `admin_token` 的 Bearer，不使用模型调用控制头。

| 方法 | 路由与返回 |
| --- | --- |
| `accounts()` | GET `/admin/v1/accounts`，完整只读 JSON 映射，顶层 `accounts`、`discovery_storage` 与 `snapshot_at`；每个账号的 `source_tags` 为账号源标签，`admission` 为 `{"active", "queued"}`（账号级准入计数，取代 `in_flight`、`queued`） |
| `account(account)` | GET `/admin/v1/accounts/{id}`，只读 JSON 映射：账号状态字段加 `snapshot_at`、`file` 与 `file_status`；账号名按单个路径段转义 |
| `calls(**filters)` | GET `/admin/v1/calls`，完整只读 JSON 映射，顶层含 `snapshot_at`、`window`、`total`、`offset`、`limit` 与 `rows`；筛选参数以关键字给出，值为 `None` 的省略，布尔值按 `true`/`false` 发送；`event`（事件 ID 或 `none`）与 `event_impact` 按所属事件筛选，此时行 `events` 给出该调用所属的全部事件，否则行 `events` 为 `None`（未计算）；`pricing_status`、`cost_missing`、`list_unpriced` 按计价结果筛选，`sort_by` 可取 `cost` 与 `list_cost`；`*_cost_micros` 的单位是 `currency` 的百万分之一，换算成 `display_currency` 时乘以字符串 `display_rate` |
| `calls_stats(**filters)` | GET `/admin/v1/calls/stats`，只统计已结束的调用，完整只读 JSON 映射，顶层含 `snapshot_at`、`window`、`bucket_ms`、`total`、`buckets`，带 `dimension` 时另含 `groups`；筛选参数同 `calls`（不含 `phase`、`measure`、`sort_by`、`order`、`offset`、`limit`，`segment` 不接受 `running`，否则 400），另可给 `dimension` 与 `while_full`；`adapter`、`category` 维度的分组不含 `waits` 键 |
| `call(call)` | GET `/admin/v1/calls/{id}`，完整只读 JSON 映射：行字段加尝试明细、尝试路径与摘要；`call` 可写成 `id@进程启动时刻`，按单个路径段转义；`events` 为该调用所属的事件，`[]` 表示不属于任何事件，`None` 表示无法判定 |
| `events(**filters)` | GET `/admin/v1/events`，完整只读 JSON 映射，顶层含 `snapshot_at`、`window`、`partial`、`events_config`、`total`、`offset`、`limit` 与 `events`；筛选参数 `account`、`model`、`project`、`ongoing`、`kind`（逗号分隔的字符串）、`period`、`start_time`、`end_time`、`sort_by`、`order`、`offset`、`limit` 以关键字给出，值为 `None` 的省略，其他关键字抛 `ValueError` |
| `event(event)` | GET `/admin/v1/events/{id}`，完整只读 JSON 映射，顶层含 `snapshot_at`、`window`、`partial`、`events_config`、`event`、`impacts` 与 `totals`；按单个路径段转义 |
| `counters()` | GET `/admin/v1/counters`，完整只读 JSON 映射，顶层 `counters` |
| `status()` | GET `/admin/v1/status`，完整只读 JSON 映射：版本、`process_start`、`snapshot_at`、`in_flight`、`queued`、`accounts`、`models_without_callable`、`running_projects` 与 `last_reload`（无重新加载请求时为 `None`） |
| `config()` | GET `/admin/v1/config`，完整只读 JSON 映射：去除密钥的生效配置，含模型、失败模式表、项目、调用方密钥清单（不含密钥值）与各开关；项目与密钥的 `origin` 为 `config`（配置文件）或 `store`（控制台管理） |
| `plugins()` | GET `/admin/v1/plugins`，完整只读 JSON 映射：顶层 `slots`，按槽位列出插件的 `id`、`builtin` 与 `enabled` |
| `pricing()` | GET `/admin/v1/pricing`，完整只读 JSON 映射：当前价格表。`models` 按上游模型给出参考价 `list_price` 与各账号实际采用的 `price`，价格是每百万 token 的整数，单位为记账货币 `currency` 的百万分之一，没有价格时为 `None`；另含展示汇率（`display_*`）、折算汇率 `conversion_rates`、目录与汇率的更新状态、`cost_log` 与 `unmatched_accounts`；`price_origin` 与 `list_price_origin` 说明价格写在配置文件（`config`）还是控制台（`store`），`overrides` 列出控制台里的全部设置（价格按保存时的货币给出，计价插件不支持网页设置时为 `None`），`account_rates` 列出各账号的官方价倍率；未启用计价时抛 `AdminError`，`code` 为 `pricing_unavailable` |
| `capabilities()` | GET `/admin/v1/capabilities`，完整只读 JSON 映射：`initialized`、`authenticated`、`must_change_password`、`actor`（令牌持有人的 `id`、`username`、`role`，或 `None`）、`features`（与 `plugins`/`config` 同源）与当前凭据有效 `permissions`；网关尚未创建首位管理员时只有 `{"initialized": False}`，读取其他键前先判断 `initialized` |
| `my_tokens()` | GET `/admin/v1/my/tokens`，完整只读 JSON 映射，顶层 `tokens`：令牌持有人的全部管理 API 令牌，每项含 `id`、`prefix`、`name`、`permissions`、`created_at`、`expires_at`（不过期时为 `None`）与 `status`（`active`、`revoked` 或 `expired`），不含明文 |
| `revoke_my_token(token_id)` | POST `/admin/v1/my/tokens/revoke`，`RevokeMyTokenResult` 含 `id`、`result`、`body` 与属性 `revoked`；`token_id` 取自 `my_tokens()` 的 `id`，不存在或不属于本人时抛 `AdminError`，`code` 为 `not_found` |
| `clear_cooldown(account)` | POST `/admin/v1/accounts/clear-cooldown`，`ClearCooldownResult` 含 `account`、`cleared`、`remaining`、`body` |
| `reset_breaker(account)` | POST `/admin/v1/accounts/reset-breaker`，`ResetBreakerResult` 含 `account`、`reset`、`breaker`、`body`；`reset` 为假表示当时没有开路，什么都没有改变；`breaker` 与账号列表中的同名对象相同 |
| `restore(account)` | POST `/admin/v1/accounts/restore`，`RestoreResult` 含 `account`、`result`、`quota`、`body` 与属性 `restored` |
| `refresh_models(account)` | POST `/admin/v1/accounts/refresh-models`，`RefreshModelsResult` 含 `account`、`result`（`succeeded` 或 `failed`）、`discovery`、`body`；同步等待，最长约 15 秒 |
| `create_account(account, definition, *, preset=None)` | POST `/admin/v1/accounts/create`，`AccountWriteResult` 含 `account`、`result`、`reload: ReloadResult`、`body` |
| `update_account(account, patch)` | POST `/admin/v1/accounts/update`，同上；对象递归合并、数组替换、null 删除 |
| `delete_account(account)` | POST `/admin/v1/accounts/delete`，同上；Codex 登录令牌记录保留 |
| `presets()` | GET `/admin/v1/presets`，`list[Preset]`，每项含 `id`、`adapter`、`description`、只读 `settings`、`auth`、`metering`、`suggested_models`、`top_up_url`、`low_balance`（`LowBalance` 或 `None`）、`group` 与只读的完整条目 `body` |
| `reload()` | POST `/admin/v1/reload`，`ReloadResult` 含 `results`、`watch_errors`、`body`，以及属性 `ok`、`skipped` |

**HTTP 200 不代表恢复或重新加载成功。** `restored` 仅在 `result == "restored"` 为真；其他结果包括 `not_restored`、`discarded`、`uncertain`、`adapter_error`、`panic`、`timeout`。`uncertain` 表示动作可能已经生效，必须先核实日志、账号状态与上游情况，再决定是否重试，不要立即再次调用恢复。`timeout` 后的迟到结果也可能仍会应用。

`ok` 仅在每个来源都是 `applied` 且 `watch_errors` 为空时为真；没有变化、列表为空且无 watch 错误时为真。逐来源对象为 `ReloadSource(source, result, reason)`；`skipped` 单列空文件等被跳过来源，避免把被误清空的配置当作已应用。其余来源结果为 `invalid`、`refused`、`failed`。管理错误回答抛 `AdminError`，`code` 为管理接口原因码，例如令牌持有人须先在控制台修改密码时为 `password_change_required`；非管理错误格式如未启用接口的 404，`code=None`。管理方法不使用模型异常映射，未收到回答仍抛 `GodwitTransportError`，不合法的成功回答抛 `ResponseFormatError`。

添加账号时，预设只补充 `adapter` 与 `settings` 初值；`definition` 既不含非空 `models`、也不含 `auto_models` 时，服务端在校验前补写 `auto_models: true`（账号不是模板账号且适配器能列出模型），`update_account` 不补写。凭据从应用的私有输入取得。同步和异步的方法及返回类型相同，例如：

```python
definition = {"models": ["example-model"], "credential": os.environ["UPSTREAM_CREDENTIAL"]}
created = client.admin.create_account("example", definition, preset="openai")
updated = client.admin.update_account("example", {"models": ["another-model"]})
print(created.account, created.result, created.reload.ok)
```

`definition` 与 `patch` 可含 `source_tags`（账号源标签列表，补丁中为 `None` 时移除）。写操作成功时 `result` 为 `applied`。`account_exists`、`account_changed`、`account_refused` 等错误保留在 `AdminError.code`；`reload_timeout` 或 `reload_unavailable` 表示账号文件可能已写入，须查询状态后决定后续动作。SDK 不校验上游凭据、不读取部署数据目录、不自动重试。

### 用户、分组、项目与 Key

下列方法需要管理员的令牌。读取与新建、修改返回只读 JSON 映射，类型为 `TeamUser`、`TeamGroup`、`TeamProject`、`TeamKey` 及其列表；删除、授权与禁用返回含 `result` 与 `body` 的结果对象。

| 方法 | 路由 |
| --- | --- |
| `team_users()`、`team_user(user_id)` | GET `/admin/v1/users`、`/admin/v1/users/{id}` |
| `disable_user(user_id)` | POST `/admin/v1/users/disable` |
| `change_user_access(user_id, **changes)` | POST `/admin/v1/users/access`；字段 `extra_sources`、`restrict_sources`、`extra_models`、`restrict_models` |
| `team_groups()`、`team_group(group)` | GET `/admin/v1/groups`、`/admin/v1/groups/{name}` |
| `create_group(group, **settings)`、`update_group(group, **changes)` | POST `/admin/v1/groups/create`、`/update`；字段 `description`、`source_access`、`model_access`、`members`（用户 ID），修改另有 `new_name` |
| `delete_group(group)` | POST `/admin/v1/groups/delete` |
| `team_projects()`、`team_project(project)` | GET `/admin/v1/projects`、`/admin/v1/projects/{name}` |
| `create_project(project, **settings)`、`update_project(project, **changes)` | POST `/admin/v1/projects/create`、`/update`；字段 `policy`、`deadline`、`models`、`accounts`、`max_concurrency`、`queue_limit`、`queue_wait_s` |
| `delete_project(project)` | POST `/admin/v1/projects/delete` |
| `grant_project_member(user_id, project)`、`revoke_project_member(user_id, project)` | POST `/admin/v1/projects/members/grant`、`/revoke` |
| `team_keys(*, owner=None, include_archived=None)`、`team_key(key_id)` | GET `/admin/v1/keys`、`/admin/v1/keys/{id}`；`owner` 为用户 ID |
| `disable_key(key_id)` | POST `/admin/v1/keys/disable`；禁用后不能重新启用 |
| `budgets()` | GET `/admin/v1/budgets`，`BudgetsAnswer`：全部团队额度 `rules` 及其当前周期的用量、标准 token 的权重 `token_weights`、展示汇率（`display_*`）、计数记录状态 `count_log` 与没有参考价的模型 `unpriced_models` |

字段以关键字给出：不写的字段不发送，值为 `None` 时发送 null，表示清除该项设置。修改方法至少要给一个字段，未知字段抛 `ValueError`。

```python
client.admin.create_group(
    "research",
    source_access={"source_tags": ["standard"]},
    model_access={"models": ["example-model"]},
)
client.admin.update_project("example-project", max_concurrency=4, deadline=None)
```

### 本人的授权源、项目、调用与 Key

| 方法 | 路由与返回 |
| --- | --- |
| `my_sources()` | GET `/admin/v1/my/sources`，`MySourcesAnswer`：本人可用的账号源及其状态，`summary` 为总数与当前可调用数 |
| `my_projects()`、`my_project(project)` | GET `/admin/v1/my/projects`、`/admin/v1/my/projects/{name}`，`MyProject`；`own_summary` 为本人近七天的调用汇总，账本不可用时为 `None` |
| `my_calls(**filters)` | GET `/admin/v1/my/calls`；筛选参数同 `calls`，不含 `account`、`adapter`、`skip_reason`、`event`、`event_impact`、`pricing_status`，`sort_by` 不接受 `cost`；费用只有参考价口径的 `list_cost_micros` |
| `my_calls_stats(**filters)` | GET `/admin/v1/my/calls/stats`；筛选参数同 `calls_stats`，不含上述六项与 `while_full` |
| `my_call(call)` | GET `/admin/v1/my/calls/{id}`；`call` 可写成 `id@进程启动时刻` |
| `my_keys(*, include_archived=None)`、`my_key(key_id)` | GET `/admin/v1/my/keys`、`/admin/v1/my/keys/{id}`，`MyKey` |
| `disable_my_key(key_id)` | POST `/admin/v1/my/keys/disable`；禁用后不能重新启用 |
| `my_budgets()` | GET `/admin/v1/my/budgets`，`MyBudgetsAnswer`：`own` 为本人与本人 Key 的额度，`shared` 为整个网关或本人可用项目的共用额度，其中的用量是全体共用者的合计 |

额度的 `cap`、`used`、`reserved` 与 `estimated` 按 `metric` 计：`list_cost` 是 `cap_currency` 的百万分之一，`tokens` 是加权后的标准 token，`requests` 是调用次数。`token_weights` 的权重是十进制字符串，计算时请用 `decimal.Decimal`。

本人无权查看的项目、Key 与调用同不存在的一样，抛 `code` 为 `not_found` 的 `AdminError`。新建用户、改角色、重置密码、重新启用用户，以及新建、派生、轮换 Key 与修改 Key 权限，新建、修改、删除与重置额度，改价与查看实时流量只能在控制台进行，SDK 不提供这些方法。

### Codex 登录

Codex 设备码登录由服务端执行，要求启用管理接口和 `codex` 插件。同步与异步均提供 `codex_login_start(account, models=None, *, auto_models=None, exclude_models=None, proxy=None, settings=None)`、`codex_login_relogin(account)`、`codex_login_status(session)`、`codex_login_cancel(session)`、`codex_login_wait(session, interval=5)`；`models` 可省略，省略且未给 `auto_models` 时由服务端补写。`codex_login_relogin` 为已有账号重新登录，只替换凭据，登录到的必须是原账号，否则以 `account_mismatch` 失败。前四个对应契约路由，等待方法按间隔查询至终态，不重试错误：

```python
started = client.admin.codex_login_start("example", ["example-model"])
print(started.verification_url, started.user_code)
result = client.admin.codex_login_wait(started.session)
if result.status == "done":
    print(result.account, result.plan_type)
```

在 15 分钟内完成浏览器操作，会话只在服务进程内存。返回对象为不可变的 `CodexLoginStarted` 与 `CodexLoginStatus`，后者有 `terminal` 属性，状态不是 `pending` 或 `writing` 时为真；未见过的新状态也算结束，`codex_login_wait` 随即返回；失败详情是 `error` 原因码，HTTP 错误仍抛 `AdminError`。取消仅影响 `pending`，`writing` 继续写入；`write_uncertain` 先查账号或重新加载确认。已有 `auth.json` 用 `create_account("example", {"adapter": "codex", "models": ["example-model"], "credential": auth_text})` 导入，文件文本从私有输入取得，不打印；首次使用续期后原处登录令牌作废。
