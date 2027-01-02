# 控制台前端

管理控制台的前端源码，在 `web/` 下。构建产物由 `web` 包的 `go:embed` 提供，并由 `cmd/godwit` 导入；启用管理接口后，程序在 `/admin/` 下提供对应构建嵌入的控制台资源或占位页。

## 开发命令

```sh
npm --prefix web ci
npm --prefix web run dev
npm --prefix web run gen:types
npm --prefix web run typecheck
npm --prefix web run lint
npm --prefix web run test
npm --prefix web run build
```

Node 与 npm 的版本要求写在 `web/package.json` 的 `engines` 里（node `>=22.12.0`、npm `>=10.9.0`），
`.nvmrc` 记 node 的主版本 `22`。
`make web-check` 依次跑安装、生成类型、类型检查、lint、测试与构建；`make check` 在本机
有符合要求的 node 与 npm 时调用它。

## base 路径

构建的 base 固定为 `/admin/`（`web/vite.config.ts`），TanStack Router 的 `basepath` 是
`/admin`（`web/src/app/router.tsx`）。产物里的资源引用都以 `/admin/` 开头。

## 数据层

页面只从 `web/src/data/` 取数，那里有查询钩子（TanStack Query）和两个实现，二者共用同一个路由级接缝：

- `AdminApi`（`data/api.ts`）：契约每条路由一个方法，回答是视图类型；`Backend = AdminApi & SessionApi`。
- `data/http.ts`：生产实现，随入口一起加载，是 `src` 里唯一向 `/admin/v1` 发请求的文件，覆盖契约的全部路由，浏览器专用的也在内；测试逐条核对路由表与契约的方法、路径一致（`http-routes.test.ts`）。`src` 之外只有 `index.html` 发一个请求：整页加载时的能力与会话探测（见「登录与会话」）。
- `data/contract.ts`：契约适配层，全工程唯一的类型断言处，把生成类型的缺陷（`Record<string, never>`）
  收成视图类型；契约收紧后断言应当退役（退役信号：`contract.test.ts` 里的 `@ts-expect-error` 不再成立）。
- `data/fake.ts`：开发用的进程内假后端（回答来自 `mock/contract/` 的契约形状样本），只在
  `import.meta.env.DEV` 下加载，`satisfies AdminApi`，生产构建不产出它的 chunk。

查询键是 `[路由名, 规范化参数]`（账号详情 `['account', { id }]`）。写操作按 `data/views/writes.ts`
的矩阵先取消再失效相关键，凡失效 `status` 的写计划同时失效 `events`（状态带随写操作重读；只读的「核对」不在此列，它要求每个参与的读都答成功）；部分成功（账号已写、重载失败等）单独报告，不当作整体失败。

**轮询。** 顶栏状态 15 秒；账号页的列表与状态 3 秒、状态带的事件与调用数 30 秒；账号详情 10 秒（它的状态带只读一次，写操作后按矩阵重读）；首页的账号、状态与「最近的事」、成员首页的可用模型与近期调用 15 秒；项目详情「受影响的事」30 秒；事件侧滑面板进行中的事 10 秒（已结束的事不再读，不存在的事不重试）；调用详情与调用页标签里的事件每个 ID 只读一次；`ledger_not_ready` 10 秒后重取；
调用页的在途列表与在途总数 5 秒；在途调用的详情 3 秒（结束后不再读）；Codex 登录状态 1.5 秒（上一次回答未回前不发下一次）。页面隐藏或会话不在 `in` 时不轮询。
轮询成功同时刷新会话的最近成功时刻，所以页面可见期间导航不再多发探测（滑动续期）。

**提前读。** 指针或焦点在顶栏的导航项上停满 50 毫秒，或手指按下的一刻，就先读那一页打开时要的数（`data/queries.ts` 的 `readPageAhead`），
点下去时页面带着数打开。提前读与页面自己的读用同一组查询键和同一个有效期，还新鲜的不再读；没有登录、封禁暂停期间不提前读；读不到时不提示，页面打开时再读一次。

