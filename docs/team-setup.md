# 一个团队怎么配

这一页用一个例子讲怎么配：一个团队有三件活共用一池账号。

| 活 | 项目名 | 设置 |
| --- | --- | --- |
| 评测 | `eval` | 能用 acct-01 到 acct-08，最多同时跑 8 个调用，肯等 |
| 合成数据 | `synth` | 能用 acct-01 到 acct-08，model-a 没有账号能答时换到 model-b |
| 演示 | `demo` | 只用 acct-09、acct-10，只等 30 秒 |

模型有两个：model-a 由 acct-01 到 acct-06 服务，model-b 由 acct-07 到 acct-10 服务，其中 09、10 留给演示。完整配置在 [docs/examples/team/config.yaml](examples/team/config.yaml)，下面一段一段讲。

## 不写限额就没有排队

账号的四个限额字段 `max_concurrency`、`queue_limit`、`queue_wait`、`max_rpm` 默认全关。一个都不写，godwit 不排队：一群 agent 会一起打到上游，再由冷却和换账号去消化 429；没写限额时，旁边的账号也可能接着吃到 429。

要排队，就给账号写上限额。

## 给账号写限额

每个账号是 `<data_dir>/accounts/` 里的一个 JSON 文件，文件名去掉 `.json` 就是账号 ID。acct-01 是这样（尖括号里是占位符）：

```json
{
  "adapter": "openai-compat",
  "models": [{"name": "<上游的模型名>", "alias": "model-a"}],
  "credential": "<上游的 key>",
  "settings": {"base_url": "https://api.example.com/v1"},
  "max_concurrency": 4,
  "max_rpm": 40,
  "weight": 1
}
```

- `max_concurrency`：这个账号同时在途的调用最多几个（0～1000，0 或不写为不限）。满了，后来的调用在它的队里先来先服务，排队不扣重试。同模型的账号都满时，调用在这些账号的队里一起等，哪个先空出就由哪个接手。
- `queue_limit`：队里最多排几个（0～10000）；`queue_wait`：在队里最多等几秒（0～3600）。0 或不写为不限。
- `max_rpm`：每分钟最多发几次（0～10000）。godwit 按这个账号的 61 秒窗口替请求预约发送时刻，多留一秒余量。写了 `queue_wait` 时最多等它和 2 分钟中较短的那个，没写时最多等 2 分钟，超出就换下一个候选。它只管每分钟请求数，不管厂商的其他风控，也不管每分钟 token 上限。
- 数值照厂商给这个账号的上限写，宁低勿高。

账号文件也可以在控制台的“账号”页添加和修改：“并发上限”“排队上限”“排队最多等（秒）”“每分钟请求上限”对应这四个字段。改动不用重启。

## 什么时候选 weighted

一个模型有几个账号时，godwit 先按账号的 `priority` 排（大的在前），同一优先级里按账号选择策略排：

- 不写策略：按账号文件名的顺序，前面的账号先用。
- `smart`：额度还宽裕的账号里，额度最先续上的先用，额度快用完的往后排。适合按时间窗计额度的编码套餐。
- `weighted`：按每个账号的 `weight` 把调用摊开。几个账号条件差不多、想让一群 agent 平均摊到各个账号上时选它。
- `ordered`：照配置的顺序，和不写一样。

不写策略、`ordered` 和 `smart` 都不会主动摊开。要用 weighted，三处都要写：在 `plugins` 里列出 `weighted`，在 `models` 里给模型写 `strategy: weighted`，在账号文件里写 `weight`（0～1000，0 按 1 算）：

```yaml
plugins:
  - id: weighted
models:
  model-a:
    strategy: weighted
```

项目写了账号名单时，weighted 为这个项目单独轮转。

## 长任务用 experiment

连跑几天的活用 experiment：账号都忙就等，默认不换模型；30 分钟没进展、同模型也没有别的调用成功，才交回原因码 `stalled`。两种用法：

- 单次调用加请求头 `X-Godwit-Policy: experiment`；
- 给项目写默认值 `policy: experiment`，报了这个项目又没带 `X-Godwit-Policy` 的调用都用它。

experiment 要在 `plugins` 里启用（`- id: experiment`）。调用可能等很久，客户端的读超时要够长，或者用流式。要两小时的停滞窗口，在配置里派生一张，调用方用请求头或项目默认值选 `overnight`：

