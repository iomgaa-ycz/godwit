# 快速开始

这一页从建目录开始，到 godwit 跑起来、在浏览器里打开控制台、发出第一次调用、在项目页上看到它为止。用到的配置是 [docs/examples/quickstart/config.yaml](examples/quickstart/config.yaml)：一个示例项目 `eval`，启用了账本。

下面的 Docker 命令用主机网络，只适用于 Linux。在 macOS 和 Windows 上请看文末的“不用 Docker”。

## 1. 建目录，放配置

在仓库根目录执行：

```sh
mkdir -p ~/godwit/config ~/godwit/data/accounts ~/godwit/data/admin \
  ~/godwit/data/state ~/godwit/data/ledger ~/godwit/data/discovery \
  ~/godwit/data/codex-tokens
cp docs/examples/quickstart/config.yaml ~/godwit/config/config.yaml
```

godwit 不替你建目录：缺少 `accounts/`、`admin/`、`state/`、`ledger/` 或 `codex-tokens/` 会拒绝启动；缺少 `discovery/` 仍能启动，但自动发现的模型列表只留在内存里，重启后重新拉取。`admin/` 存管理员账号、密码哈希与个人管理 API 令牌；`ledger/` 是调用历史，控制台的项目页读的就是它；`codex-tokens/` 留给 ChatGPT 登录的账号。

打开 `~/godwit/config/config.yaml`，把 `replace-with-a-random-caller-key` 换成你自己的随机字符串，例如 `openssl rand -hex 24` 的输出。这是调用方 key，下文记作 `GODWIT_API_KEY`：

```sh
export GODWIT_API_KEY="<你写进配置的调用方 key>"
```

## 2. 构建镜像

从当前源码根目录构建包含管理控制台的镜像（历史已发布的 `0.1.0` 镜像早于 `admin.state_dir` 变更，不兼容本页示例配置）：

```sh
docker build -t godwit:dev .
```

## 3. 一条命令跑起来

```sh
docker run --rm --name godwit --network host --user "$(id -u):$(id -g)" --stop-timeout 960 \
  -v ~/godwit/config:/config:ro -v ~/godwit/data:/data godwit:dev
```

godwit 监听 `127.0.0.1:8317`。账号目录是空的也能启动，日志里有一条 `no accounts loaded` 告警，下一步就加账号。