**首次读。** 回答还没到或读失败时，页面照样先有标题与工具栏；没有自己卡片的块用 `DataState` 的 `framed`，把「正在读取」或失败的原因写在卡片里，不散在页面底色上；整页只有一句话时（没有这个账号、时间窗不对、没有这个页面）用 `EmptyLine` 的 `framed`，同样写在卡片里；计数条以「—」占位，读着的时候标 `aria-busy`。「正在读取」晚 150 毫秒才显示（`.late`），读得快时不闪；读失败的说明立刻显示。

**再读失败。** 块里已有回答时，轮询或重读失败保留原内容，并在同一块里写出那次失败（能重试的给「重试」），用
`components/blocks/DataState.tsx` 的 `StaleNote`（有过回答且这次读失败才画 `DataState`，否则为空）；新加会重读的块同样接上。
同一处说明也管首次读失败的（首页网关状态、账号页状态带、事件块没有行时）直接写 `DataState`；说明外面要包卡片正文的（设置 · 网关两张卡）按卡片正文的出现条件写。
顶栏「账号」角标、调用页「进行中」格的数、账号池的排队与在途数沿用上次的数，不另说。

**403 封禁暂停。** `data/poll.ts` 的 `hold`：收到封禁类 403（`banned` 等）后暂停全部读与轮询，
块内显示原因与「重试」；之后真实探测成功、hold 期间发出的写成功或用户重试即解除（`pollGeneration` 递增，旧回答作废）；会话变化（登录、登出或会话结束）也解除，旧回答按会话代次作废。

**当前可用页面与双视角装配。** 控制台采用固定左侧心智分组导航与 Cordis 模块装配，按 `GET /admin/v1/capabilities` 返回的 `features`、`permissions` 与 `actor.role` 自动装卸页面与操作入口：
- **管理员视角**：运行态（概览 `/`、调用记录 `/calls`、被拒的调用 `/calls/refused`、调用详情 `/calls/:id`）、上游供给（模型与账号 `/accounts`、账号详情/新建/编辑含 `source_tags` 标签编辑）、使用与权限（项目 `/projects` 与 `/projects/:name`、团队与权限 `/team`、API Keys `/keys`，后两项仅在启用 `features.team` 且具相应权限时挂载；团队额度 `/budgets`，仅在启用 `features.budgets` 且有权查看时挂载）与设置 `/settings`（失败模式、配置态只读 Key、插件路径与网关重载，启用 `features.pricing` 时还有价格）。
- **普通成员视角**：登录后自动重定向至 `/my` 四页自助工作台——工作台（`/my`，含只统计本人调用的实时条、启用团队额度时的本人额度卡片、我能用的模型与过去 24 小时本人调用结果、接入你的工具代码生成器、我的用量与近期调用）、我的 Keys（`/my/keys`，活跃总配额 `x / 32` 与单主 Key 子配额 `y / 16`）、我的项目（`/my/projects` 与 `/my/projects/:name`）及调用记录（`/my/calls` 与 `/my/calls/:id`）；成员侧不渲染管理员导航，不发任何管理员全池接口请求，严格遵守 ADR-0299 脱敏与参数白名单。
- `pagesProvided`（`data/pages.ts`）全部为真，导航项与左上角徽标都是链接。项目名只含字母、数字、`_`、`-` 且不是 `none`、`by-name`（忽略大小写）时，详情地址是 `/admin/projects/<名>`（成员侧 `/admin/my/projects/<名>`）；其余名字（如含 `/` 的 `lab/eval` 或中文名）走 `by-name?name=<原名>`，刷新与直接打开同样可用。没报项目的调用没有详情页，对应的链接打开 `/admin/calls?project=none`（成员侧 `/admin/my/calls?project=none`）。调用详情地址为 `/admin/calls/<ID>?process=<进程开始时刻>`（成员侧 `/admin/my/calls/<ID>?process=<进程开始时刻>`），粘贴不带 `process` 的旧调用链接时自动按回答补全。