```yaml
policies:
  overnight:
    base: experiment
    stall: 2h
```

只能单层继承；模型写了 `policies` 允许列表时，`overnight` 要列在里面。

### experiment 下排队上限怎么设

- 项目这一层：experiment 的调用超出项目的 `max_concurrency` 时一直排着，不受项目的 `queue_limit`、`queue_wait` 约束，也不回 429，但计入队长。所以 `eval` 只写 `max_concurrency`。
- 账号这一层：不写 `queue_limit`、`queue_wait` 时，调用在队里一直排到有空位，保住先来后到。写了的话，experiment 的调用碰到队满或等到点不算失败：它回去等下一轮（最长等到 30 分钟停滞窗口），再重新排队，排在后面。standard 和 online 的调用碰到时，这一轮一个请求都没发出就回 503（原因 `no_sources`）。
- 所以评测独用或以评测为主的账号可以不写这两项；和只肯等一会儿的活共用账号时，按那边肯等多久写 `queue_wait`。例子里 acct-01 到 acct-08 由 `eval` 和 `synth` 共用，账号上没写 `queue_wait`。演示的项目上限 4 小于它两个账号能同时跑的 8 个调用，演示的调用只在项目这一层排队，最多排 10 秒（项目的 `queue_wait`），整次调用最多 30 秒（`deadline`）。

## 已知局限

- 会话粘滞保留下来、排在第一位的调用，满了只等自己的账号，不和同模型的其他账号一起等。
- standard 下所有账号都被限流时，所需等待超过 30 秒就立即回 503（原因 `no_sources`），`Retry-After` 首次约 60 秒，冷却递增后更长。要等，用 experiment。
- 冷却按整个账号计：一次 429 会让这个账号对所有 agent 停 1 分钟起；好处是别的 agent 不会再去撞它。
- `max_rpm` 只管每分钟请求数，管不了厂商的其他风控和每分钟 token 上限。

## 给演示留几个账号，评测一个也碰不到。

项目写在主配置的 `projects:` 里。不在 `projects:` 里的项目照常能用，只是没有设置。

```yaml
projects:
  eval:
    policy: experiment
    max_concurrency: 8
    accounts: [acct-01, acct-02, acct-03, acct-04, acct-05, acct-06, acct-07, acct-08]
  synth:
    policy: online
    max_concurrency: 16
    accounts: [acct-01, acct-02, acct-03, acct-04, acct-05, acct-06, acct-07, acct-08]
  demo:
    deadline: 30s
    models: [model-b]
    max_concurrency: 4
    queue_wait: 10
    accounts: [acct-09, acct-10]
```

调用用请求头 `X-Godwit-Project` 报上自己的项目，这把 key 要有这个项目的权限。

### 默认耐心

`policy` 是项目默认的失败模式，`deadline` 是默认截止时间（配置里写时长如 `30s`，或 `none`、`0s` 表示不设；单次调用的 `X-Godwit-Deadline` 请求头只写纯秒数如 `30`）。报了项目的调用按这个顺序取值：失败模式是请求头、项目、模型、standard；截止时间是请求头、项目、失败模式、调用类型的默认值。`eval` 用 experiment，肯等；`demo` 30 秒内没有回答就报错。`synth` 用 online：model-a 没有账号能答时换到 model-b，模型要写 `fallback`：

```yaml
models:
  model-a:
    fallback: [model-b]
```

