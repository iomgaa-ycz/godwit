# 迁移到 Godwit

本指南适用于原先直连上游，或在调用方内部维护重试层的程序。先部署并验证 Godwit 的私有配置，再替换调用层；本指南中的地址、模型与项目名均为示例。

## 划分职责

| 交给 Godwit | 留在调用方 |
| --- | --- |
| 单次调用内的重试、账号冷却和熔断；启用 `pricing` 时按每次尝试记录成本 | 预算控制、业务结算账本和业务幂等（要由网关执行用量上限时，启用 [`budgets`](deployment.md#团队额度)；业务结算账本和业务幂等仍由调用方负责） |
| 账号并发、排队和 RPM 准入 | 实验或作业的断点续跑与运行目录 |
| 调用截止时间与流等待保护 | 业务总期限、作业是否取消或延期 |
| 模型别名、模式及允许的模型回退 | 如何处理结果、是否接受回退模型 |
| 多调用方共享的账号与额度状态 | 作业级的延期重投与结果持久化 |

移除调用方围绕一次请求的快速重试与自动切换地址，避免把网关内部的一次尝试循环再包一层。收到网关不可用错误后，调用方可以按业务需要延期重投；这应是明确的作业调度决定，不能变成无上限的立即重试。

## 连接方式

使用现有 OpenAI 官方 Python SDK 时，把 `base_url` 指向网关的 `/v1`，使用调用方 key，并关闭其默认重试：

```python
import os
from openai import OpenAI

client = OpenAI(
    base_url="http://127.0.0.1:8317/v1",
    api_key=os.environ["GODWIT_API_KEY"],
    max_retries=0,
    timeout=330.0,
)
reply = client.chat.completions.create(
    model="example-model",
    messages=[{"role": "user", "content": "你好"}],
    extra_headers={
        "X-Godwit-Project": "example-project",
        "X-Godwit-Policy": "standard",
        "X-Godwit-Deadline": "300",
    },
)
```

普通 SDK 对错误的分类可能只看 HTTP 状态。需要网关身份和原因码时，使用其原始回答接口读取响应头，或换用 Godwit SDK：

```python
import os
from godwit import AsyncClient

async def answer():
    async with AsyncClient(
        "http://127.0.0.1:8317",
        api_key=os.environ["GODWIT_API_KEY"],
        project="example-project",
        deadline_s=300,
    ) as client:
        return await client.chat(
            "example-model",
            [{"role": "user", "content": "你好"}],
            temperature=0.2,
        )
```

Godwit SDK 的 `base_url` 使用服务根地址，不要加 `/v1`。System One 改为 `client.systemone(model, state, questions)`，其请求发送至 `/v1/systemone`。本版 SDK 不支持流式调用；传入 `stream`，即使为 false，也会抛 `ValueError`。需要流式时使用 HTTP 或支持该入站协议的 SDK，并考虑保活先写头的身份限制。

## 管理与启动脚本

启动命令使用 `godwit serve -config <文件>`，版本查询使用 `godwit version`，离线管理初始化与重置密码使用 `godwit admin init` 与 `godwit admin reset-password`。管理命令通过运行中的 HTTP 服务执行，参数与返回值见 [管理契约](../api/admin/openapi.yaml)。客户端从 `GODWIT_ADMIN_TOKEN` 读取以 `gwa_` 开头的个人管理 API 令牌（旧环境变量 `GODWIT_ADMIN_KEY` 与配置项 `admin.secret_env` 已移除），地址取 `-url`、`GODWIT_URL` 或默认回环地址。脚本可使用 `-json` 读取 stdout，并分别处理退出码 1（连接或格式等失败）、2（用法错误）、3（管理错误回答）、4（业务未成功）；0 表示成功。恢复结果不确定时先核实，不要自动重试。

升级网关时，同时升级各台机器上的 `godwit` 命令行。命令行严格核对回答的格式，旧命令行不认识新增的权限 `pricing.manage` 与价格来源字段：`pricing show` 会报 `invalid management response format` 并以 1 退出，使用带有新权限的令牌时 `capabilities` 与 `my tokens list` 也会如此。旧命令行也没有 `accounts reset-breaker`。

Codex 登录改用 `godwit codex login example -models example-model`，已有官方登录用 `godwit codex import example -models example-model /private/path/auth.json`。先启动服务、启用管理接口和 `codex` 插件；认证流量从服务端发出。按显示的网址与短码在 15 分钟内完成浏览器授权；会话只在内存，服务重启需要重新发起。登录成功或导入后由管理接口写账号并热加载，不再由命令行写部署目录。导入的登录由 Godwit 独占，首次续期会作废原处的 refresh token。

## 项目与密钥

每个调用方项目分配一个独立调用方 key，在私有 `static-keys` 配置中为它设置 `projects`。请求携带 `X-Godwit-Project`，Godwit SDK 对应 `project` 参数。没有项目授权的 key 不能使用该项目；项目头不能替代密钥。调用方只持有自己的 key，上游凭据保存在网关的私有账号文件中。部署者可要求某把 key 必须报项目（`no_project: reject`），此时不带项目的调用回答 400 `project_required`，SDK 抛 `RequestRejectedError`、`code` 为 `project_required`。

升级前检查私有 `static-keys` 配置：`projects` 里不能有 `none`，也不能有以 `~` 开头的项目名，否则服务拒绝启动，热加载则整次被拒绝并继续按旧配置服务；错误指出条目位置与 key 的 id，不显示项目名与 key。已有这类项目名时，先改成别的名字，再同步修改调用方的 `X-Godwit-Project` 与 SDK 的 `project` 参数。头为 `none` 的被拒调用不再在调用记录里留下声明项目（即 `X-Godwit-Project` 声明的值）；升级前已写入的记录不改写，其中的字面值 `none` 保持原样，只是存储内容。

自定义鉴权插件不得把身份标签 `project` 写成 `none`，否则该调用以内部错误结束；拒绝调用时也不得把声明项目交成 `none`。网关不替插件过滤这个值，违规时它会原样写进调用记录。

`policy` 对应 `X-Godwit-Policy`，省略时先取所报项目在 `projects:` 中的 `policy`，再取模型配置的 `policy`，否则用 `standard`；允许的模式与行为见下节。不要把原重试层的每一个内部参数搬进请求；先用服务端已配置的模式。SDK 不提供 BYOK 或缓存控制参数，也不在本地启动网关。

## 选择失败模式

需要尽量拿到结果、可以等待恢复的批处理与实验，选 `experiment`；需要快速返回的在线场景，选 `online`；其余先用 `standard`。对上游调用的重试、冷却、熔断和并发排队由网关执行；SDK 不对网关给出的完整回答重试，只在没有收到完整 HTTP 回答时有限重试（见 [SDK 说明](../sdk/python/README.md#传输失败的重试)）。

未指定模式时，先取所报项目的默认模式，再取所请求模型配置的 `policy`，都未配置则用 `standard`；项目默认不在模型的 `policies` 里时同样回答 400 `policy_not_allowed`。运营方可用模型的 `policies` 限制允许的模式；省略该列表时允许所有已注册模式。未知或不允许的模式会被拒绝（HTTP 400，`policy_not_allowed`）。`standard` 内置可用；`online`、`experiment` 须由服务端启用对应插件。选择规则见 [`selectPolicy` 与 `preparePolicies`](../internal/kernel/engine/policy.go)。

Godwit SDK 可在 `Client` / `AsyncClient` 构造时设 `policy="experiment"`，或在单次 `chat` / `systemone` 调用中传 `policy="online"` 覆盖；直接 HTTP 调用使用 `X-Godwit-Policy` 头。运营方定义的命名模式（如配置示例中的 `overnight`）也通过同一参数选择，具体名单和覆盖值以部署配置为准。

下表适用于普通账号池调用，列出三个原始模式的默认行为：内核 [standard 的 `mergePolicy`][standard-policy]、[online 的常量与 `Table`][online-policy]、[experiment 的常量与 `Table`][experiment-policy]。`standard` 的类型默认值来自 [Chat 的 `default*` 常量][chat-defaults]与 [System One 的 `default*` 常量][systemone-defaults]，表中「继承类型」均指这些值。一轮是按顺序尝试当前候选账号，启用回退时也包括回退模型的候选；同轮换账号不插入退避，轮数不等于请求次数（[`rounds` / `tryRound`](../internal/kernel/engine/loop.go)）。

| 行为 | `standard` | `online` | `experiment` |
| --- | --- | --- | --- |
| 重试预算与轮数 | 预算为 2 次重试，第 3 次计入预算的失败即耗尽；轮数不限 | 重试预算不限，最多 3 轮 | 重试预算与轮数均不限 |
| 哪些失败消耗预算 | 限流退让不计；未到达上游、暂时故障、源不可用计入 | 可重试失败不计预算，受轮数约束 | 可重试失败不计预算，受停滞等条件约束 |
| 指数退避起点 / 上限 | 继承类型：Chat 为 2 秒 / 30 秒；System One 为 0.5 秒 / 5 秒 | 1 秒 / 2 秒 | 继承类型，与 `standard` 相同 |
| 单次轮间等待上限 | 继承类型，均为 30 秒 | 8 秒 | 与停滞窗口相同，30 分钟 |
| 停滞窗口 | 300 秒（内核 [`stallWindow`](../internal/kernel/engine/stall.go)） | 300 秒 | 30 分钟 |
| 未传 `deadline_s` 时的网关截止时间 | 继承类型：Chat 无默认期限；System One 为 15 秒 | 继承类型，与 `standard` 相同 | 无默认期限，包括 System One |
| 一轮因容量不足无法派发时；账号分钟内最早可发送时刻不早于调用截止时，该候选按准入拒绝 | 本轮候选均无法派发且最后遇到准入拒绝时结束 | 同 `standard` | 退避后再等容量，仍受轮间等待上限、停滞和期限约束 |
| 模型回退 | 不启用 | 启用运营方为所请求模型配置的 `fallback` 列表 | 不启用 |
| 上游普通请求拒绝（`RequestRejected`） | 不重试，直接返回 | 不重试，直接返回 | 允许重试；同一调用累计第 15 次该类拒绝时返回该拒绝，不再重试 |

退避由非限流退让失败的累计次数驱动，逐步翻倍，乘以 0.8～1.2 的随机系数后再次封顶；轮间等待取退避、无可用候选且没有半开探测在途时的最近恢复时间、未使账号冷却的失败所给 `Retry-After` 中的最大值。冷却主导的等待还会加少量随机延迟，最多为该等待的四分之一且不超过 2 秒，并受轮间等待上限约束。需要等待的时长超过表中上限时，网关会放弃本次调用，不会截短上游要求的等待后抢先重试（[`backoff` / `roundWait` / `jitteredCooldownWait`](../internal/kernel/engine/wait.go)、[`rounds`](../internal/kernel/engine/loop.go)）。调用设有截止时间时还有第二个放弃条件：本轮所需的等待结束时刻不早于截止时刻时，网关同样不等待，立即结束并给出完整的等待时长。

三种模式都会先尝试有空位的同模型账号，也都可能按账号的 `queue_limit`、`queue_wait` 排队；同模型账号都满时，调用在本轮这些账号的队里一起等，哪个账号先空出就由它放行（会话粘滞保留下来、排在第一位的调用只等自己的账号）；一次这样的等待最多等这些账号中最长的 `queue_wait`，其中有一个为 0（不限）就不限，到时仍挂着这次等待的账号各记一次 `queue_wait` 跳过；一起等的调用只在一个账号上占 `queue_limit` 名额，即组内顺序上第一个名额未满的账号，同组能同时等待的调用数仍是各账号 `queue_limit` 之和，`admission.queued` 含同时挂在这里、占别的账号名额的等待调用，可以大于 `queue_limit`；当前账号并发已满、组内后面某个账号有空位但本分钟预约已满时，调用占那个空位等分钟，不再在当前账号上排队，所需等待超过那个账号可等的上限时改在其余账号排队；`online` 不保证完全不排队。表中容量动作处理的是队列已满、等待到期等导致准入被拒之后的选择，`experiment` 不会绕过账号并发、队列或 RPM 限制；RPM 预约只在发送时刻早于调用截止时成立，不早于截止的预约按该候选的准入拒绝处理（[`admitAttempt` / `laneGroup`](../internal/kernel/engine/admit.go)、[`Limits`](../internal/kernel/admission/limits.go)、[`takeLocked`](../internal/kernel/admission/lane.go)）。

停滞窗口不是调用总时长上限：只有本次调用累计的无进展时间超过窗口，且同模型在该窗口内也没有成功尝试时，才判停滞；无进展时间包含等待，以及不计预算的失败尝试耗时（[`unproductive` / `stall`](../internal/kernel/engine/stall.go)）。除此以外，预算或轮数耗尽、拒绝次数达到上限、没有可恢复候选、轮间等待过长、轮间等待结束时刻不早于截止时间、账号分钟内没有截止之前可等的位置、截止时间到达、调用方断开或不可重试错误，都会结束调用。不限重试次数不保证一直等到成功。

表中普通请求拒绝不包括安全拒答：内容释放前，安全拒答会排除本次调用中的该账号与模型组合，尝试其余候选；全部拒答时结束，不走普通请求拒绝的次数上限。结果校验失败和已释放流的错误也不套用该重试表（[`failureRule` / `retriable` / `tryRound`](../internal/kernel/engine/loop.go)、[`rejectSafety`](../internal/kernel/engine/refusal.go)）。

同一模型只有一个可用账号、且没有启用可用的回退模型时，网关没有其他账号可切换，只能在模式允许的范围内等待该账号恢复；若恢复需要人工修正凭据等、没有已知恢复时间，也可能直接结束。需要切换余地时，由运营方配置多个账号或回退模型；回退列表还须配合启用回退的模式，例如 `online`（[`poolView`](../internal/kernel/engine/source.go)）。

使用 `experiment` 时，`deadline_s` 可不设，或设为作业可接受的上限；所需等待结束不早于截止时，网关不再等待，立即返回带 `retry_after_s` 的 `GatewayUnavailableError`。有显式截止时，分钟内没有截止之前位置的账号按准入拒绝。显式期限优先于项目默认值，项目默认值优先于模式默认值；单次传 `None` 会继承客户端构造值，不能清除已有期限。SDK 首次请求的读取超时为有效 `deadline_s` 加 30 秒，未设置时无读取超时（[`Controls.override`](../sdk/python/src/godwit/_controls.py)、[`_model_request`](../sdk/python/src/godwit/_client.py)、网关 [`scoped`](../internal/kernel/engine/call.go)）；传输失败重试的截止头与本地时限见 [SDK 说明](../sdk/python/README.md#传输失败的重试)，选择建议见下文[截止时间](#截止时间)。

网关放弃后，按[异常与处置](#异常与处置)保存作业状态；对 `GatewayUnavailableError`，根据 `retry_after_s` 延期重投，为 `None` 时自行退避。这属于作业调度决定，不能再包成立即重试循环；期限、请求拒绝、结果校验等错误按各自异常处理。

[standard-policy]: ../internal/kernel/engine/policy.go
[online-policy]: ../plugins/policy/online/online.go
[experiment-policy]: ../plugins/policy/experiment/experiment.go
[chat-defaults]: ../plugins/kind/chat/chat.go
[systemone-defaults]: ../plugins/kind/systemone/systemone.go

## 异常与处置

| 原自建异常类别 | Godwit SDK 异常 | 调用方处置 |
| --- | --- | --- |
| 有来源但暂时没有可用源（冷却、熔断、准入受限）、重试耗尽、停滞、轮间等待结束时刻不早于截止时间、账号分钟内最早可发送时刻不早于截止时间 | `GatewayUnavailableError` | 保存作业状态；有 `retry_after_s` 时至少等待该时长再考虑重投，无值时自行退避 |
| 请求的模型及其回退链都没有账号服务 | `ModelNotFoundError` | 核对模型名写法与账号的 `models`；重投无济于事，不要延期重投 |
| 网关以 `deadline_exceeded` 结局或原因码回答单次调用超过约定期限 | `CallDeadlineExceeded` | 记录失败或按业务重新调度；需要更长期限时明确调整 `deadline_s`。所需等待放不进截止时间时得到的是带 `retry_after_s` 的 `GatewayUnavailableError`，不是 `CallDeadlineExceeded`；账号分钟内没有截止之前的位置时同样如此。SDK 的本地时限先到期时没有网关的回答，得到的是 `GodwitTransportError` |
| 回答不完整或不合格 | `ResultInvalidError` | 保存证据并检查输入、模型和业务要求，避免无条件重投 |
| 密钥缺失或错误 | `AuthenticationError` | 修正调用方 key |
| 权限拒绝 | `PermissionDeniedError` | 核对项目、模式及部署授权 |
| 所报项目用满并发上限且队列已满或排队超时（429 `project_full`） | `ProjectFullError` | `RequestRejectedError` 的子类；按 `retry_after_s` 等待后再发，或请部署者调整项目的 `max_concurrency`、`queue_limit`、`queue_wait` |
| 命中的团队额度已用满（429 `budget_exceeded`） | `BudgetExceededError` | `RequestRejectedError` 的子类；`retry_after_s` 是到额度重置的秒数，为 `None` 表示不会自动重置。等到重置后再发，或请管理员调整额度，不要立即重投 |
| 命中按参考成本计的额度，而模型没有参考价（403 `model_unpriced`） | `PermissionDeniedError` | 请部署者为该模型补上全局价，见[参考价与缺价的模型](deployment.md#参考价与缺价的模型) |
| 额度的计数流水写不进去，且部署者要求此时拒绝（503 `budget_log_unwritable`） | `GatewayUnavailableError` | 网关磁盘恢复后自动解除；自行退避后重投 |
| 请求被拒绝 | `RequestRejectedError` | 检查参数与上游限制，修正后再发 |
| 网关内部故障 | `GatewayInternalError` | 保留 `call_id`，交管理员排查 |
| 连接失败、回答中断、超时，SDK 重试已用尽、不适用或时限已到 | `GodwitTransportError` | 结果可能未知，模型调用可能已在网关完成并计费；`attempts` 为 SDK 发出的尝试次数，按业务幂等与期限决定是否重投 |
| 2xx 但回答结构不合法 | `ResponseFormatError` | 保留诊断并核对接口版本或代理返回内容 |

模型调用异常的 `code` 只接受六个原因码：`no_sources`、`retry_exhausted`、`stalled`、`deadline_exceeded`、`result_invalid`、`internal_error`；另有 `model_not_found`，只在结局为 `refused` 或没有结局头、状态码为 404 且错误体 `code` 为 `model_not_found` 时取，此时抛出 `ModelNotFoundError`。另有 `project_required`，只在结局为 `refused` 或没有结局头、状态码为 400 且错误体 `code` 为 `project_required` 时取，异常为 `RequestRejectedError`。另有 `model_not_allowed`，只在结局为 `refused` 或没有结局头、状态码为 403 且错误体 `code` 为 `model_not_allowed` 时取，异常为 `PermissionDeniedError`：所报项目的模型名单里没有这个模型。另有 `project_full`，只在结局为 `refused` 或没有结局头、状态码为 429 且错误体 `code` 为 `project_full` 时取，此时抛出 `ProjectFullError`，`retry_after_s` 取自 `Retry-After`。团队额度的 `budget_exceeded`（429）、`model_unpriced`（403）与 `budget_log_unwritable`（503）同样只在结局为 `refused` 或没有结局头且状态码相符时取，异常见上表。其他错误体 `code`（例如厂商码 `server_overloaded`、`rate_limit_exceeded`，或结局为 `request_rejected` 的上游 `model_not_found`）不会作为原因码，`code=None`。`GatewayUnavailableError.reason` 优先取合法原因码；没有合法原因码时取 `X-Godwit-Outcome` 的结局种类（通常为 `exhausted` 或 `stalled`）；两者都缺失时为 `None`。`retry_after_s=None` 表示网关不知道何时可以再试，不表示立即可重试；合法的 0 则保留为 0。因轮间等待结束时刻不早于截止时间而结束时，错误体的 `message` 是固定说明 `no account can serve this model before the call's deadline`，与默认的 `no account can serve this model now` 不同，`code`、`reason` 与 `retry_after_s` 不变。SDK 不对完整回答重投。

异常映射依次使用 `X-Godwit-Outcome`、错误体原因码、状态码。仅凭 422 不能断言结果无效，上游拒绝请求也可能是 422；仅凭 504 也不能断言调用截止，带 `request_rejected` 结局的回答仍为请求错误。

## 截止时间

根据一次完整回答的常见耗时、允许的排队与内部重试余量选择 `deadline_s`，并使它小于作业剩余总时间。例如总预算六分钟、愿意给调用五分钟时可设为 300 秒。不要把旧客户端几秒钟的读取超时照搬过来，这会在网关治理仍进行时断开连接。截止短于可能的冷却时，调用不会等到截止，而是立即得到带 `retry_after_s` 的 `GatewayUnavailableError`。截止短于账号分钟内最早可发送时刻时，同样立即得到带 `retry_after_s` 的 `GatewayUnavailableError`。

Godwit SDK 连接超时为 10 秒，有截止时间时首次请求的读取超时为 `deadline_s + 30` 秒，传输失败的重试以发送前的剩余秒数为截止头，整次调用的本地时限为 `deadline_s + 30` 秒（异步客户端到期取消，同步客户端不保证）；无截止时间时不设读取超时，连接半开可能导致长时间挂起。服务器仍可使用自己的默认期限。批处理程序宜显式设置 `deadline_s`，并在作业层另设总期限。项目、模式与截止时间可在单次调用覆盖构造默认值。

## 计价与排查

实际模型可能因回退而变化。优先以 `X-Godwit-Model`（SDK 的 `gateway_model`）匹配调用方价格表，以 `X-Godwit-Upstream-Model`（`upstream_model`）核对上游型号；回复体的 `model` 是上游原值，不保证等于请求别名。缺失模型头时，例如缓存重放，按调用方自己的规则使用请求模型或不计价，不要凭空填上游型号。

回答用量只覆盖回答所属尝试，失败或丢弃的尝试也可能消耗 token。按回答用量维护的账本不是上游完整成本账单，预算必须为此留余量。SDK 不承担预算与价格表。网关启用[计价插件](deployment.md#计价与成本)后，会按每次尝试的实际用量记下成本，包括失败和丢弃的尝试；它只记账，不执行预算；要由网关执行用量上限，启用[团队额度](deployment.md#团队额度)。

将 `call_id` 与作业项关联保存，故障时把它交给网关管理员查日志；`upstream_request_id` 用于进一步核对上游。不要保存凭据或代理地址作为诊断信息。SDK 的诊断字段只替换已知密钥的几种字面形式，不保证全面脱敏，写入日志、数据库或报告前须按自身要求处理，结构字段也须核验，详见 [SDK 诊断脱敏边界](../sdk/python/README.md#诊断脱敏边界)。账号头默认不开放，也不应成为业务的路由依据。

## 小批量切换

先用少量可重复的业务输入验证回答结构、实际模型、用量、项目权限和异常处置，再逐步迁移并发作业。保留原运行目录、断点与成本账本，让调用层替换可以独立回退。真实上游请求、费用与部署动作按部署者的授权执行。

## 自动模型与未知模型

账号文件可以写 `"auto_models": true`，让账号以上游列出的模型补充所服务的模型，`exclude_models` 去掉其中不想要的名字。升级到带自动模型的版本时注意：

- 已有账号文件不写这两个字段，行为与此前相同；只有显式开启的账号才以发现的名字服务。
- 开启后到第一次发现成功之前，账号只服务手写条目。其中最初一段（最长 5 分钟）是「服务集未定」，此期间请求未知模型得到 503 `no_sources` 而不是 404 `model_not_found`，之后恢复 404。调用方不应把 503 当作模型不存在的证据；可按 `retry_after_s` 延期重投。
- 经管理接口新建或导入账号时省略 `models` 且不写 `auto_models`，服务端会补写 `"auto_models": true`，前提是账号不是模板账号且适配器能列出模型，两个前提任一不满足时请求仍以 `models: required` 失败。Codex 登录省略 `models` 时同样补写；登录不产生模板账号，`codex` 适配器不能列出模型时以 `auto_models: unsupported by adapter` 失败。`accounts/update` 不补写。漏写 `models` 的新建请求因此不再失败，而是把上游列出的名字都拿来服务，部署者应查看账号视图并按需写排除模式。
- 模型可能因好列表变化离开服务集；已经发出的尝试其失败回写整条不生效。发现结果与失败类别可从 `GET /admin/v1/accounts` 的 `discovery` 与顶层 `discovery_storage` 读到，或用 `POST /admin/v1/accounts/refresh-models` 立即重新发现。

## 团队额度

升级到带[团队额度](deployment.md#团队额度)的版本时注意：

- 不在 `plugins` 里列出 `budgets` 就没有任何额度，调用的结果与计价都不变。
- 升级前备份 `admin.state_dir`。新版本改写其中的快照格式，旧版本读到后拒绝启动；回退办法见[管理状态的升级与回退](deployment.md#管理状态的升级与回退)。
- 原来由调用方控制预算的程序可以保留自己的检查。启用额度后，它还会收到 429 `budget_exceeded`：这表示用量已满，不是上游限流；`Retry-After` 给出的时长过去之前，重投都会被拒。

## 第三方插件清单

插件清单 `contract.Manifest` 新增两个字段，升级到带这两个字段的版本前，自行编译进来的第三方插件必须补写 `Slots`：

- `Slots []string`：该插件会登记的槽位，值取十四个槽位名之一（`kind`、`upstream`、`strategy`、`policy`、`ingress`、`api`、`translator`、`cache`、`store`、`auth`、`transform`、`meter`、`observer`、`sink`），不得重复。**`Slots` 为 `nil` 即拒绝启动**：`pluginrt.New` 检查全部清单，包括没有写进配置的插件；未知槽位名、重复槽位同样使构造失败，错误信息给出插件 ID 与原因，不含配置内容。只提供服务、不登记任何槽位的插件写 `Slots: []string{}`，空切片合法，`nil` 不合法。
- `Builtin bool`：随发行版内置的插件为 `true`，第三方插件保持默认的 `false`，不影响运行，只用于区分来源。

声明必须与实际登记一致：`Apply` 期间登记到未声明的槽位，或 `Apply` 返回时实际登记的槽位集合与 `Slots` 不相等，该插件的 `Apply` 失败。启动时插件应用失败整次启动被拒；热载时该插件回滚到旧实例，整次热载被拒。`Republish` 只能登记 `Slots` 内的槽位，越界的一次 `Republish` 被拒绝，当前插件集合保持不变；它登记的键不得与同一插件在 `Apply` 里登记的键相同。链式槽位（`auth`、`transform`、`meter`、`observer`、`sink`）以插件 ID 为键，不能经 `Republish` 登记；`policy` 同样不能经 `Republish` 登记（其参数表须经配置校验，只能在 `Apply` 期间登记），在 `Republish` 中登记 `policy` 会使该次 `Republish` 整体被拒绝，当前插件集合保持不变。需要在 `Republish` 中登记的内容放在 `strategy` 这类以名字为键的槽位上。

内置的 `static-keys` 插件新增只读服务 `auth.keys`，由 `ListKeys` 返回各调用方 key 的 ID、可用项目、BYOK 标志与 `no_project` 的有效值（`KeyInfo.NoProject`，插件不报时管理接口显示 `null`），不含 key 值；不需要它的插件无需改动。

`contract.Call` 新增字段 `Pool`，由两部分组成，中间一个空格：调用所报项目写了 `accounts` 时为 `project/` 加项目名；本次调用有协议不可达的适配器时为 `protocol/` 加调用协议（即入站协议，如 `openai-chat`）。两者都没有时为空串，BYOK 调用也为空串。内置 `weighted` 策略把它并入轮转键，同一模型上可用账号不同的调用各用一条序列。自行编译进来的第三方策略若按模型维护轮转或计数，可同样把非空的 `Pool` 整个并入状态键。`Pool` 是不透明的键，只能整体比较，不要按空格或前缀拆分：项目名里可以有空格，也可以含 `protocol/`，拆分会把项目名拆错。不读它的插件无需改动。

上游适配器的 `Protocol()` 在登记进插件集合时先读一次，用于判定协议可达，尝试时照旧再读；同一实例须始终返回同一个值。`Apply` 中登记时 panic 的插件加载失败，计入 `apply_panic`；`Republish` 中登记时 panic，该次 `Republish` 失败，计入 `republish_panic`，原有部件不变。

自行编译进来的第三方 `Meter` 插件注意：调用成功而上游没有报任何用量时，收尾由 `Refund` 改为 `Settle`，结局为 `success`，此前没有 `Record`。照旧按 `Refund` 退还预留的插件，要在 `Settle` 里处理这种情形。对应的 Warn 日志由 `successful call with no usage, refunded whole; …` 改为 `successful call with no usage; …`，按原文匹配日志的脚本须同步修改。

## 按入站协议选账号

一次调用只用协议可达的账号：适配器协议等于入站协议、为空串，或插件集合里有从入站协议到它的翻译器。不可达的账号对这次调用不存在。升级到这一版本时注意：

- 只由不可达账号服务的模型，调用由 503 `no_sources` 改为 404 `model_not_found`。Chat 入站上不可达的是 `typesafe` 账号与没开对应翻译器的适配器的账号；除 BYOK 调用外，Chat 调用与模型列表（`GET /v1/models`）一致：BYOK 调用只用模板账号，模板账号不可达时模型不在列表里，调用却回 503（见本节末条）。SystemOne 入站上，内置适配器中不可达的是 `typesafe` 以外的账号（第三方适配器按自己的协议判定，协议为空串的对所有入站都可达），而模型列表按 Chat 入站计算，两者不一致：只由 OpenAI 兼容等账号服务的模型出现在列表里，SystemOne 调用它却回 404；只由 `typesafe` 账号服务的模型不在列表里，SystemOne 调用照常成功。SystemOne 调用方不要用模型列表判断能否调用。
- 同一模型既有可达账号又有不可达账号时（例如同一模型同时挂了 `typesafe` 账号与 OpenAI 兼容账号），此前可达账号全部冷却、而不可达账号没有冷却时，调用不等冷却结束，立即回 503 `no_sources`，一般不带 `Retry-After`；不可达账号也在冷却时，此前同样会按冷却到期时刻等待。升级后按只有可达账号时的规则处理：冷却剩余时间不超过所选模式的单次轮间等待上限（三个原始模式的默认值为 `standard` 30 秒、`online` 8 秒、`experiment` 30 分钟，见上文模式表），且这段等待在调用截止时间之前结束时，网关等到冷却结束再调用，调用因此变慢；否则回 503 并带 `Retry-After`。客户端超时短于这段等待的调用方会先超时。可达账号都回 Unsupported 时回 400（此前 503）；停滞判定不再把不可达账号上的成功算作进展。
- 同时启用 `typesafe` 与其他适配器的部署，Chat 与 SystemOne 两个入站的 `weighted` 池键各变一次（加上 `protocol/openai-chat` 或 `protocol/typesafe-systemone`），升级后开头几次选号的先后与之前不同。
- 漏开翻译器时，调用记录与计数里不再逐调用出现 `translator_missing` 跳过。不可达账号是某个模型的唯一来源时，配置错误从模型列表缺项与 404 看出；同一模型另有可达账号时，调用照常成功，不可达账号被静默略过，列表与调用都看不出。这时按适配器或账号看调用统计（`GET /admin/v1/calls/stats?dimension=adapter` 或 `dimension=account`）：有账号却一直没有出现在分组里的适配器，多半缺了从入站协议到它的翻译器；再用 `GET /admin/v1/plugins` 核对该翻译器已启用（`anthropic` 账号要 `chat-anthropic`，`codex` 账号要 `chat-responses`）。BYOK 调用不变，模板账号不可达时照旧记 `translator_missing` 并回 503。