**项目与团队设置。** `config.yaml` 声明的项目（`origin: "config"`）设置保持只读，其成员资格与存储态项目（`origin: "store"`）、分组分源（`source_tags` 与交互式连线画布）、成员范围控制、以及父子两级 `gwk_` Key 均可在启用 `store-keys` 后通过 `/team` 与 `/keys` 管理；单管理员兼容态或未启用 `features.team` 时自动隐藏团队与存储态 Key 入口。网关未启用 `store-keys` 时，成员的 `/my/keys` 仍可查看、收窄和永久停用已有 Key，新建、派生与轮换不可用并说明原因。Key 能授予什么、能到达哪些账号统一由 `components/keys/grants.ts` 按归属人计算：共享项目对任何角色都要求成员资格，管理员也不例外。高危操作（新建用户、变更角色、重置他人密码、重新启用用户，以及新建/派生/轮换/调整 `gwk_` Key）只接受当前浏览器登录会话，禁用用户与永久停用 Key 保持应急双通道可用。
- 被拒页「因没报项目被拒」计数读 `outcome=refused&code=project_required`；「按报的项目」不列 `none`，没带项目名的被拒调用从调用列表「更多筛选」的「报的项目」选「未报项目」回查（`declared_project=none`）。

**失败模式。** 设置里每种模式一张卡：用途、来源、默认用它的项目，和最能区分模式的四个值（重试轮数、没进展时限、账号满时、后备模型）；下面是全部 14 项的逐项对照。
格子里只写短词：没写的项写「默认」，绿色是可换模型，蓝色是等空位，黄色是不重试；完整的说法和配置里的原文在指着或点一下那个词时给出，在参数名上按一下能一次看到各模式的说法。
「仅看差异」只留各模式做法不同的行，一项都没写的模式不参与比较。链接 `/admin/settings?section=policies#policy-<模式名>` 落在那种模式的卡片上，并点亮对照表里它的那一列；窄屏的对照表一次显示一种模式。

**用量。** 契约的 `usage` 只由 `src/lib/usage.ts` 的 `usageView` 解读：`input_tokens`、`cache_read_tokens`、`cache_write_tokens`、`output_tokens` 四项互不相交，「入」是前三项之和，「出」是最后一项，「用量」是四项之和；`source` 为 `unavailable` 的项是未知，不当作 0，`estimated` 的数带「≈」；入或出有一侧未知时，合计在表格里写「至少」，在大数字下面写明缺的是哪一侧；这四项之外的计量单独列出，不加进 token。

**时刻。** 一件事发生在什么时候，用 `When` 与 `WhenRange`（`src/components/data/names.tsx`）写，总带着日子：当天写「今天 14:02」，六天以内写星期，更早写月日；一段时间的两头在同一天时，后一头只写钟点。时刻在英文句子中间时加 `inText`，写作小写的 today。

**图表。** 柱子严格按调用数画；薄到不足一个像素的一段不画，确切的数在那一根的说明卡里。没救回来的另在零线下逐根标出：写得下写次数，写不下画红点；柱子密到灰点会连成一片时改成一条细线，只标没救回来的。一根柱子代表一天或更久时，日期写在它正下方，写不下就隔一两根写一个，最新的一根总有；更短时，时刻写在一根柱子开头的位置；账本短到只有一根柱子时，写它的开始时刻。图例、说明卡与项目详情计数条里的「其他（含被拒）」把被拒的调用算在内；调用页计数条的「其他结局」不算，被拒另有一格。一天的柱子从几点算起，写在说明卡里。
按一下「其他结局」，列出其中有调用的各种结局和次数（取自同一次汇总的 `outcomes`，不另发请求），选一种就按它筛选；「不可判定」只在有这样的调用、或正按它筛选时才有一格，说明卡里也只在那一根有这样的调用时才写。
首页「走势」是每个项目一条小折线；指着、聚焦或点一下它，没救回来的各格才标出红点，说明卡写调用总数、最忙的一格和没救回来的各格。

