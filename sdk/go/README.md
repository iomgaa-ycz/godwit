# Godwit Go SDK

Godwit SDK 是网关 HTTP 接口的薄客户端，提供 Chat、System One 与全部管理接口。要求 Go 1.24 及以上，只用标准库，许可证为 Apache-2.0。

重试上游、冷却、熔断和排队都由网关完成。SDK 只在没有收到完整 HTTP 回答时有限重发，不缓存、不跟随重定向，也不从环境变量读取密钥或代理。行为与 [Python SDK](../python/README.md) 一致，由[共用行为场景](../../api/sdk/README.md)逐项检查。

## 安装

```sh
go get github.com/iomgaa-ycz/godwit/sdk/go
```

模块路径以 `/go` 结尾，包名是 `godwit`。

## 模型调用

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	godwit "github.com/iomgaa-ycz/godwit/sdk/go"
)

func main() {
	client, err := godwit.New("http://127.0.0.1:8317", godwit.Options{
		APIKey:   os.Getenv("GODWIT_API_KEY"),
		Project:  "example-project",
		Policy:   "standard",
		Deadline: 5 * time.Minute,
	})
	if err != nil {
		log.Fatal(err)
	}

	reply, err := client.Chat(context.Background(), godwit.ChatRequest{
		Model:    "example-model",
		Messages: []godwit.Message{{Role: "user", Content: "你好"}},
		Extra:    map[string]any{"temperature": 0.2},
	})
	if err != nil {
		log.Fatal(err)
	}
	if reply.Text != nil {
		fmt.Println(*reply.Text)
	}
	fmt.Println(reply.CallID, reply.GatewayModel, reply.UpstreamModel)
}
```

地址是服务根地址，不加 `/v1`，不能含凭据、查询与片段。`Client` 可以并发使用，建议整个程序共用一个。

| `Options` 字段 | 含义 |
| --- | --- |
| `APIKey` | 调用方 key，只用于模型调用 |
| `AdminToken` | `gwa_` 开头的个人管理 API 令牌，只用于管理接口 |
| `Project`、`Policy`、`Deadline` | 模型调用的默认项目、[失败模式](../../docs/migration.md#选择失败模式)与截止时间，分别对应 `X-Godwit-Project`、`X-Godwit-Policy`、`X-Godwit-Deadline`；空值或 0 表示不发送 |
| `MaxAttempts` | 含首次的总尝试次数；0 表示默认的 3 次，1 表示不重发 |
| `HTTPClient` | 换掉默认的 HTTP 客户端，例如为了配置代理或证书。SDK 用的是它的副本，始终不跟随重定向、不保存 Cookie；不要设置 `HTTPClient.Timeout`（超时会中断回答并触发重发），改用 `Deadline` 或 `context` |

请求里的 `Project`、`Policy`、`Deadline` 是指针：`nil` 沿用默认值，其他值只对这一次生效，可以用 `godwit.Ptr("other")` 取指针。空项目名、不是正数的截止时间等无效值在发送前报错。截止时间如果是配置里的秒数，用 `godwit.Seconds(1.5)` 换算，它会拒绝无穷大、非数值与超出范围的数。

采样参数、工具等其余字段放在 `ChatRequest.Extra`，消息的其余字段放在 `Message.Extra`，都原样发送。只支持非流式，`Extra` 里出现 `stream` 会报错。

`Text` 为 `nil` 表示回答没有正文，例如只有工具调用；用量字段为 `nil` 表示上游没有给出。完整回答在 `Raw`。

System One 的回答按问题名放在 `Answers`：

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	godwit "github.com/iomgaa-ycz/godwit/sdk/go"
)

func main() {
	client, err := godwit.New("http://127.0.0.1:8317", godwit.Options{APIKey: os.Getenv("GODWIT_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}
	reply, err := client.SystemOne(context.Background(), godwit.SystemOneRequest{
		Model:     "example-model",
		State:     map[string]any{"message": "今天天气很好"},
		Questions: map[string]any{"positive": map[string]any{"type": "noul", "instructions": "Is the mood positive?"}},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(reply.Answers["positive"]))
}
```

