# Quickstart

This page goes from creating directories to godwit running, the console open in your browser, a first call sent and that call showing on the project page. It uses [docs/examples/quickstart/config.yaml](../examples/quickstart/config.yaml): one example project, `eval`, with the ledger on.

The Docker command below uses host networking, which works only on Linux. On macOS and Windows, see "Without Docker" at the end.

## 1. Create the directories and the config

From the repository root:

```sh
mkdir -p ~/godwit/config ~/godwit/data/accounts ~/godwit/data/admin \
  ~/godwit/data/state ~/godwit/data/ledger ~/godwit/data/discovery \
  ~/godwit/data/codex-tokens
cp docs/examples/quickstart/config.yaml ~/godwit/config/config.yaml
```

godwit doesn't create directories: missing `accounts/`, `admin/`, `state/`, `ledger/` or `codex-tokens/` refuses startup; without `discovery/` it still starts, keeping discovered model lists in memory only until restart. `admin/` stores administrators, password hashes and personal management API tokens; `ledger/` holds the call history that the console's project pages read; `codex-tokens/` is for accounts that sign in with ChatGPT.

Open `~/godwit/config/config.yaml` and replace `replace-with-a-random-caller-key` with a random string of your own, for example the output of `openssl rand -hex 24`. That is the caller key, called `GODWIT_API_KEY` below:

```sh
export GODWIT_API_KEY="<the caller key you wrote into the config>"
```

## 2. Build the image

From the repository root, build an image with the embedded console from the current source tree (the earlier published `0.1.0` image predates `admin.state_dir` and rejects the example config on this page):

```sh
docker build -t godwit:dev .
```

## 3. Run it with one command

```sh
docker run --rm --name godwit --network host --user "$(id -u):$(id -g)" --stop-timeout 960 \
  -v ~/godwit/config:/config:ro -v ~/godwit/data:/data godwit:dev
```

godwit listens on `127.0.0.1:8317`. It starts with an empty accounts directory and logs a `no accounts loaded` warning; you add accounts in the next steps.

