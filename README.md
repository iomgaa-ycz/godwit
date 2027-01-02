# godwit（塍鹬，chéng yù）

**办公室熄了灯，几件活还在抢同一池账号。**

每个 agent 都带着自己的重试，撞的是同一个账号。godwit 是给团队跑长时间任务用的自托管 LLM 网关：团队的几件活、好几种 agent 共用一池账号连跑几天，调用都从 godwit 过。它替这些调用排队，让被限流的账号歇着，断开总出错的账号，把活挪到还答话的账号上。

- 某个账号被限流，只有它歇着，同模型的下一个账号接着发，重试一次不扣。几十个在途请求一起压上来，只算一次限流，冷却不会因此翻倍。一个账号接连出错，熔断只断它那一路。
- 给账号写上 `max_concurrency` 和 `max_rpm`，满了就排队，先来先服务，排队不扣重试，发送时刻按这个账号的 61 秒窗口排好。流式回答的第一个字出来之前上游卡住，godwit 扣着流，静默时每 15 秒保活，换个账号重发。
- 连跑几天的活加一个请求头 `X-Godwit-Policy: experiment`：账号都忙就等，默认不换模型；30 分钟没进展、同模型也没有别的调用成功，才交回 `stalled` 这样的原因码，评测框架能把它和模型答错分开。脚本里写死的 `sleep(60)` 可以删了。
- 评测肯在原模型上等半小时，演示等不过三十秒。耐心是一张参数表，请求头里挑；要两小时的停滞窗口，在配置里写三行派生一张。每个项目可以定自己的默认耐心。
- 每个项目能用哪些账号和模型、最多同时跑几个调用，都写在配置里：名单外的账号它碰不到，不报项目的 key 一律拒掉。周一早上打开控制台的项目页，每件活一行：调用了多少次，godwit 救回了几个、替它挡下几次失败，几个没救回来。
- 说 OpenAI Chat、Anthropic Messages、OpenAI Responses 的 agent 不用改代码就接得进来，评测脚本和编码 agent 用的是同一套排队、换账号和项目设置。内核不认识任何一家厂商，上游、协议翻译、账号选择和失败模式都住在 14 个插件槽里。一个 Go 二进制，不要数据库，Apache-2.0。冷却和首字前扣留的许多常量取自 magpie。

[快速开始](docs/quickstart.md) · [一个团队怎么配](docs/team-setup.md) · [90 秒演示：两件活抢一池账号，我们掐掉三个](tools/verify/README.md)

[English](README.en.md)

## 一个账号出事，只停它自己。

冷却和熔断都按账号计，默认开启：一个账号被限流或接连出错，只有它停下，调用换到同模型的别的账号上。前提是同模型的池里还有别的账号；没给账号写限额时，旁边的账号也可能接着吃到 429。

## 评测肯等半小时，演示等不过三十秒。

耐心可以写成项目的默认值，也可以在单次调用里用请求头 `X-Godwit-Policy`、`X-Godwit-Deadline` 挑。评测用 experiment，在原模型上等上游回来；演示只等 30 秒：

```yaml
projects:
  eval:
    policy: experiment   # 账号都忙就等，默认不换模型
  demo:
    deadline: 30s        # 30 秒没回就报错
```

experiment 要先在 `plugins` 里启用。

## 给评测设个上限，它就占不满整池账号。

```yaml
projects:
  eval:
    max_concurrency: 8   # 最多同时跑 8 个调用，多出来的在 godwit 里排队
```

条件是这个上限小于池子的总并发，即各账号 `max_concurrency` 之和，并给调用方 key 写 `no_project: reject`：不报项目的调用一律拒掉，绕不过上限。

## 给演示留几个账号，评测一个也碰不到。

```yaml
projects:
  eval:
    accounts: [acct-01, acct-02, acct-03, acct-04, acct-05, acct-06, acct-07, acct-08]
  demo:
    accounts: [acct-09, acct-10]
```

两个项目各写账号名单，评测的名单里没有 09、10；同样要打开 `no_project: reject`。完整写法见[一个团队怎么配](docs/team-setup.md)。

## 文档

- [快速开始](docs/quickstart.md)：从建目录到在控制台上看到第一次调用。
- [一个团队怎么配](docs/team-setup.md)：账号限额、weighted、experiment、项目设置和三种 agent 的接法、每件活的额度。
- [“跑完的活”报告模板](docs/run-report.md)
- [部署指南](docs/deployment.md)：配置、账号与预设、调用历史、计价与成本、团队额度、管理接口、控制台和 Docker。
- [迁移指南](docs/migration.md)：从直连上游或自建重试层迁过来，三种失败模式的行为。
- [配置示例](config.example.yaml)：每个配置字段的说明。
- [管理契约](api/admin/openapi.yaml) 与 [契约用例说明](api/admin/README.md)