**状态带。** 账号列表的「24 小时」列一小时一格，共 24 格，最右一格是此刻所在的小时，窗口开头不足一小时的零头并进第一格；账号详情的状态带对齐上面那张图的时间轴，每格按时长定宽。一格只取一种状态，次序是：无记录（账本还没开始）、凭据锁定、熔断、冷却、有调用、空闲。锁定、熔断与冷却来自事件；调用数来自 `GET /admin/v1/calls/stats` 按账号分组的过去 24 小时，每小时满 1、10、100 个调用各升一档绿；有调用没救回来的那一格顶上另有红色。读不到调用数时照样画事件，其余的格写「没有异常」，不写「空闲」。各种颜色的意思收在账号列表的「图例」按钮里，账号详情里收在状态带的「状态」二字后面，只列这时能出现的几种。规则在 `src/data/views/strip.ts`。

**调用列表的「过程」。** 一次就过、没有等过的调用写「—」；其余写成标签，至多两个，再多写「+1」，按一下看全部的准数。「换号」是 `switches`，「重试」是 `attempts` 减 1 再减 `switches`，「排队」是 `queued_ms`，「等上游」是 `waited_ms`；标签里的时长取两位有效数字。宽 768 到 1199 像素时，项目写在模型下面，过程写在结局下面；更窄时每个调用只有两列。

**调用详情的耗时。** 「耗时构成」把整个调用切成互不重叠的几段：等待冷却、失败尝试、排队等位、首字等待、流式生成；哪一步都没说到的时间满 1% 时写作「其他」。各段加起来就是总时长。首字与生成按尝试记录的 `first_event_ms` 切开；回答一次给全或还没来时，这一段叫「等待回答」。失败的尝试没有自己的时长时，以下一步开始的时刻为限，写「≤」。「过程」每一步一行，长等待默认折叠，按「按真实比例展开」看原样；条至少画 8 像素长，写不进条里的时长写在旁边。「耗时构成」下面的一行同时是「过程」的图例。规则在 `src/pages/calls/` 的 `phases.ts`、`steps.ts` 与 `lane.ts`。
「精确统计」与「省略项简报」默认收起，记录里缺了步骤时展开；没有精确统计的记录直接写明没有。

**账号表的分组。** 账号按主模型分组，收起的组记在本浏览器（`godwit.accounts.closed`）；带状态筛选时各组一律展开，这时的收放不记。

**被拒调用的提醒。** 首页「要你处理」里被拒的调用是已经发生的事，看过就可以收起：行上的「知道了」收起那一个 key，被拒的调用页的「已看完，不再提醒」收起列出的全部 key。
看到哪里记在本浏览器（`godwit.refusedAck`，每个 key 一条 `{at, calls, windows}`，是那时最后一次被拒的时刻、次数，以及按时间窗分开记的次数，没认出 key 的记在 `__unknown__`；规则在 `src/lib/refused-ack.ts`），之后再有调用被拒，那一行就重新出现；次数只在同一个时间窗里比，所以切换 24 小时与 7 天不会把它带回来。账号余额低、凭据锁定这类仍在持续的事没有这个按钮；项目表、调用页与统计不受影响。

**实时流量。** `data/live.ts` 是唯一读实时流的地方：管理员的 `useLive` 读 `live/stream`，成员的 `useMyLive` 读 `my/live/stream`；同一页里用几次都只开一条连接，离开页面即断开。每一帧都是完整状态，断线后不补帧。
- 连接的样子写在 `link` 里：`connecting`、`open`、`broken`（在重连）与 `refused`（回 403，不再试）。5 秒没有第一帧或 25 秒没有任何数据算断开；隔 1、2、5、15、30 秒重试，各加减 20%，收到 `Retry-After` 时不早于它；回 401 走会话失效的流程。标签页隐藏时断开，回到前台立即再连。
- 没有连上时不画走向，读数改用每 15 秒轮询的 `status` 与 `accounts`（成员用进行中的调用数），实时吞吐写「–」；账号节点照轮询到的状态画，整张图变淡，不画成空闲。
- 环图在 `components/live/`：`graph.ts` 排节点和连线，`motion.ts` 算光点，`LiveRing.tsx` 画。节点和标签是页面元素，能用键盘走到；画布只画线和光点，系统要求减少动画时不画光点。右侧放不下全部账号时，先列最近 10 秒有流量的，其余按状态并成至多三项。