要用 `--network host`：控制台默认只接受本机直连的请求，用 `-p` 做端口映射时请求从 Docker 网桥进来，会被拒绝（403 `remote_disabled`）。从别的机器访问控制台的条件见[部署指南](deployment.md#远程访问与-https)。`--user` 让容器用你的用户读写 `~/godwit`。

## 4. 初始化首位管理员并打开控制台

首次启动时，godwit 会在 `~/godwit/data/admin/bootstrap-token` 生成一个权限为 `0600`、30 分钟内有效的一次性引导码文件（日志只提示文件路径，不会打印引导码本身）。浏览器打开 <http://127.0.0.1:8317/admin/>，填入引导码并设置管理员用户名和密码，完成后即可登录控制台（也可以在停机时运行 `godwit admin init -config <配置文件>` 离线初始化）。导航包含概览、调用记录、模型与账号、项目与设置。

如果后续需要在命令行调用管理命令，登录控制台后从左下角身份菜单打开「管理 API Token」签发一把 `gwa_` 令牌，并导出到环境变量 `GODWIT_ADMIN_TOKEN`。

## 5. 加账号，写上限额

在控制台的“模型与账号”页点“添加账号”，选一个预设，填上游的 key，在“可用模型”里写成 `<上游的模型名>=model-a`（用 `=` 给模型起别名，调用方就一直请求 `model-a`，换厂商时不用改代码）。展开“高级设置”，把“并发上限”填 4、“每分钟请求上限”填 40（账号名默认填好 `acct-01`），点“测试并保存”。

存下来的账号文件在 `~/godwit/data/accounts/acct-01.json`，形状如下（尖括号里是占位符）：

```json
{
  "adapter": "openai-compat",
  "models": [{"name": "<上游的模型名>", "alias": "model-a"}],
  "credential": "<上游的 key>",
  "settings": {"base_url": "https://api.openai.com/v1"},
  "max_concurrency": 4,
  "max_rpm": 40
}
```

- `max_concurrency: 4`：这个账号最多同时跑 4 个调用，多出来的在它的队里先来先服务，排队不扣重试。
- `max_rpm: 40`：每分钟最多发 40 次，godwit 按这个账号的 61 秒窗口替请求排好发送时刻（预约最多等 `queue_wait` 与 2 分钟中较短的那个，不写 `queue_wait` 时最多等 2 分钟，超出换下一个候选；只管每分钟请求数，不管厂商的其他风控和每分钟 token 上限）。
- 两个都不写，就没有排队：一群 agent 会一起打到上游，再由冷却和换账号去消化 429。`queue_limit`、`queue_wait` 也一样默认不限，写法见[一个团队怎么配](team-setup.md)。

也可以不用控制台，直接在 `accounts/` 里放这样的文件，godwit 会自己加载，不用重启。key 不要写进命令行参数或 shell 历史。

不同入口用不同的账号：OpenAI Chat 用 `openai-compat` 账号，配置里启用了翻译插件，所以也能用 `anthropic` 和 `codex` 账号；Anthropic Messages 只用 `anthropic` 适配器的账号（预设 `anthropic`，或厂商的 Anthropic 兼容端点）；OpenAI Responses 只用 ChatGPT 登录的 `codex` 账号，在控制台添加账号时选 Codex，或执行 `docker exec -it -e GODWIT_ADMIN_TOKEN godwit godwit codex login acct-codex`。

## 6. 发第一次调用

每种入口的地址都指向 godwit，调用方 key 换成 `GODWIT_API_KEY`，再报上项目 `X-Godwit-Project: eval`。不报项目的调用会被拒掉（400 `project_required`），因为配置里写了 `no_project: reject`。

`eval` 默认用 experiment（示例配置已在 `plugins` 里启用它）：账号都忙就等，不换模型。脚本的读超时要够长，或者用流式。

**OpenAI Chat**（评测脚本、OpenAI SDK）：

```sh
curl http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer $GODWIT_API_KEY" \
  -H "X-Godwit-Project: eval" \
  -H "Content-Type: application/json" \
  -d '{"model": "model-a", "messages": [{"role": "user", "content": "你好"}]}'
```

用 OpenAI 官方 SDK 时把 `base_url` 设成 `http://127.0.0.1:8317/v1`，`max_retries=0`，项目放在 `extra_headers`；见[迁移指南](migration.md#连接方式)。

**Anthropic Messages**（Claude Code）：

```sh
export ANTHROPIC_BASE_URL=http://127.0.0.1:8317
export ANTHROPIC_AUTH_TOKEN="$GODWIT_API_KEY"
export ANTHROPIC_CUSTOM_HEADERS="X-Godwit-Project: eval"
claude
```

地址不带 `/v1`。Claude Code 请求的模型名要有 `anthropic` 账号服务，可以在账号的 `models` 里用别名对上。交互使用时另起一行加上 `X-Godwit-Policy: online`，多个头用换行分隔：

```sh
export ANTHROPIC_CUSTOM_HEADERS=$'X-Godwit-Project: eval\nX-Godwit-Policy: online'
```

在 experiment 下跑 Claude Code 要先调大它的几个超时，见[部署指南的编码 agent 入口](deployment.md#编码-agent-入口)。

**OpenAI Responses**（Codex）：在 `~/.codex/config.toml` 里加一个提供方并选用它：

```toml
model_provider = "godwit"

[model_providers.godwit]
name = "godwit"
base_url = "http://127.0.0.1:8317/v1"
env_key = "GODWIT_API_KEY"
http_headers = { "X-Godwit-Project" = "eval" }
```

godwit 不保存回答，每次请求要带完整上下文，`previous_response_id` 会被拒（400 `unsupported_parameter`）。Codex 的其余注意事项见[部署指南的编码 agent 入口](deployment.md#编码-agent-入口)。

## 7. 看账

控制台的“项目”页上，`eval` 一行显示调用了多少次、godwit 救回了几个、替它挡下几次失败、几个没救回来；点进去能看排过的队和换过的账号。项目详情页的“导出”生成项目账的 JSON 和“跑完的活”报告的下半部分，见[报告模板](run-report.md)。

## 8. 停下

在运行 `docker run` 的终端按 Ctrl+C，或执行 `docker stop godwit`。godwit 先不收新请求，等在途和排队中的调用结束，最多等 15 分钟（`shutdown_wait`），再存下账号状态退出。

## 下一步

- 三件活共用一池账号的完整写法：[一个团队怎么配](team-setup.md)。
- 配置字段的完整说明：[配置示例](../config.example.yaml)；部署、预设、调用历史和远程访问：[部署指南](deployment.md)。

## 不用 Docker

需要 [go.mod](../go.mod) 指定的 Go 版本，以及符合 [web/package.json](../web/package.json) 的 node 与 npm。在仓库根目录构建带控制台的二进制（`make web-check` 要联网安装前端依赖）：

```sh
make web-check
go build -tags console -o bin/godwit ./cmd/godwit
```

第 1 步建好目录后，改用下面这条命令生成配置，把容器路径 `/data` 换成 `~/godwit/data`：

```sh
sed 's#"/data#"~/godwit/data#' docs/examples/quickstart/config.yaml > ~/godwit/config/config.yaml
```

改好调用方 key 后即可启动，其余步骤相同（如需运行管理 CLI，导出个人 `GODWIT_ADMIN_TOKEN` 并把 `docker exec -it -e GODWIT_ADMIN_TOKEN godwit godwit` 换成 `bin/godwit`）：

```sh
bin/godwit serve -config ~/godwit/config/config.yaml
```