没有可用账号且需要等待时，所需等待超过失败模式的 `round_wait_max` 就立即失败，否则等待（受截止时间约束），见[账号熔断与上游整体中断](deployment.md#账号熔断与上游整体中断)。

### 账号名单

`accounts` 列出项目能用的账号 ID，逐字区分大小写。名单外的账号对这个项目的调用不存在：不尝试、不排队、不参与停滞判定。名单只约束写它的项目，别的项目照样能用这些账号；调用方自带上游 key 的调用不受名单约束。`eval` 的名单里没有 09、10，所以演示的两个账号评测一个也碰不到。

### 模型名单

`models` 列出项目能用的模型，不分大小写。名单外的模型回 403 `model_not_allowed`；回退模型也要在名单里，不在的不会被尝试。

### 并发上限

`max_concurrency`（0～1000）是项目同时在途的调用最多几个，多出来的在项目的队里先来先服务。`queue_limit`（0～10000）限队长，`queue_wait`（整秒，0～3600）限排队时长，0 或不写为不限，写了这两项时 `max_concurrency` 要大于 0。超出时回 429 `project_full`，带 `Retry-After: 1`；experiment 的调用不受这两项约束，一直排着。排项目的队不算失败，不扣重试，也不冷却账号。调用在等账号时，仍算作项目同时在途的调用。

上限只管住一个项目最多同时跑几个调用，不安排项目之间谁先谁后。要让别的项目也总有空位，**各项目上限之和不超过池子的总并发**，也就是这些项目共用的账号的 `max_concurrency` 之和。例子里每个账号 `max_concurrency: 4`：

- `eval` 和 `synth` 共用 acct-01 到 acct-08，这些账号最多同时跑 32 个调用；两者都调 model-a 时只用得上 acct-01 到 acct-06，最多 24 个。8 + 16 = 24，不超过。
- `demo` 用 acct-09、acct-10，最多同时跑 8 个调用，上限 4。

### 必须报项目

给 `static-keys` 写 `no_project: reject`：不带 `X-Godwit-Project` 的调用回 400 `project_required`。写在 `keys` 旁边对所有 key 生效，也可以写在单把 key 里覆盖。不打开它，不报项目的调用照常放行，也没有任何项目设置，账号名单和并发上限都绕得过去。

```yaml
  - id: static-keys
    config:
      no_project: reject
      keys:
        - id: eval
          key: "<评测的调用方 key>"
          projects: [eval]
        - id: demo
          key: "<演示的调用方 key>"
          projects: [demo]
```

一把 key 可以有好几个项目；`none` 和以 `~` 开头的名字是保留名，不能用作项目名。

## 三种 agent 怎么接

地址都指向 godwit，调用方 key 换成 godwit 的 key，再报上项目，不用改代码。

| 入口 | 地址 | 调用方 key 放在 | 报项目 | 用哪些账号 |
| --- | --- | --- | --- | --- |
| OpenAI Chat | `POST /v1/chat/completions`，SDK 的 `base_url` 写 `http://<godwit>/v1` | `Authorization: Bearer` 或 `X-Godwit-Key` | 请求头 `X-Godwit-Project` | `openai-compat` 账号；启用 `chat-anthropic`、`chat-responses` 翻译插件后也用 `anthropic`、`codex` 账号 |
| Anthropic Messages | `POST /v1/messages`，`ANTHROPIC_BASE_URL` 写 `http://<godwit>`，不带 `/v1` | `x-api-key` 或 `Authorization: Bearer` | `ANTHROPIC_CUSTOM_HEADERS="X-Godwit-Project: <项目>"` | 只用 `anthropic` 适配器的账号 |
| OpenAI Responses | `POST /v1/responses`，Codex 的 `base_url` 写 `http://<godwit>/v1` | `Authorization: Bearer` 或 `X-Godwit-Key` | `http_headers = { "X-Godwit-Project" = "<项目>" }` | 只用 ChatGPT 登录的 `codex` 账号 |

每个入口都要在 `plugins` 里列出才启用（`openai-chat`、`anthropic-messages`、`openai-responses`）。冷却、熔断、排队、限速、截止、失败模式、停滞判定和项目设置在几个入口上照常生效，读写同一份账号状态。

评测脚本走 OpenAI Chat，用 OpenAI 官方 Python SDK 时这样写（`max_retries=0` 把重试交给 godwit，免得叠加）：

```python
import os
from openai import OpenAI

client = OpenAI(
    base_url="http://127.0.0.1:8317/v1",
    api_key=os.environ["GODWIT_API_KEY"],
    max_retries=0,
    timeout=3600.0,
    default_headers={"X-Godwit-Project": "eval"},
)
```

评测里跑的编码 agent 走 Anthropic Messages，例如 Claude Code：

```sh
export ANTHROPIC_BASE_URL=http://127.0.0.1:8317
export ANTHROPIC_AUTH_TOKEN="$GODWIT_API_KEY"
export ANTHROPIC_CUSTOM_HEADERS="X-Godwit-Project: eval"
```

或者走 OpenAI Responses，例如 Codex，在 `~/.codex/config.toml` 里：

```toml
model_provider = "godwit"

[model_providers.godwit]
name = "godwit"
base_url = "http://127.0.0.1:8317/v1"
env_key = "GODWIT_API_KEY"
http_headers = { "X-Godwit-Project" = "eval" }
```

godwit 不保存回答，Responses 的调用每次都要带完整上下文：`previous_response_id`、`conversation`、`background: true` 回 400 `unsupported_parameter`。

几件要知道的事：

- 带不了自定义请求头的客户端，只能用 `no_project: allow` 的 key；它的调用没有项目，项目设置管不到它。
- 编码 agent 入口不经翻译，按同协议转发请求和回答；空回复再问只在经翻译的流式路径上有，断流续写只在 Chat 到 Messages 的翻译流上有，编码 agent 入口没有。
- Claude Code 在 experiment 下要调大几个超时，Codex 的空闲计时也要调大；逐项写在[部署指南的编码 agent 入口](deployment.md#编码-agent-入口)。

## 周一看账

在 `plugins` 里列出 `ledger` 并给 `dir`，目录要事先建好，只给一个 godwit 进程用：

```yaml
  - id: ledger
    config:
      dir: "/srv/godwit/data/ledger"
```

账本按本地日期把每次调用写成一行，记下项目、key、等待、换账号和结局，不存请求和回答的内容。控制台的项目页和调用统计都读它：每件活一行，调用了多少次，godwit 救回了几个、替它挡下几次失败，几个没救回来；点进去看排过的队和换过的账号。项目详情页的“导出”生成“跑完的活”报告的下半部分，见[报告模板](run-report.md)。

想知道每件活花了多少钱，再启用 `pricing`，写法与它会访问的两个外部网址见[部署指南的计价与成本](deployment.md#计价与成本)。启用后，管理员可以在控制台的「设置 → 价格」里直接填单价、设官方价倍率或把模型设为免费，不用改配置文件。

想看此刻的情况，打开控制台的概览：哪些项目的调用跑在哪些账号上、多少在途、多少排队、哪些事要处理，都在一屏里。某个账号熔断了而你确认上游已经恢复，就在账号表里点「解除熔断」。成员在自己的工作台上看到的实时条只统计本人的调用。

账本写盘不逐条同步，掉电可能丢最后几条；观察队列满时会丢弃记录并计数。过去的日期压缩成 `.jsonl.gz`，要用 jq 直接读时先 `gzip -dc` 解压。

## 看过账，再给每件活设额度

并发上限管的是同时跑几个，管不了一周一共用多少。要管总量，在 `pricing` 之后列出 `budgets`，目录同样要事先建好，单独一个：

```yaml
  - id: pricing
    config:
      dir: "/srv/godwit/data/pricing"
  - id: budgets
    config:
      dir: "/srv/godwit/data/budgets"
      timezone: Asia/Shanghai
      rules:
        - id: eval-5h-tokens         # 评测用不光大家的 5 小时窗口
          project: eval
          metric: tokens
          cap: 44000000
          cycle: hours
          cycle_hours: 5
          enforce: false
        - id: eval-weekly-model-a    # 评测每周最多用这么多 model-a
          project: eval
          model_pattern: model-a
          metric: tokens
          cap: 333000000
          cycle: week
          enforce: false
        - id: demo-hourly-calls      # 演示的 key 出了死循环，一小时内停住
          key_id: demo
          metric: requests
          cap: 222
          cycle: hours
          cycle_hours: 1
          enforce: false
```

数值都是虚构的，按自己的账来定。先全写 `enforce: false`：照常计数，但不拒绝。跑一两周，看 `godwit budgets list -json` 里的 `used` 和 `would_reject_calls`（本来会拒绝多少次），合适了再改成 `true`，不用重启。

- `tokens` 数的是标准 token：输出按 5 倍算，缓存读取按 0.1 倍算，权重可以改。账号都是编码套餐时用它最合适，不依赖价格。
- 几条规则可以叠加，一次调用命中的每条都要还有余量。上面 model-a 用满一周的份额后，评测仍能用 model-b。
- 用满后，新的调用回 429 `budget_exceeded`，`Retry-After` 是到重置的秒数；正在跑的调用不会被打断。
- `model_pattern` 比的是调用方写的模型名，也就是账号文件里的 `alias`。
- 给某个人设上限，由管理员在管理接口里建立，配置文件里写不了。成员也可以给自己的 key 加上限，防自己的 agent 失控。

规则、模型写法、备份和回退版本的完整说明见[部署指南的团队额度](deployment.md#团队额度)。