## 错误处理

发送之后的失败都是 `*godwit.Error`，用 `errors.Is` 判断种类，用 `errors.As` 取字段。发送前发现的参数错误是普通错误，不是 `*godwit.Error`。

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	godwit "github.com/iomgaa-ycz/godwit/sdk/go"
)

func main() {
	client, err := godwit.New("http://127.0.0.1:8317", godwit.Options{APIKey: os.Getenv("GODWIT_API_KEY")})
	if err != nil {
		log.Fatal(err)
	}
	_, err = client.Chat(context.Background(), godwit.ChatRequest{
		Model:    "example-model",
		Messages: []godwit.Message{{Role: "user", Content: "你好"}},
	})
	var failure *godwit.Error
	switch {
	case err == nil:
		fmt.Println("成功")
	case errors.Is(err, godwit.ErrGatewayUnavailable) && errors.As(err, &failure):
		fmt.Println("网关暂不可用：", failure.Reason)
		if failure.RetryAfter != nil {
			fmt.Println("建议等待的秒数：", *failure.RetryAfter)
		}
	case errors.As(err, &failure):
		fmt.Println(failure.StatusCode, failure.Code, failure.CallID, failure.BodyText)
	default:
		fmt.Println("参数错误：", err)
	}
}
```

| 种类 | 含义 |
| --- | --- |
| `ErrGatewayUnavailable` | 网关没有可用来源，或自己的重试已用尽 |
| `ErrCallDeadlineExceeded` | 网关侧的截止时间已过 |
| `ErrResultInvalid` | 上游没有给出有效结果 |
| `ErrGatewayInternal` | 网关内部错误 |
| `ErrAuthentication`、`ErrPermissionDenied` | 调用方 key 无效，或没有权限 |
| `ErrRequestRejected` | 请求本身被拒绝 |
| `ErrModelNotFound`、`ErrProjectFull`、`ErrBudgetExceeded` | 没有这个模型；项目的并发已满；调用所属的团队额度已达上限。三者同时匹配 `ErrRequestRejected`，后两者的 `RetryAfter` 为建议等待的秒数 |
| `ErrAdmin` | 管理接口返回错误，原因码在 `Code`，已知的原因码列在 `AdminReasonCodes` |
| `ErrTransport` | 没有收到完整回答 |
| `ErrResponseFormat` | 成功回答不是合法 JSON，或缺少必需字段 |

模型没有参考价而被额度拒绝时，错误匹配 `ErrPermissionDenied`，`Code` 为 `model_unpriced`；额度的计数无法写入而被拒绝时，错误匹配 `ErrGatewayUnavailable`，`Code` 与 `Reason` 为 `budget_log_unwritable`。

网关返回了 SDK 不认识的结局时，错误不匹配上面任何一种，字段仍然可读。

调用方的 `context` 取消或到期时，错误匹配 `ErrTransport`，同时匹配 `context.Canceled` 或 `context.DeadlineExceeded`。

错误与日志里的 `APIKey`、`AdminToken`，以及管理请求中账号的 `credential` 与 `proxy`，会替换成 `[REDACTED]`，覆盖原文、JSON 转义与 URL 编码几种形式。其他编码或只有一部分的密钥不保证替换，把 `BodyText` 写进日志前请按自己的要求再处理。

## 重发

没有收到完整 HTTP 回答时（连不上、连接中断、读到一半断开、超时），SDK 重发同一请求，只用于模型调用与管理接口的读取。管理接口的写入只发一次。收到完整回答就不重发，429 与 503 也一样。

第 k 次重发前等待 `min(2 × 2^(k−1), 30) × (0.5 + r)` 秒，`r` 是 0 到 1 的随机数。设置了 `Deadline` 时，每次发送都把剩余时间告诉网关，剩余时间不够就不再重发；整次调用在截止时间过后 30 秒由本地结束。没有设置 `Deadline` 的模型调用不设读取超时，批处理建议显式设置，或给 `context` 加期限。管理接口每次尝试最长 150 秒。

每次重发前用 `slog.Default()` 写一条警告，只含操作名、次数、故障类别与等待时间。

- 读到一半断开的模型调用可能已经在网关完成并计费，重发是一次新的调用。
- Go 的 `net/http` 在复用的空闲连接恰好被服务端关闭时，会自己重发 GET 请求。这次重发发生在 SDK 之下，不计入 `Attempts`，也没有日志；它只影响管理接口的读取。模型调用是 POST，`net/http` 只在确定服务端没有处理过请求时才换连接重发，不会重复执行。

## 管理接口

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	godwit "github.com/iomgaa-ycz/godwit/sdk/go"
)

func main() {
	client, err := godwit.New("http://127.0.0.1:8317", godwit.Options{AdminToken: os.Getenv("GODWIT_ADMIN_TOKEN")})
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	failed, err := client.Admin.Calls(ctx, &godwit.CallsParams{
		Period:  godwit.Ptr("last:24h"),
		Outcome: godwit.Ptr("exhausted"),
		Limit:   godwit.Ptr(int64(20)),
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, call := range failed.Rows {
		fmt.Println(call.ID, call.Status)
	}

	created, err := client.Admin.CreateAccount(ctx, godwit.CreateAccountRequest{
		Account: "example",
		Preset:  godwit.Ptr("openai"),
		Definition: map[string]any{
			"models":     []string{"example-model"},
			"credential": os.Getenv("UPSTREAM_CREDENTIAL"),
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(created.Result, created.Reload.OK())

	started, err := client.Admin.CodexLoginStart(ctx, godwit.CodexLoginRequest{Account: "example-codex"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(started.VerificationURL, started.UserCode)
	login, err := client.Admin.CodexLoginWait(ctx, started.Session, 5*time.Second)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(login.Status)
}
```