**概览一屏。** 窗口宽不小于 1024、高不小于 680 像素时，概览正好占满一屏；更小时各区纵向排列，可以滚动。下方两栏按实测高度只显示整行（`pages/home/fit.ts`），「要你处理」在栏内滚动。

**说明与面板。** 说一个控件做什么用 `Tooltip`；说一个词、一个数字或一根柱背后是什么用 `Peek`：指着或聚焦时看，按一下或点一下就留住，触屏上只靠点；要在里面操作的用 `Popover`。页面上只写结论，补充的说明收在带点线的词后面（`Hint` 说一句话，`Term` 说一个术语），两者都是 `Peek`。整行可点的行用 `rowPress`，行里的 `Peek` 各管各的，不会打开那一行。

**焦点环。** 键盘走到的控件总有一圈完整的环，写法只有 `tokens.css` 里的三种：`--focus-ring` 画在控件外 4 像素以内；控件所在的框会把它裁掉时（横向滚动的页签栏、通栏的行、图表的一格、代码块）用 `--focus-ring-in`，画在控件里面；输入框用较淡的 `--focus-border`。`styles-guard.test.tsx` 不许样式表另写。
会滚动的框在两端留出放得下环的边距；`html` 的 `scroll-padding-block` 让键盘走到的控件停在顶栏页签之下。

**项目账导出。** 项目详情的「导出」在点击时依次读四处：项目的汇总、按结局、按错误码（后两次用汇总回答的有效窗原串），最后读一次网关状态；
前三项任一失败不生成文件，网关状态普通失败时 `gateway` 为 `null`，会话结束、封禁或用户取消则整个导出中止。导出由已解析的值按键表重建，
只承诺结构与数值等价，不保证与服务端原文逐字节相同；超过安全整数的数值会让导出中止。交付两份：JSON 文件与复制到剪贴板的 Markdown 报告，二者出自同一个对象，各自经凭据形态扫描，命中则都不交付。
格式 `godwit.project-ledger.v1` 是公开格式，字段名、类型与含义不得在不升版本号时改动：

| 字段 | 类型 |
| --- | --- |
| `format` | 字符串，固定 `godwit.project-ledger.v1` |
| `generated_at` | 字符串，UTC ISO，三位小数加 `Z` |
| `gateway` | `{version, process_start, snapshot_at}`（三个都是非空字符串，后两个九位小数）或整体 `null` |
| `project` | 字符串，项目名原样 |
| `window` | `{from, to, clipped}`，`from`、`to` 是汇总回答的有效窗九位原串 |
| `consistent` | 布尔 |
| `parts` | 恰好三项（汇总、按结局、按错误码），各为 `{name, snapshot_at, window}` |
| `report` | `{calls, outcomes: {exhausted, stalled, deadline_exceeded}, call_hours, waits, waits_partial, switches, blocked_failures}`，计数为非负安全整数，`outcomes` 三个键都在，缺的记 0，`waits` 缺阶段表示没等过，分位数可为 `null` |
| `answers` | `{summary, by_outcome, by_code}`，经白名单键表重建的契约回答 |

三份回答取自不同时刻，有效窗相同也不保证同一快照；窗、调用总数或按结局之和对不上时 `consistent` 为 `false`，各份的取数时刻与窗写在 `parts` 里。
Markdown 报告只用汇总那一份，不受影响。导出含项目名、错误码、版本、进程时刻与用量，不含逐条调用与对话内容。文件名只含 `[A-Za-z0-9_-]`，项目名中的其他字符各换成一个 `_`。

