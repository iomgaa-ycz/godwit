# Setting up a team

This page walks through one example: a team runs three jobs on one pool of accounts.

| Job | Project | Settings |
| --- | --- | --- |
| Eval | `eval` | may use acct-01 to acct-08, runs at most 8 calls at once, waits |
| Synthetic data | `synth` | may use acct-01 to acct-08, moves to model-b when no model-a account can answer |
| Demo | `demo` | uses only acct-09 and acct-10, waits 30 seconds |

There are two models: acct-01 to acct-06 serve model-a, and acct-07 to acct-10 serve model-b, with 09 and 10 kept for the demo. The whole configuration is in [docs/examples/team/config.yaml](../examples/team/config.yaml); the sections below go through it piece by piece.

## Without limits, nothing queues

An account's four limit fields, `max_concurrency`, `queue_limit`, `queue_wait` and `max_rpm`, are all off by default. Write none of them and godwit doesn't queue: a crowd of agents all hit the upstream at once, and cooldowns and account switching handle the 429s afterwards. Without limits, the neighboring accounts may take 429s as well.

To queue, give the accounts limits.

## Account limits

Each account is a JSON file in `<data_dir>/accounts/`; the file name without `.json` is the account ID. acct-01 looks like this (angle brackets are placeholders):

```json
{
  "adapter": "openai-compat",
  "models": [{"name": "<upstream model name>", "alias": "model-a"}],
  "credential": "<upstream key>",
  "settings": {"base_url": "https://api.example.com/v1"},
  "max_concurrency": 4,
  "max_rpm": 40,
  "weight": 1
}
```

- `max_concurrency`: how many calls may be in flight on this account at once (0 to 1000; 0 or left out means no limit). When it is full, later calls wait in its line, first come first served, without spending retries. When every account on the model is full, a call waits in all their lines together and the first account to free up takes it.
- `queue_limit`: how many may wait in the line (0 to 10000). `queue_wait`: how many seconds a call may wait in it (0 to 3600). 0 or left out means no limit.
- `max_rpm`: at most this many sends a minute (0 to 10000). godwit books each send inside this account's 61-second window, a minute plus one second of margin. With `queue_wait` written, a call waits at most the shorter of it and 2 minutes for its booking, otherwise at most 2 minutes; past that it moves to the next candidate. It counts only requests per minute. It doesn't cover the vendor's other abuse controls or tokens-per-minute limits.
- Take the numbers from the limits the vendor gives this account, erring low.

You can also add and edit accounts on the console's Accounts page: "Concurrency cap", "Queue cap", "Longest queue wait (s)" and "Requests per minute" are these four fields. Changes take effect without a restart.

## When to choose weighted

When a model has several accounts, godwit orders them by each account's `priority` first (larger first), then within one priority by the selection strategy:

- No strategy: account file-name order, earlier accounts first.
- `smart`: of the accounts with quota to spare, the one whose quota renews soonest goes first, and accounts that have used most of a quota go behind. It suits coding plans whose quota comes in time windows.
- `weighted`: spreads the calls over the accounts by each account's `weight`. Choose it when several accounts are much alike and you want a crowd of agents spread evenly over them.
- `ordered`: the configured order, the same as no strategy.

No strategy, `ordered` and `smart` don't spread calls on purpose. weighted needs three things: `weighted` listed in `plugins`, `strategy: weighted` on the model under `models`, and `weight` in the account files (0 to 1000; 0 counts as 1):

```yaml
plugins:
  - id: weighted
models:
  model-a:
    strategy: weighted
```

A project with an account list gets its own weighted rotation.

## Long jobs use experiment

Jobs that run for days use experiment: when every account is busy it waits, and by default it stays on its model. It returns the reason code `stalled` only after 30 minutes with no progress while nothing else on that model succeeded. Use it either way:

- per call, with the header `X-Godwit-Policy: experiment`;
- as a project default, `policy: experiment`, for every call that names the project and sends no `X-Godwit-Policy`.

