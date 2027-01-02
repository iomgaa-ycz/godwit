# godwit

**The office went dark. The agents are still fighting over one pool of accounts.**

Every agent brings its own retry loop. They all hit the same account. godwit is a self-hosted LLM gateway for teams running long agent jobs. When a team's jobs and agents share one pool of accounts for days, every call goes through godwit, which queues it, rests accounts that hit a rate limit, cuts off accounts that keep failing, and moves work to accounts that still answer.

- A rate-limited account rests while the next account on that model takes over, and no retry is spent. If dozens of requests in flight land on it together, that counts as one rate limit and the cooldown doesn't double. An account that keeps failing is cut off by its own breaker.
- Set `max_concurrency` and `max_rpm` on an account and extra requests wait in line, first come first served, without spending retries, each send booked inside that account's 61-second window. If the upstream stalls before the first token, godwit holds the stream, sends a keepalive every 15 seconds of silence and resends on another account.
- For runs that last days, add `X-Godwit-Policy: experiment`. It waits when every account is busy and stays on the same model. It lets a call go only after 30 minutes with no progress while nothing else on that model succeeded, then returns a reason code such as `stalled` that your eval framework can tell apart from a wrong answer. The `time.sleep(60)` in your script can go.
- An eval will wait half an hour on its model. A demo won't wait thirty seconds. Patience is a table you pick per request, and a two-hour stall window is three lines of YAML. Each project can set its own default.
- In the config, give each project the accounts and models it may use and a cap on how many calls it may run at once. Accounts off its list are out of its reach, and keys that name no project are refused. On Monday morning the console's project page shows one row per job: how many calls it made, how many godwit recovered and how many failures it caught along the way, and how many were not recovered.
- Agents that speak OpenAI Chat, Anthropic Messages or OpenAI Responses connect without code changes, and once in, eval scripts and coding agents get the same queuing, account switching and project settings. The kernel has never heard of a vendor. Upstreams, protocol translation, account selection and failure modes live in 14 plugin slots. One Go binary, no database, Apache-2.0. Many of the cooldown and first-token constants come from magpie.

[Quickstart](docs/en/quickstart.md) · [Setting up a team](docs/en/team-setup.md) · [Two jobs, one pool, three accounts pulled (90 s)](tools/verify/README.md)

[中文](README.md)

## One account goes down. The rest of your agents keep going.

Cooldowns and breakers are kept per account and are on by default. When an account is rate-limited or keeps failing, only that account stops, and its calls move to another account on the same model. That needs another account on the same model in the pool. Without limits on the accounts, the neighboring accounts may take 429s as well.

## An eval will wait half an hour. A demo won't wait thirty seconds.

Patience can be a project's default, or picked for one call with the `X-Godwit-Policy` and `X-Godwit-Deadline` headers. The eval uses experiment and waits on its model for the upstream to come back; the demo waits 30 seconds:

```yaml
projects:
  eval:
    policy: experiment   # waits when every account is busy, stays on its model
  demo:
    deadline: 30s        # errors after 30 seconds without an answer
```

Enable experiment in `plugins` first.

## Docs

- [Quickstart](docs/en/quickstart.md): from creating the directories to seeing your first call in the console.
- [Setting up a team](docs/en/team-setup.md): account limits, weighted, experiment, project settings, how to connect three kinds of agents, and a budget for each job.
- [Report template for a finished job](docs/en/run-report.md)
- [Configuration example](config.example.yaml): every configuration field, commented in English.
- [Admin API contract](api/admin/openapi.yaml)
- Reference guides, in Chinese: [deployment](docs/deployment.md) (configuration, accounts and presets, call history, pricing, team budgets, admin API, console, Docker) and [migration](docs/migration.md) (moving from direct upstream calls or your own retry layer; how the three failure modes behave).

## What each call cost

Enable the `pricing` plugin and godwit works out the cost of every attempt from its actual usage, failed attempts during retries, account switches and continuations included, and adds it up by project, account and model. It only counts; it never blocks a call.

```yaml
plugins:
  - id: pricing
    config:
      dir: "/srv/godwit/data/pricing"   # create the directory first
      accounts:
        example-relay:
          price_rate: 0.8               # 20% off the catalog price
          models:
            example-model: {input: 111, output: 222, cache_read: 11, cache_write: 133}   # a made-up negotiated price
```

Write negotiated prices under `accounts`. Prices under the global `models` go into the reference cost, and members can work them out from it. With `admin` enabled, an administrator can also set prices in the console under Settings → Pricing: enter unit prices, multiply the catalog price, mark a model as free, or go back to the default. Changes take effect at once and win over the config file for the same target, and you can export them as YAML to move into the config file.