**事件界面。** 首页「最近的事」、项目详情「受影响的事」、账号页与账号详情的状态带、调用详情的「属于……」一行、调用页的事件标签与筛选，以及侧滑面板都已接入。
面板由地址里的 `ev=<事件 ID>` 打开，宿主在 `AppShell`，`/accounts`、`/accounts/$id`、`/accounts/$id/detail`、`/calls`、`/calls/$id` 五个路由保留这个参数，空的 `ev` 不开面板；打开是一次导航，背后页面不滚动（浏览器「后退」即关闭），
关闭在当前地址上去掉 `ev`，同一次点击已经换了地址时不再多推一条。调用页认 `event`（事件 ID 或 `none`）、`event_impact`（六类，可单独给）与 `period=all`（全部账本）；
`event=none` 与 `event_impact` 同给、或值不合法，页面照常拦下、不发请求。项目详情与被拒的调用页只有 24 小时与 7 天，地址里的 `period=all` 在汇总与列表里都按默认 7 天读。事件列表与详情的查询参数、本地拒绝的条件见 `data/api.ts` 的 `eventsQueryString`、`checkedEventId`。

已知限制：账号 ID 可含 `.`，`/admin/accounts/my.account` 这类带点末段整页刷新时网关返回 404，应用内跳转不受影响；
账号 ID `new`/`New`/`NEW` 的详情走 `/accounts/<id>/detail`（与其他账号的 `/accounts/<id>` 路径不同）；账号上的失败按
`invalid_account` 等契约码分类；已有 Codex 账号在账号详情里重新登录。

## 登录与会话

浏览器会话由网关设置的 HttpOnly cookie 承载，前端不读 cookie、不保存密码、不按 `expires_at`
计时；密码只存在于登录、引导或改密表单的组件状态与对应请求体里。规则集中在
`web/src/data/session.ts`（状态机）与 `web/src/app/session.ts`（接路由、缓存和对话框）：

- 页面加载与每次导航，除无壳层认证页（`/bootstrap`、`/sign-in`、`/change-password`）外，先经 `GET /admin/v1/capabilities` 探测初始化状态、会话与权限；
  - 返回 `{"initialized": false}` 时进入 `/bootstrap` 完成首位管理员初始化；
  - 返回 `401 unauthorized` 时跳到 `/sign-in?next=…`；
  - 返回 `must_change_password: true` 时拦截业务壳并进入 `/change-password`；
  - 正常鉴权后挂载 Cordis 模块壳并按 `features` 与 `permissions` 动态装卸区块。
- 整页加载时的第一次探测由 `index.html` 随页面发出，不等脚本；`data/http.ts` 认领它的回答，只用一次，
  按普通探测的同一套规则处理。
- 探测成功后，`SESSION_RECHECK_MS`（30 秒，只是减少重复请求的取值，不是会话有效期）内的导航和回到
  标签页不再发请求；超过后的导航或回到标签页复核一次，没有定时器。
- 使用中任一普通请求得到 `401` 且 `error.code` 为 `unauthorized` 即结束会话：清空缓存、关闭登录与账户弹层、
  回登录页并带回原位置，显示一次「会话已过期，请重新登录」。`POST /admin/v1/my/password` 的 `401 invalid_current_password`
  只在表单内提示，不误跳登录页；代理等返回的非 JSON 401 也不算会话失效。
- 探测遇到网络、5xx 或 403 时，页面仍渲染，顶部提示条说明原因并提供「重试」；原因码不外露。
- 退出登录先使在途请求作废，再以 `sign-out` 的回答为准；失败时留在原页并提示。
- 登录经 `POST /admin/v1/sign-in` 提交用户名与密码，再以 `capabilities` 确认会话建立；若返回 `must_change_password: true` 直接进入 `/change-password`。
- 左侧栏底部身份菜单按权限提供「修改密码」居中模态 `Dialog` 与「管理 API Token」`460px` 非模态右侧 `Sheet`（创建 `gwa_` 令牌后明文仅存组件内存、关闭卡片或离开即清除）。
- `next` 只接受控制台内的普通路径：`//host`、反斜杠、认证页（`/sign-in`、`/bootstrap`、`/change-password`）及重复的 `/admin` 一律回首页。

开发时的假后端（`src/mock/`）用同一套流程：初始已登录，支持用户名密码登录、修改密码与个人 `gwa_` 令牌管理，`sign-out` 之后探测回 401。