`client.Admin` 覆盖[管理契约](../../api/admin/openapi.yaml)中除浏览器专用路由外的全部操作：

| 用途 | 方法 |
| --- | --- |
| 账号 | `Accounts`、`Account`、`CreateAccount`、`UpdateAccount`、`DeleteAccount`、`ClearCooldown`、`ResetBreaker`、`Restore`、`RefreshModels`、`Presets` |
| 调用与事件 | `Calls`、`CallsStats`、`Call`、`Events`、`Event` |
| 网关状态 | `Status`、`Config`、`Plugins`、`Pricing`、`Counters`、`Capabilities`、`Reload` |
| 用户 | `TeamUsers`、`TeamUser`、`ChangeUserAccess`、`DisableUser` |
| 分组 | `TeamGroups`、`TeamGroup`、`CreateGroup`、`UpdateGroup`、`DeleteGroup` |
| 项目 | `TeamProjects`、`TeamProject`、`CreateProject`、`UpdateProject`、`DeleteProject`、`GrantProjectMember`、`RevokeProjectMember` |
| 团队额度 | `Budgets`、`MyBudgets` |
| 全部用户的 Key | `TeamKeys`、`TeamKey`、`DisableKey` |
| 本人的账号源、项目与调用 | `MySources`、`MyProjects`、`MyProject`、`MyCalls`、`MyCallsStats`、`MyCall` |
| 本人的 Key 与令牌 | `MyKeys`、`MyKey`、`DisableMyKey`、`MyTokens`、`RevokeMyToken` |
| Codex 登录 | `CodexLoginStart`、`CodexLoginRelogin`、`CodexLoginStatus`、`CodexLoginCancel`、`CodexLoginWait` |