## 每次调用花了多少钱

启用 `pricing` 插件后，godwit 按每次尝试的实际用量记成本，重试、换账号和续写里失败的尝试也算在内，再按项目、账号、模型汇总。它只记账，不拦截调用。

```yaml
plugins:
  - id: pricing
    config:
      dir: "/srv/godwit/data/pricing"   # 目录要先建好
      accounts:
        example-relay:
          price_rate: 0.8               # 官方目录价打八折
          models:
            example-model: {input: 111, output: 222, cache_read: 11, cache_write: 133}   # 虚构的协议价
```

协议价写在 `accounts` 里：写在全局 `models` 里的价格会进入参考成本，普通成员能从中反推出来。启用 `admin` 后，管理员也可以在控制台的「设置 → 价格」里填单价、设官方价倍率、把模型设为免费或恢复默认，立即生效，同一目标优先于配置文件；这些设置能导出成 YAML，并回配置文件。

没写价格的模型用官方目录价。缺省配置下，godwit 会定期访问两个公开网址：`https://models.dev/api.json` 取官方价，`https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml` 取汇率。请求不带认证信息，也不含账号、模型和用量；`catalog_sync` 与 `fx_sync` 设为 `false` 就不再联网，也可以用 `catalog_url` 与 `fx_url` 换成内网镜像。价格数据来自 models.dev（MIT），汇率由欧洲央行欧元参考汇率换算成美元基准，见 [NOTICE](NOTICE)。完整说明见[计价与成本](docs/deployment.md#计价与成本)。

## 一件活一周最多用多少

要让 godwit 执行上限，在 `pricing` 之后列出 `budgets`。上限可以加在整个网关、一个项目、一个人或一把 key 上，只管某几个模型也行；按参考成本、标准 token 或次数计，每几小时、天、周或月重置：

```yaml
plugins:
  - id: budgets
    config:
      dir: "/srv/godwit/data/budgets"   # 目录要先建好，单独一个
      rules:
        - id: eval-weekly-large
          project: eval
          model_pattern: "example-large-*"
          metric: tokens
          cap: 333000000                # 虚构的上限，单位是标准 token
          cycle: week
          enforce: false                # 先只计数；看过一周再改成 true
```

用满后新的调用回 429 `budget_exceeded`，并写明何时重置，正在跑的调用不会被打断。规则怎么写、编码套餐账号怎么起步、怎么备份和回退版本，见[团队额度](docs/deployment.md#团队额度)。

## SDK 调用

本仓库提供 Python（[sdk/python](sdk/python/README.md)，要求 Python 3.12+，运行时依赖 httpx 与 anyio 4.4+）、Go（[sdk/go](sdk/go/README.md)，独立 Go 模块，零第三方运行时依赖）与 TypeScript/JS（[sdk/js](sdk/js/README.md)，Node 22.12+ ESM，零运行时依赖，默认传输基于 `node:http`/`node:https` 以避免内置 `fetch` 的 300 秒响应头超时）三套官方客户端。三套客户端共用同一套管理契约用例（[api/admin/cases](api/admin/cases)）与行为场景（[api/sdk/scenarios](api/sdk/scenarios)），并由 `make sdk-check` 对账校验一致性。以下以 Python 离线构建与非流式调用为例，Go 与 TypeScript 用法见各自目录的说明文档：

```sh
make -C sdk/python build
python -m pip install sdk/python/dist/godwit_sdk-0.1.0-py3-none-any.whl
```

```python
import os
from godwit import Client

with Client(
    "http://127.0.0.1:8317",
    api_key=os.environ["GODWIT_API_KEY"],
    project="eval",
    deadline_s=300,
) as client:
    reply = client.chat("model-a", [{"role": "user", "content": "你好"}])
    print(reply.text)
    print(reply.call_id, reply.gateway_model, reply.upstream_model)
```

`eval` 必须出现在此调用方 key 的 `projects` 授权列表中。

对上游调用的重试、冷却、熔断和并发排队全部由网关服务端完成，调用方无需自建；SDK 不对网关给出的完整回答重试，避免与网关重复，只在没有收到完整 HTTP 回答时有限重试，见 [SDK 说明](sdk/python/README.md#传输失败的重试)。三种失败模式的行为与选择见[选择失败模式](docs/migration.md#选择失败模式)。

SDK 不切换地址、不缓存、不跟随重定向，也不读取环境代理。已有 OpenAI 官方 SDK 的程序可以改用 godwit 地址，但必须设置 `max_retries=0`，避免叠加重试。职责分配、异常处理与计价迁移见[迁移指南](docs/migration.md)。

## 回答头与原因码

网关以 `X-Godwit-Call-Id` 标识调用，`X-Godwit-Policy` 报告实际模式；有对应尝试时，以 `X-Godwit-Model` 和 `X-Godwit-Upstream-Model` 报告实际服务模型。回复体中的 `model` 保留上游原值。账号头 `X-Godwit-Account` 默认关闭，只有 `expose_account_header: true` 且非 BYOK 时才可能出现。缓存重放没有模型与账号头；流式保活先写头时，身份可能缺失或属于后来失败的尝试。报了项目的调用，回答带 `X-Godwit-Project`（鉴权后的项目，原值）。

整份错误回答带 `X-Godwit-Outcome`。自建错误体还给出 `no_sources`、`retry_exhausted`、`stalled`、`deadline_exceeded`、`result_invalid` 或 `internal_error` 原因码。上游原字节错误体保留原格式，可用结局头区分失败类型。

请求的模型名去掉首尾空白后不区分大小写匹配，发往上游的是账号自己写的模型名，调用方看到的模型名照旧。请求的模型及其回退链在当前账号表中都没有来源时，回答 404，原因码 `model_not_found`，结局为 `refused`，不写 `Retry-After`；有来源但暂时不可用仍回答 503 `no_sources`。

## 管理命令

管理接口默认只接受直接回环请求，没有 `admin` 配置节时不启用。启用时要写 `admin.state_dir`，指向一个已经建好的目录，用户、密码哈希、管理 API 令牌，以及团队的分组、项目和调用方 Key 都存在里面：

```yaml
admin:
  state_dir: /var/lib/godwit/admin
```

第一次使用先创建首位管理员，有两种办法。可以在 godwit 停着的时候运行 `godwit admin init -config <配置文件>`，按提示设好用户名和密码；也可以直接启动 godwit，从 `<state_dir>/bootstrap-token` 取出一次性引导码，再打开控制台 `/admin/` 完成初始化。引导码文件的权限是 `0600`，30 分钟内有效，日志只说明它在哪里，不会写出内容。

之后用用户名和密码登录控制台。命令行和 SDK 不用密码，改用以 `gwa_` 开头的个人管理 API 令牌：登录控制台后从左下角身份菜单打开「管理 API Token」创建，明文只显示一次。远程访问的要求见[部署指南](docs/deployment.md#远程访问与-https)，路由与原因码见[管理契约](api/admin/openapi.yaml)。

管理员登录后先看到概览：此刻各项目的调用跑在哪些账号上、多少在途、多少排队，下面是要处理的事和近期项目。账号熔断时，可以在账号表里点「解除熔断」。成员登录后看到自己的工作台，实时条只统计本人的调用。

命令行与 SDK 共用上面这份契约：

```sh
godwit presets
godwit accounts list -json
godwit accounts show acct-01
godwit accounts clear-cooldown acct-01
godwit accounts reset-breaker acct-01
godwit accounts restore acct-01
godwit accounts refresh-models acct-01
godwit calls stats -period 7d -dimension project
godwit pricing show
godwit counters
godwit status
godwit config show
godwit plugins list
godwit my tokens list
godwit reload
```

命令行只从环境变量 `GODWIT_ADMIN_TOKEN` 读取管理 API 令牌，不能通过参数传入；Python、Go 与 TypeScript SDK 分别通过构造参数 `admin_token`、`AdminToken` 与 `adminToken` 传入。地址优先取 `-url`，其次 `GODWIT_URL`，缺省 `http://127.0.0.1:8317`。缺省以表格写 stdout，`-json` 输出原始 JSON；诊断和原因码写 stderr。退出码为：0 成功、1 连接或回答格式等失败、2 用法错误、3 管理错误回答、4 HTTP 成功但业务未成功。命令不重试，`uncertain` 等结果应先核实。

### 团队、项目与 Key

`static-keys` 里的 key 写死在配置文件里，适合几个固定的调用方。要按人发 key，就在 `plugins` 里启用 `store-keys`：它不带配置，但要求已经写好 `admin` 配置节，认的是存在 `admin.state_dir` 里、以 `gwk_` 开头的 key。两个插件可以并存，也可以删掉 `static-keys` 只留 `store-keys`；配置文件与 `state_dir` 里出现同名项目或相同的 key ID 时，godwit 拒绝启动，热加载时则整次拒绝。

每把 `gwk_` key 属于一个用户，调用能用到的项目、账号和模型，取这个用户与这把 key 两边许可的交集。key 的 `allowed_cidrs` 比对的是直连网关的 TCP 对端地址，网关在反向代理后面时就是代理的地址。普通成员默认什么都用不了，要靠所在分组或单独授权放开；管理员默认不受限，也可以单独收窄。账号这一侧用标签来分：在账号文件顶层写 `"source_tags": ["standard"]`，分组和用户就可以按标签放行一批账号，以后加账号只要打上同样的标签。标签随账号文件提交，命令行里写进 `accounts add -definition` 或 `accounts update -patch` 的 JSON 文件，`accounts list` 与 `accounts show` 会显示出来；模板账号不能打标签。

```sh
godwit accounts update acct-01 -patch tags.json      # {"source_tags": ["standard"]}
godwit users list
godwit groups create research -source-access '{"source_tags":["standard"]}' -model-access '{"models":["model-a"]}' -members usr_1,usr_2
godwit users access usr_1 -extra-models '{"models":["model-b"]}' -restrict-sources null
godwit projects create night-run -policy experiment -deadline 6h -max-concurrency 8
godwit projects members grant usr_1 night-run
godwit keys list -owner usr_1
godwit keys disable key_1
```

`users`、`groups`、`projects`、`keys` 四组命令给管理员用。更新时没写的设置保持原样；`users access` 与 `projects update` 的设置写成 `null` 就是清掉它。`projects list` 里 `origin` 为 `config` 的项目来自配置文件，在这里只读，但照样可以给它加成员；`~用户名` 是每个用户自带的个人项目。新建用户、改角色、重置密码、重新启用用户，以及新建、派生、轮换 key 和调整 key 的权限，都只能在浏览器登录会话里做，命令行和 SDK 没有对应的命令；发现 key 泄露时，可以直接用 `keys disable` 停掉，停掉的 key 不能再启用。

普通成员用自己的 `gwa_` 令牌跑 `my` 开头的命令，只看得到和自己有关的部分：

```sh
godwit my sources list
godwit my projects list
godwit my calls list -project night-run
godwit my calls stats -period 7d -dimension project
godwit my keys list -include-archived
godwit my keys disable key_1
```

## 开发检查

```sh
make tools
make check
make web-check
go build -o bin/godwit ./cmd/godwit
go build -tags console -o bin/godwit-console ./cmd/godwit
go vet -tags live ./internal/e2e/... ./cmd/godwit
make sdk-gen
make sdk-check
make -C sdk/python build
make -C sdk/js build
```

构建使用 [go.mod](go.mod) 指定的 Go 版本。`make check` 包括 Go 格式、vet、lint、注释检查、race 测试、fitness、转发性能短测试与漏洞扫描，并在本机有符合 `web/package.json` 要求的 node 与 npm 时一并运行前端检查 `make web-check`（安装依赖、生成契约类型、类型检查、lint、测试与构建）；没有时打印跳过原因并继续。默认构建嵌入占位页；先 `make web-check` 再加 `-tags console` 构建，二进制改为嵌入控制台，启用管理接口后在 `/admin/` 下提供。`make sdk-check` 依次运行 Python、Go 与 TypeScript SDK 的静态检查、离线测试与共用行为场景，并通过 `tools/sdkparity` 与管理契约双向对账；修改 `api/admin/openapi.yaml` 后运行 `make sdk-gen` 重新生成 Go 与 TypeScript 契约类型。Linux 上按仓库规则为测试配置 8G 内存、0 交换的 scope；不要用 `-tags live` 运行测试，真实上游验证需要另外授权。

离线参考样本的取得方式见[对照工具](tools/refcapture/README.md)。

## 致谢

冷却和首字前扣留的许多常量取自 [magpie](https://github.com/yetone/magpie)，谢谢他们。godwit 还改写了 magpie、[CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)、[Bifrost](https://github.com/maximhq/bifrost)、[OpenAI Codex](https://github.com/openai/codex) 与 [pi-mono](https://github.com/badlogic/pi-mono) 的部分代码，每个来源的仓库、提交、许可证和改写进了哪些文件，逐条列在 [NOTICE](NOTICE)。官方价目录取自 [models.dev](https://github.com/anomalyco/models.dev)，汇率由欧洲央行欧元参考汇率换算；控制台前端打包的第三方包列在 [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)。

## 许可证

[Apache-2.0](LICENSE)。