Host networking is needed because by default the console accepts only direct requests from the same machine. With `-p` port mapping, requests arrive from the Docker bridge and are refused (403 `remote_disabled`). Reaching the console from another machine needs HTTPS in front of godwit; the [deployment guide](../deployment.md#远程访问与-https) (in Chinese) has the details. `--user` lets the container read and write `~/godwit` as you.

## 4. Initialize the first administrator and open the console

On first startup, godwit writes a one-time bootstrap token file with mode `0600` (valid for 30 minutes) to `~/godwit/data/admin/bootstrap-token`; the log prints its path and expiry but never the token itself. Open <http://127.0.0.1:8317/admin/>, paste the bootstrap token, choose your administrator username and password, and sign in (or initialize offline while stopped with `godwit admin init -config <config file>`).

To use admin CLI commands later, open the identity menu at the bottom of the sidebar in the console, issue a personal `gwa_` API token, and export it as `GODWIT_ADMIN_TOKEN`.

## 5. Add an account and set its limits

On the console's Models & Accounts page, choose "Add account", pick a preset, enter the upstream key, and enter `<upstream-model>=model-a` in "Models" (the `=` gives the model an alias so callers keep asking for `model-a` even when you change vendors). Expand "Advanced settings", set "Concurrency cap" to 4 and "Requests per minute" to 40 (the account name defaults to `acct-01`), then click "Test and save".

The saved account file is `~/godwit/data/accounts/acct-01.json` and looks like this (angle brackets are placeholders):

```json
{
  "adapter": "openai-compat",
  "models": [{"name": "<upstream model name>", "alias": "model-a"}],
  "credential": "<upstream key>",
  "settings": {"base_url": "https://api.openai.com/v1"},
  "max_concurrency": 4,
  "max_rpm": 40
}
```

- `max_concurrency: 4`: this account runs at most 4 calls at once. Extra calls wait in its line, first come first served, without spending retries.
- `max_rpm: 40`: at most 40 sends a minute. godwit books each send inside this account's 61-second window (waiting at most the shorter of `queue_wait` and 2 minutes, or 2 minutes if unset, before moving to the next candidate; it counts only requests per minute, not other vendor controls or tokens-per-minute limits).
- Leave both out and nothing queues: a crowd of agents all hit the upstream at once, and cooldowns and account switching handle the 429s afterwards. `queue_limit` and `queue_wait` are unlimited by default too; see [Setting up a team](team-setup.md).

You can also skip the console and put files like this in `accounts/`; godwit loads them by itself, without a restart. Keep keys out of command-line arguments and shell history.

Each inbound protocol uses its own accounts. OpenAI Chat uses `openai-compat` accounts, and because the config enables the translators, `anthropic` and `codex` accounts too. Anthropic Messages uses only accounts of the `anthropic` adapter (the `anthropic` preset, or a vendor's Anthropic-compatible endpoint). OpenAI Responses uses only `codex` accounts that sign in with ChatGPT: choose Codex when adding the account in the console, or run `docker exec -it -e GODWIT_ADMIN_TOKEN godwit godwit codex login acct-codex`.

## 6. Send your first call

Point each client at godwit, use `GODWIT_API_KEY` as its key, and name the project with `X-Godwit-Project: eval`. A call without a project is refused (400 `project_required`) because the config sets `no_project: reject`.

`eval` uses experiment by default (the example config already enables it in `plugins`): when every account is busy it waits, and it stays on its model. Give scripts a long read timeout, or stream.

**OpenAI Chat** (eval scripts, the OpenAI SDK):

```sh
curl http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer $GODWIT_API_KEY" \
  -H "X-Godwit-Project: eval" \
  -H "Content-Type: application/json" \
  -d '{"model": "model-a", "messages": [{"role": "user", "content": "Hello"}]}'
```

With the official OpenAI Python SDK:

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
reply = client.chat.completions.create(
    model="model-a",
    messages=[{"role": "user", "content": "Hello"}],
)
```

`max_retries=0` leaves the retrying to godwit, so retries don't stack.

**Anthropic Messages** (Claude Code):

```sh
export ANTHROPIC_BASE_URL=http://127.0.0.1:8317
export ANTHROPIC_AUTH_TOKEN="$GODWIT_API_KEY"
export ANTHROPIC_CUSTOM_HEADERS="X-Godwit-Project: eval"
claude
```

The address has no `/v1`. The model names Claude Code asks for must be served by an `anthropic` account; an alias in the account's `models` can match them. For interactive use, add `X-Godwit-Policy: online` on a second line; headers are separated by newlines:

```sh
export ANTHROPIC_CUSTOM_HEADERS=$'X-Godwit-Project: eval\nX-Godwit-Policy: online'
```

Running Claude Code under experiment needs some of its timeouts raised first; the [coding-agent section of the deployment guide](../deployment.md#编码-agent-入口) (in Chinese) lists them.

**OpenAI Responses** (Codex): add a provider to `~/.codex/config.toml` and select it:

```toml
model_provider = "godwit"

[model_providers.godwit]
name = "godwit"
base_url = "http://127.0.0.1:8317/v1"
env_key = "GODWIT_API_KEY"
http_headers = { "X-Godwit-Project" = "eval" }
```

godwit doesn't store answers, so every request carries its full context, and `previous_response_id` is refused (400 `unsupported_parameter`). The [coding-agent section of the deployment guide](../deployment.md#编码-agent-入口) (in Chinese) has the rest of what to know about Codex.

## 7. Read the books

On the console's Projects page, the `eval` row shows how many calls it made, how many godwit recovered, how many failures it caught and how many were not recovered; open it to see the queues the calls waited in and the accounts they moved between. "Export" on the project page saves the project ledger as JSON and copies the lower half of the finished-job report; see the [report template](run-report.md).

## 8. Stop it

Press Ctrl+C in the terminal running `docker run`, or run `docker stop godwit`. godwit stops taking new requests, waits for the calls in flight and in line to finish, for 15 minutes at most (`shutdown_wait`), saves the account state and exits.

## Next

- The full setup for three jobs sharing one pool: [Setting up a team](team-setup.md).
- Every configuration field: [config.example.yaml](../../config.example.yaml); deployment, presets, call history and remote access: [deployment guide](../deployment.md) (in Chinese).

## Without Docker

You need the Go version named in [go.mod](../../go.mod), and node and npm matching [web/package.json](../../web/package.json). Build the binary with the console from the repository root (`make web-check` downloads the frontend dependencies):

```sh
make web-check
go build -tags console -o bin/godwit ./cmd/godwit
```

After creating the directories in step 1, write the config with this command instead, which replaces the container path `/data` with `~/godwit/data`:

```sh
sed 's#"/data#"~/godwit/data#' docs/examples/quickstart/config.yaml > ~/godwit/config/config.yaml
```

Set the caller key and start it. The other steps are the same (for CLI admin commands, export a personal `GODWIT_ADMIN_TOKEN` and use `bin/godwit` in place of `docker exec -it -e GODWIT_ADMIN_TOKEN godwit godwit`):

```sh
bin/godwit serve -config ~/godwit/config/config.yaml
```