Models without a price of your own use the catalog price. With the defaults godwit regularly fetches two public files: `https://models.dev/api.json` for prices and `https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml` for exchange rates. The requests carry no credential and nothing about your accounts, models or usage. Set `catalog_sync` and `fx_sync` to `false` to stay offline, or point `catalog_url` and `fx_url` at an internal mirror. Prices come from models.dev (MIT); exchange rates are derived from European Central Bank euro reference rates, converted to a US dollar base. See [NOTICE](NOTICE), and [the deployment guide](docs/deployment.md#计价与成本) (in Chinese) for the full rules.

## How much a job may use in a week

To have godwit enforce a limit, list `budgets` after `pricing`. A budget can cover the whole gateway, a project, a person or a key, for every model or only some. It counts reference cost, standard tokens or calls, and resets every few hours, day, week or month:

```yaml
plugins:
  - id: budgets
    config:
      dir: "/srv/godwit/data/budgets"   # create it first; a directory of its own
      rules:
        - id: eval-weekly-large
          project: eval
          model_pattern: "example-large-*"
          metric: tokens
          cap: 333000000                # a made-up cap, in standard tokens
          cycle: week
          enforce: false                # count only; switch to true after a week
```

Once it is used up, new calls get 429 `budget_exceeded` with the time it resets, and calls already running are not cut off. See [team budgets](docs/deployment.md#团队额度) (in Chinese) for the rules, where to start with coding-plan accounts, backups and going back to an older version.

## SDKs

Official clients are provided for Python ([sdk/python](sdk/python/README.md), Python 3.12+, runtime dependencies httpx and anyio 4.4+), Go ([sdk/go](sdk/go/README.md), standalone Go module with zero third-party runtime dependencies) and TypeScript/JS ([sdk/js](sdk/js/README.md), Node 22.12+ ESM with zero runtime dependencies and a `node:http`/`node:https` default transport avoiding undici's 300-second headers timeout). All three clients replay the shared admin contract cases and behavioral scenarios and are verified for parity by `make sdk-check`. The Python example below builds and installs the package offline; see each SDK directory for Go and TypeScript usage:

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
    reply = client.chat("model-a", [{"role": "user", "content": "Hello"}])
    print(reply.text)
    print(reply.call_id, reply.gateway_model, reply.upstream_model)
```

`eval` must be in this caller key's `projects` list.

The gateway does all retries, cooldowns, breakers and queuing for upstream calls, so callers don't need their own. The SDK never retries a complete answer from the gateway; it retries a bounded number of times only when no complete HTTP answer arrived. The SDK doesn't switch addresses, cache, follow redirects or read proxy variables from the environment. Programs that use the official OpenAI SDK can point it at godwit, but must set `max_retries=0` so retries don't stack.

## Response headers and reason codes

`X-Godwit-Call-Id` identifies the call and `X-Godwit-Policy` reports the mode actually used. When an attempt answered, `X-Godwit-Model` and `X-Godwit-Upstream-Model` report the model that served it; `model` in the body keeps the upstream's value. The account header `X-Godwit-Account` is off by default and can appear only with `expose_account_header: true` and only for calls that don't bring their own key. A cache replay has no model or account headers; when a streaming keepalive has already written the headers, the identity may be missing or belong to an attempt that later failed. A call that named a project gets `X-Godwit-Project` back, with the project as authorized.

Every error answer carries `X-Godwit-Outcome`. Error bodies written by godwit also carry a reason code: `no_sources`, `retry_exhausted`, `stalled`, `deadline_exceeded`, `result_invalid` or `internal_error`. Error bodies from the upstream keep their original bytes; use the outcome header to tell the failure types apart.

Model names are matched after trimming surrounding white space and without regard to case; the upstream is sent the name the account itself declares, and the caller sees the name it asked for. When neither the requested model nor its fallbacks have any account, the answer is 404 with reason `model_not_found` and outcome `refused`, without `Retry-After`; a model that has accounts but none usable right now still gets 503 `no_sources`.

## Admin commands

By default the admin API accepts only direct loopback requests; without an `admin` section in the config it is off. To turn it on, point `admin.state_dir` at a directory you have already created. It holds the users, their password hashes, the admin API tokens, and the groups, projects and caller keys of a team:

```yaml
admin:
  state_dir: /var/lib/godwit/admin
```

Create the first administrator in one of two ways. With godwit stopped, run `godwit admin init -config <config file>` and choose a username and password. Or start godwit, read the one-time token from `<state_dir>/bootstrap-token` and finish in the console at `/admin/`. That file has mode `0600` and its token is valid for 30 minutes; the log says where the file is but never prints the token.

From then on, sign in to the console with the username and password. The command line and the SDK use a personal admin API token instead, which starts with `gwa_`: open the identity menu at the bottom of the sidebar in the console to create one, where its plaintext is shown only once.

Administrators land on the overview: which accounts each project's calls are running on right now, how many are in flight and how many are queued, with the things that need attention and recent projects below. When an account's breaker is open, "Reset breaker" in the accounts table ends the pause. Members land on their own Workspace page, where the live strip counts only their own calls.

The command line and the SDK share one contract, [openapi.yaml](api/admin/openapi.yaml):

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

The command line reads the admin API token only from the `GODWIT_ADMIN_TOKEN` environment variable, never from a flag; the Python, Go and TypeScript SDKs take it via `admin_token`, `AdminToken` and `adminToken`. The address comes from `-url`, then `GODWIT_URL`, then `http://127.0.0.1:8317`. Output is a table on stdout, or the raw JSON with `-json`; diagnostics and reason codes go to stderr. Exit codes: 0 success, 1 connection or answer-format failure, 2 usage error, 3 admin error answer, 4 HTTP success but the operation did not succeed. Commands never retry; check an `uncertain` result before acting on it.

### Teams, projects and keys

`static-keys` keeps its keys in the config file, which suits a few fixed callers. To give each person their own keys, enable `store-keys` in `plugins`. It takes no configuration but needs the `admin` section, and it accepts the keys kept in `admin.state_dir`, which start with `gwk_`. The two plugins can run side by side, or you can delete the `static-keys` entry and keep only `store-keys`. If a project name or key ID appears both in the config file and in `state_dir`, godwit refuses to start, and a hot reload is refused as a whole.

Every `gwk_` key belongs to a user, and a call may use only the projects, accounts and models that both the user and the key are allowed. A key's `allowed_cidrs` is matched against the direct TCP peer, which is the proxy's address when the gateway is behind a reverse proxy. A member can use nothing until a group or a setting of their own grants it; an administrator is unlimited unless restricted. Accounts are granted in batches through tags: write `"source_tags": ["standard"]` at the top level of an account file, and groups and users can allow every account with that tag. On the command line the tags go in the JSON file given to `accounts add -definition` or `accounts update -patch`, and `accounts list` and `accounts show` display them. Template accounts can't carry tags.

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

The `users`, `groups`, `projects` and `keys` commands are for administrators. An update keeps the settings you don't name; in `users access` and `projects update`, `null` clears one. In `projects list`, a project whose `origin` is `config` comes from the config file and is read-only here, though it can still be given members; `~username` is the personal project every user has. Creating a user, changing a role, resetting a password, enabling a user again, and creating, deriving, rotating or changing the access of a key are possible only in a signed-in browser session, so the command line and the SDK have no commands for them. A leaked key can be stopped at once with `keys disable`; a disabled key can't be enabled again.

Members run the `my` commands with their own `gwa_` token and see only what concerns them:

```sh
godwit my sources list
godwit my projects list
godwit my calls list -project night-run
godwit my calls stats -period 7d -dimension project
godwit my keys list -include-archived
godwit my keys disable key_1
```

## Development checks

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

`make check` runs Go formatting, vet, lint, the comment check, race tests, fitness tests, the short relay performance tests and the vulnerability scan, plus the frontend checks (`make web-check`) when node and npm matching `web/package.json` are installed; otherwise it prints why it skipped them and goes on. `make sdk-check` runs static checks, offline tests and shared scenarios for Python, Go and TypeScript and verifies three-way contract parity via `tools/sdkparity`; run `make sdk-gen` after updating `api/admin/openapi.yaml` to regenerate Go and TypeScript contract types. A plain build embeds a placeholder page; run `make web-check` first and build with `-tags console` to embed the console, which is served under `/admin/` once the admin API is on. Don't run tests with `-tags live`: tests against real upstreams need separate authorization.

How the offline reference samples are captured: [tools/refcapture](tools/refcapture/README.md) (in Chinese).

## Acknowledgements

Many of the cooldown and first-token constants come from [magpie](https://github.com/yetone/magpie). Thank you. godwit also adapts code from magpie, [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI), [Bifrost](https://github.com/maximhq/bifrost), [OpenAI Codex](https://github.com/openai/codex) and [pi-mono](https://github.com/badlogic/pi-mono). [NOTICE](NOTICE) lists each source's repository, commit and license and the files that adapt it. Catalog prices come from [models.dev](https://github.com/anomalyco/models.dev), and exchange rates are derived from European Central Bank euro reference rates. The third-party packages bundled into the console are listed in [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).

## License

[Apache-2.0](LICENSE).