假后端按环境变量换场景，只在 `run dev` 时有效，例如 `VITE_MOCK_LIVE=retry npm --prefix web run dev`：

| 变量 | 取值 |
| --- | --- |
| `VITE_MOCK_LIVE` | 实时流量：`idle` 没有调用；`busy`（缺省）36 个调用，少数失败；`retry` 28 个调用，多数在重试或换号；`broken` 连接一直断开；`crowd` 180 个调用、50 个账号 |
| `VITE_MOCK_ROLE` | `member` 以普通成员登录，缺省是管理员 |
| `VITE_MOCK_TEAM` | `on` 启用团队功能；以成员登录时总是启用 |
| `VITE_MOCK_LEDGER` | `off` 关闭账本 |
| `VITE_MOCK_PRICING`、`VITE_MOCK_BUDGETS`、`VITE_MOCK_RATE` | 计价、团队额度与汇率的场景，取值见 `src/mock/contract/world.ts` 的 `WorldScript` |


## 类型生成

`npm --prefix web run gen:types` 用 `openapi-typescript` 从 `api/admin/openapi.yaml` 生成
`web/src/api/generated/openapi.d.ts`。生成输出不入库，路径写在仓库 `.gitignore` 里；
生成器版本固定在 `web/package.json` 与 `web/package-lock.json`。契约变更后类型检查会失败。

## 构建标签

- 默认构建下，`web` 包走 `web/console_stub.go` 嵌入 `web/placeholder/index.html`，不需要
  `web/dist`；启用管理接口后，二进制在 `/admin/` 下提供该占位页。
- `go build -tags console` 下，`web` 包走 `web/console.go` 嵌入 `web/dist`；`web/dist`
  不存在时编译 `web` 包会失败；启用管理接口后，二进制在 `/admin/` 下提供构建产物。
- `web` 包的两个文件都只提供 `Assets() (fs.FS, []byte, error)`，不注册任何路由；路由与访问控制由 `cmd/godwit` 和 `internal/admin` 负责。

## 构建产物的分片

网关只说 HTTP/1.1，浏览器对一个主机同时只开六条连接。首次打开要的东西正好占满六条：三个脚本文件、打包器自己的一个小文件、
一张样式表，和 `index.html` 发出的会话探测；这样整个控制台只用两次往返就到齐，第三次往返是页面自己的数。

- 能看的页面全部随入口一起加载；只有添加账号、编辑账号与组件页（`/kit`）各自成文件，由 `src/app/router.tsx` 的
  `lazyRouteComponent` 在去那一页时读，读到之前停在原来的页面。
- 样式只有一张表（`vite.config.ts` 的 `cssCodeSplit: false`），随 `index.html` 加载，后到的页面不会没有样式。
- 依赖库按 `codeSplitting` 分成 `react` 与 `libs` 两个文件，控制台自己的代码是第三个；网关升级后内容没变的继续用浏览器缓存。
  单个文件的提示上限用 Vite 的默认值（500 kB）。
- 字体不预加载：预加载会占住连接，页面的数因此更晚到。中文界面最重用 500，不下载 Geist Sans 的 600。

## 分片加载失败

添加账号、编辑账号与组件页的文件可能读不到（网关升级后旧文件已不在，或网络中断）。浏览器是否会真的重读取决于规范变更
whatwg/html#10327（“Don't cache HTTP errors in the module map”）是否已实现：按 MDN 兼容性数据，Chrome/Edge 156、
Firefox 155 起提供，Safari 仅预览版；Vite 默认构建目标覆盖的较老浏览器会把失败留在 module map 里，重复
`import()` 立即以同一错误拒绝。

因此入口 `src/main.tsx` 监听 Vite 预加载辅助派发的 `vite:preloadError`：`src/app/preload.ts`
在每个标签页会话内只自动整页重载一次（`sessionStorage` 标记），之后改为在根节点之外
追加一条错误提示，不再重载，避免分片持续缺失时循环刷新。重载后仍读不到的页面，在外壳里写
「这一页没有加载出来」并给「重新加载」（`router.tsx` 的 `PageFailed`，页面画到一半出错时也是它）。