Enable experiment in `plugins` (`- id: experiment`). Calls can wait a long time, so give clients a long read timeout, or stream. For a two-hour stall window, derive a mode in the config and pick `overnight` with the header or as a project default:

```yaml
policies:
  overnight:
    base: experiment
    stall: 2h
```

Inheritance is one level only. When a model has a `policies` allow list, `overnight` must be on it.

### Queue limits under experiment

- Projects: an experiment call over the project's `max_concurrency` keeps waiting. The project's `queue_limit` and `queue_wait` don't apply to it and it never gets 429, though it counts toward the line's length. So `eval` sets only `max_concurrency`.
- Accounts: without `queue_limit` and `queue_wait`, a call waits in line until the account can take it, and keeps its place. With them, an experiment call that finds the line full or waits too long has not failed: it goes back to waiting for the next round (up to the 30-minute stall window) and then lines up again, at the back. A standard or online call in the same spot gets 503 (reason `no_sources`) if nothing was sent in that round.
- So accounts used only or mostly by evals can leave both out. When they are shared with work that will only wait briefly, set `queue_wait` to what that work will wait. In the example, acct-01 to acct-08 are shared by `eval` and `synth` and set no `queue_wait`. The demo's project cap of 4 is below the 8 calls its two accounts can run at once, so demo calls wait only in the project's line, at most 10 seconds (the project's `queue_wait`), and a whole call takes at most 30 seconds (`deadline`).

## Known limits

- A call kept by session affinity and first in line waits only on its own account when it is full, not together with the model's other accounts.
- Under standard, when every account is rate-limited and the wait needed is over 30 seconds, the call gets 503 at once (reason `no_sources`), with a `Retry-After` of about 60 seconds the first time and longer as cooldowns grow. To wait, use experiment.
- Cooldowns cover the whole account: one 429 stops that account for every agent for 1 minute or more. In exchange, no other agent runs into it again.
- `max_rpm` counts only requests per minute. It doesn't cover the vendor's other abuse controls or tokens-per-minute limits.

## Keep a few accounts for the demo. The eval can't touch them.

Projects go in the main config under `projects:`. A project not listed there still works; it just has no settings.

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

A call names its project in the `X-Godwit-Project` header, and its key must be allowed that project.

### Default patience

`policy` is the project's default failure mode and `deadline` its default deadline (in config, a duration such as `30s`, or `none` / `0s` for none; per call, the `X-Godwit-Deadline` header takes plain seconds such as `30`). For a call that names the project, the mode comes from the header, then the project, then the model, then standard; the deadline comes from the header, then the project, then the mode, then the call kind's default. `eval` uses experiment and waits; `demo` errors when no answer arrives within 30 seconds. `synth` uses online, which moves to model-b when no model-a account can answer; the model needs a `fallback`:

```yaml
models:
  model-a:
    fallback: [model-b]
```

When no account is usable and a call would have to wait, it fails at once if the needed wait exceeds the mode's `round_wait_max` (`standard` 30s, `experiment` 30m, `online` 8s), and otherwise waits within its deadline; see [circuit breakers and upstream outages](../deployment.md#账号熔断与上游整体中断) (in Chinese).

### Account list

`accounts` lists the account IDs the project may use, compared exactly. Accounts off the list don't exist for the project's calls: they aren't tried, queued on or counted when deciding whether a call has stalled. The list binds only the project that writes it, so other projects can still use those accounts, and calls that bring their own upstream key aren't bound by it. 09 and 10 aren't on `eval`'s list, so the eval can't touch the demo's two accounts.

### Model list

`models` lists the models the project may use, without regard to case. A model off the list gets 403 `model_not_allowed`; fallback models must be on the list too, and those that aren't are never tried.

### Concurrency cap

`max_concurrency` (0 to 1000) is how many of the project's calls may be in flight at once; the rest wait in the project's line, first come first served. `queue_limit` (0 to 10000) caps that line and `queue_wait` (whole seconds, 0 to 3600) caps the wait in it; 0 or left out means no limit, and either one needs `max_concurrency` above 0. A call over a limit gets 429 `project_full` with `Retry-After: 1`; experiment calls ignore these two and keep waiting. Waiting in the project's line isn't a failure, spends no retries and cools no account. A call still counts as one of the project's calls in flight while it waits for an account.

The cap limits how many calls one project runs at once; it doesn't decide which project goes first. For the other projects to always have calls they can run, **keep the sum of the project caps within the pool's total concurrency**, that is, the sum of `max_concurrency` over the accounts those projects share. In the example every account has `max_concurrency: 4`:

- `eval` and `synth` share acct-01 to acct-08, which run up to 32 calls at once; when both call model-a, only acct-01 to acct-06 serve them, up to 24. 8 + 16 = 24, within the limit.
- `demo` uses acct-09 and acct-10, up to 8 calls at once, with a cap of 4.

### Requiring a project

Set `no_project: reject` on `static-keys` and a call without `X-Godwit-Project` gets 400 `project_required`. Next to `keys` it applies to every key; inside one key it overrides that. Without it, calls that name no project go through with no project settings at all, and account lists and caps can be bypassed.

```yaml
  - id: static-keys
    config:
      no_project: reject
      keys:
        - id: eval
          key: "<the eval's caller key>"
          projects: [eval]
        - id: demo
          key: "<the demo's caller key>"
          projects: [demo]
```

One key may have several projects. `none` and names starting with `~` are reserved and can't be project names.

## Connecting three kinds of agents

Point each client at godwit, swap its key for a godwit caller key and name the project. No code changes.

| Inbound | Address | Caller key in | Project in | Accounts used |
| --- | --- | --- | --- | --- |
| OpenAI Chat | `POST /v1/chat/completions`; the SDK's `base_url` is `http://<godwit>/v1` | `Authorization: Bearer` or `X-Godwit-Key` | the `X-Godwit-Project` header | `openai-compat` accounts; with the `chat-anthropic` and `chat-responses` translators, `anthropic` and `codex` accounts too |
| Anthropic Messages | `POST /v1/messages`; `ANTHROPIC_BASE_URL` is `http://<godwit>`, without `/v1` | `x-api-key` or `Authorization: Bearer` | `ANTHROPIC_CUSTOM_HEADERS="X-Godwit-Project: <project>"` | `anthropic` accounts only |
| OpenAI Responses | `POST /v1/responses`; Codex's `base_url` is `http://<godwit>/v1` | `Authorization: Bearer` or `X-Godwit-Key` | `http_headers = { "X-Godwit-Project" = "<project>" }` | `codex` accounts that sign in with ChatGPT, only |

Each inbound is on only when listed in `plugins` (`openai-chat`, `anthropic-messages`, `openai-responses`). Cooldowns, breakers, queues, rate limits, deadlines, failure modes, stall detection and project settings work the same on every inbound, over the same account state.

An eval script speaks OpenAI Chat. With the official OpenAI Python SDK (`max_retries=0` leaves the retrying to godwit, so retries don't stack):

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

A coding agent run inside the eval speaks Anthropic Messages, for example Claude Code:

```sh
export ANTHROPIC_BASE_URL=http://127.0.0.1:8317
export ANTHROPIC_AUTH_TOKEN="$GODWIT_API_KEY"
export ANTHROPIC_CUSTOM_HEADERS="X-Godwit-Project: eval"
```

Or OpenAI Responses, for example Codex, in `~/.codex/config.toml`:

```toml
model_provider = "godwit"

[model_providers.godwit]
name = "godwit"
base_url = "http://127.0.0.1:8317/v1"
env_key = "GODWIT_API_KEY"
http_headers = { "X-Godwit-Project" = "eval" }
```

godwit doesn't store answers, so every Responses call carries its full context: `previous_response_id`, `conversation` and `background: true` get 400 `unsupported_parameter`.

Worth knowing:

- A client that can't send custom headers needs a key with `no_project: allow`. Its calls have no project, and project settings don't reach them.
- The coding-agent inbounds don't translate: they forward requests and answers in the same protocol. Re-asking after an empty reply exists only on translated streams, and continuing a cut stream exists only on translated Chat-to-Messages streams; neither applies on the coding-agent inbounds.
- Claude Code under experiment needs some of its timeouts raised, and so does Codex's idle timer; the [coding-agent section of the deployment guide](../deployment.md#编码-agent-入口) (in Chinese) lists each one.

## Reading the books on Monday

List `ledger` in `plugins` with a `dir`. Create the directory first, and give it to one godwit process only:

```yaml
  - id: ledger
    config:
      dir: "/srv/godwit/data/ledger"
```

The ledger writes one line per call into a file per local date, with the project, key, waits, account switches and outcome, and never the content of requests or answers. The console's project pages and call statistics read it: one row per job with how many calls it made, how many godwit recovered, how many failures it caught and how many were not recovered; open a project to see the queues and account switches. "Export" on the project page produces the lower half of the finished-job report; see the [report template](run-report.md).

To see what each job costs, enable `pricing` as well; the [pricing section of the deployment guide](../deployment.md#计价与成本) (in Chinese) shows how to write it and which two outside addresses it visits. An administrator can then enter unit prices, multiply the official price or mark a model as free in the console under Settings → Pricing, without editing the config file.

For the state of things right now, open the console's Overview: which accounts each project's calls are running on, how many are in flight, how many are queued and what needs attention, all on one screen. If an account's breaker is open and you know the upstream is back, click "Reset breaker" in the accounts table. The live strip on a member's Workspace page counts only that member's calls.

The ledger doesn't sync each line to disk, so a power cut can lose the last few lines, and when its observation queue is full it drops records and counts them. Past dates are compressed to `.jsonl.gz`; to read them with jq, decompress first with `gzip -dc`.

## Read the books, then give each job a budget

A concurrency cap limits how many calls run at once, not how much a job uses in a week. To limit the total, list `budgets` after `pricing`. It needs a directory of its own, created first:

```yaml
  - id: pricing
    config:
      dir: "/srv/godwit/data/pricing"
  - id: budgets
    config:
      dir: "/srv/godwit/data/budgets"
      timezone: Asia/Shanghai
      rules:
        - id: eval-5h-tokens         # the eval can't use up everyone's 5-hour window
          project: eval
          metric: tokens
          cap: 44000000
          cycle: hours
          cycle_hours: 5
          enforce: false
        - id: eval-weekly-model-a    # how much model-a the eval may use in a week
          project: eval
          model_pattern: model-a
          metric: tokens
          cap: 333000000
          cycle: week
          enforce: false
        - id: demo-hourly-calls      # a loop on the demo key stops within the hour
          key_id: demo
          metric: requests
          cap: 222
          cycle: hours
          cycle_hours: 1
          enforce: false
```

The numbers are made up; set them from your own books. Start with `enforce: false` everywhere: it counts as usual and refuses nothing. After a week or two, look at `used` and `would_reject_calls` (how many calls it would have refused) in `godwit budgets list -json`, then switch to `true`. No restart needed.

- `tokens` counts standard tokens: output weighs 5, a cache read 0.1, and you can change the weights. It suits accounts on coding plans best, because it doesn't depend on prices.
- Budgets stack: every one that covers a call must have room. Once the week's model-a is used up above, the eval can still use model-b.
- When a budget is used up, new calls get 429 `budget_exceeded` with the seconds until it resets in `Retry-After`. Calls already running are not cut off.
- `model_pattern` is compared with the model name callers write, which is the `alias` in the account file.
- A budget on one person is created by an administrator through the admin API, not in the configuration file. Members can also put a budget on their own keys, to stop an agent of theirs that runs away.

The [team budgets section of the deployment guide](../deployment.md#团队额度) (in Chinese) has the full rules, the ways to write a model pattern, backups and going back to an older version.