- 收到 HTTP 200 不代表操作成功。恢复看 `Restored()`，重新加载看 `OK()` 与 `Skipped()`，登录看 `Status`。`Restore` 的结果是 `uncertain` 时，动作可能已经生效，先核实再决定是否重试。
- `ResetBreaker` 让熔断中的账号由下一次调用试一次，那次调用成功后熔断才关闭；`Reset` 为假表示当时没有开路，什么都没有改变。
- 写入没有收到完整回答（`ErrTransport`）时可能已经生效，先查询状态。
- 状态、结果等枚举值都是字符串，新版网关可能返回文档之外的值，判断时请留出其他分支。新增的字段保留在各回答的 `Raw`。
- 时间都是 RFC 3339 字符串。
- 费用字段（`CostMicros`、`ListCostMicros` 等）是整数，单位为记账货币 `Currency` 的百万分之一，没有金额时为 `nil`；换算成 `DisplayCurrency` 时乘以字符串 `DisplayRate`。网关未启用计价时，`Pricing` 返回的错误的 `Code` 为 `pricing_unavailable`。
- `Pricing` 的 `PriceOrigin` 与 `ListPriceOrigin` 说明价格写在配置文件（`config`）还是控制台（`store`）；`Overrides` 列出控制台里的全部设置，其中的价格按保存时的货币给出，计价插件不支持网页设置时为 `nil`。改价只能在控制台进行，实时流量只在控制台显示。
- `Budgets` 要用管理员的令牌，`MyBudgets` 只涉及令牌持有人。额度的 `Cap`、`Used`、`Reserved` 与 `Estimated` 按 `Metric` 计：`list_cost` 是 `CapCurrency` 的百万分之一，`tokens` 是加权后的标准 token，`requests` 是调用次数。`TokenWeights` 的权重是十进制字符串。新建、修改、删除与重置额度只能在控制台进行。

### 用户、分组、项目与 Key

用户、分组、项目与全部用户的 Key 要用管理员的令牌；`My` 开头的方法只涉及令牌持有人本人。

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	godwit "github.com/iomgaa-ycz/godwit/sdk/go"
)

func main() {
	client, err := godwit.New("http://127.0.0.1:8317", godwit.Options{AdminToken: os.Getenv("GODWIT_ADMIN_TOKEN")})
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	_, err = client.Admin.CreateGroup(ctx, godwit.CreateGroupRequest{
		Name:         "research",
		SourceAccess: &godwit.SourceAccess{SourceTags: []string{"standard"}},
	})
	if err != nil {
		log.Fatal(err)
	}

	project, err := client.Admin.UpdateProject(ctx, godwit.UpdateProjectRequest{
		Name:           "lab/eval",
		MaxConcurrency: godwit.Set(int64(4)),
		Deadline:       godwit.Null[string](),
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(project.Name, project.Models)

	calls, err := client.Admin.MyCalls(ctx, &godwit.MyCallsParams{Project: godwit.Ptr("lab/eval")})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(calls.Total)
}
```

修改方法只发送给出的字段，除名称或 ID 外至少要给一个：

| 请求 | 不改 | 清除 | 改成新值 |
| --- | --- | --- | --- |
| `UpdateProjectRequest`、`UserAccessRequest` | 不写这个字段 | `godwit.Null[T]()` | `godwit.Set(v)` |
| `UpdateGroupRequest` | `nil` | 不能清除 | 指针或切片；`[]string{}` 清空成员 |

`Set` 里放 `nil` 切片会在发送前报错，避免误删限制。项目名可以含 `/`，直接传原名即可。

禁用用户会永久吊销其全部令牌与 Key，禁用的 Key 也不能重新启用。新建用户、改角色、重置密码、启用用户，以及新建、派生、轮换 Key 和修改 Key 权限只能在控制台进行，SDK 不提供。

## 继续使用 OpenAI SDK

网关兼容 OpenAI 接口，也可以直接用 OpenAI 的 SDK。这时请关掉它自带的重试：Go 里是 `option.WithMaxRetries(0)`，Python 里是 `max_retries=0`。网关已经重试过上游，外面再重试一层只会成倍增加请求。项目与失败模式用请求头传，见[迁移指南](../../docs/migration.md#连接方式)。

## 开发

在完整仓库里执行：

```sh
make -C sdk/go check
make -C sdk/go gen
```

`check` 运行 `go vet` 与带 `-race` 的测试，包括共用用例、共用行为场景，以及对真实 `godwit` 进程的端到端测试，只访问 127.0.0.1。加 `REPORT=/绝对路径/go.json` 时另写一份对账报告，供根目录的 `make sdk-check` 比对。

`types.gen.go` 由 `gen` 从管理契约生成，不要手改。生成与校验工具在单独的模块 `internal/tools`，不会成为 SDK 的依赖。
