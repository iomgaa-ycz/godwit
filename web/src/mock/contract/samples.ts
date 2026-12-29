// The contract-shaped samples of the development gateway: presets, config,
// plugins and the accounts of the fake pool. Everything is a plain value of the
// contract's types; nothing here is read by a production bundle.

import { SINGLE_ADMIN_CAPABILITIES, type AccountFileView, type Capabilities, type Config, type Plugins, type PolicyTable, type PresetView } from '../../data/contract'

export const CAPABILITIES: Capabilities = {
  ...SINGLE_ADMIN_CAPABILITIES,
  actor: { id: 'usr_dev', username: 'admin', role: 'admin' },
  permissions: [
    'accounts.manage',
    'accounts.read_all',
    'auth.change_own_password',
    'auth.manage_own_tokens',
    'calls.read_all',
    'calls.read_own',
    'gateway.read',
    'gateway.reload',
    'keys.manage_all',
    'keys.manage_own',
    'projects.manage',
    'projects.read_all',
    'projects.read_own',
    'sources.read_scoped',
    'team.manage',
  ],
}

/** What an administrator of a gateway with the team on may do. */
export const TEAM_ADMIN_CAPABILITIES: Capabilities = { ...CAPABILITIES, features: { ...CAPABILITIES.features, team: true } }

/** A signed-in member of the same gateway: only what is their own. */
export const MEMBER_CAPABILITIES: Capabilities = {
  ...TEAM_ADMIN_CAPABILITIES,
  actor: { id: 'usr_lin', username: 'lin', role: 'member' },
  permissions: ['auth.change_own_password', 'auth.manage_own_tokens', 'calls.read_own', 'keys.manage_own', 'projects.read_own', 'sources.read_scoped'],
}

export const NOW_MS = Date.UTC(2026, 11, 17, 8, 0, 0)

/** An instant to the second, as the account answers write it. */
export const at = (offsetMs: number): string => new Date(NOW_MS + offsetMs).toISOString().replace('.000Z', 'Z')
/** An instant to nine digits, as the call answers write the identity of a snapshot. */
export const nine = (offsetMs: number): string => new Date(NOW_MS + offsetMs).toISOString().replace('Z', '000000Z')

const plan = (id: string, description: string, base: string, metering: PresetView['metering'], model: string, extra: Partial<PresetView> = {}): PresetView => ({
  id,
  adapter: 'openai-compat',
  description,
  settings: { base_url: base, plan: id.replace(/-intl$/, '') },
  auth: 'key',
  metering,
  suggested_models: [model],
  top_up_url: null,
  low_balance: null,
  group: 'plan',
  ...extra,
})

export const PRESETS: PresetView[] = [
  plan('glm-coding', 'GLM Coding Plan', 'https://open.bigmodel.cn/api/coding/paas/v4', 'quota', 'glm-5.3'),
  plan('glm-coding-intl', 'GLM Coding Plan international', 'https://api.z.ai/api/coding/paas/v4', 'quota', 'glm-5.3'),
  plan('minimax-token', 'MiniMax Token Plan', 'https://api.minimax.cn/v1', 'quota', 'MiniMax-M3'),
  plan('minimax-token-intl', 'MiniMax Token Plan international', 'https://api.minimax.io/v1', 'quota', 'MiniMax-M3'),
  plan('kimi-code', 'Kimi Code', 'https://api.kimi.com/coding/v1', 'quota', 'kimi-k3.1-pro'),
  plan('qwen-token-plan', 'Qwen Token Plan', 'https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1', 'none', 'qwen3-coder-plus'),
  plan('openai', 'OpenAI', 'https://api.openai.com/v1', 'none', 'gpt-5.5', { group: 'payg', settings: { base_url: 'https://api.openai.com/v1' } }),
  plan('deepseek', 'DeepSeek', 'https://api.deepseek.com/v1', 'balance', 'deepseek-v4-pro', {
    group: 'payg',
    top_up_url: 'https://platform.deepseek.com/top_up',
    low_balance: { amount: '100', currency: 'CNY' },
  }),
  plan('qwen', 'Qwen international', 'https://dashscope-intl.aliyuncs.com/compatible-mode/v1', 'none', 'qwen3-coder-plus', { group: 'payg', settings: { base_url: 'https://dashscope-intl.aliyuncs.com/compatible-mode/v1' } }),
  { ...plan('anthropic', 'Anthropic', 'https://api.anthropic.com', 'none', 'claude-sonnet-5-5', { group: 'payg' }), adapter: 'anthropic', settings: { base_url: 'https://api.anthropic.com' } },
  { id: 'codex', adapter: 'codex', description: 'ChatGPT Codex', settings: {}, auth: 'device_code', metering: 'quota', suggested_models: ['gpt-5.5-codex'], top_up_url: null, low_balance: null, group: 'login' },
]

const ZERO_TABLE: PolicyTable = { retry_budget: null, max_rounds: null, backoff_base: null, backoff_max: null, round_wait_max: null, stall: null, deadline: null, fallback: null, on_full: null, pushback: null, unreached: null, transient: null, source_dead: null, request_rejected: null }
const rule = (retry: boolean, count: boolean, max: string) => ({ retry, count, max_failures: max })

export const CONFIG: Config = {
  config_path: '/etc/godwit/godwit.yaml',
  accounts_dir: '/etc/godwit/accounts',
  listen: '127.0.0.1:8080',
  models: [
    { model: 'glm-5.3', strategy: 'smart', fallback: ['MiniMax-M3'], policy: 'standard', policies: null },
    { model: 'MiniMax-M3', strategy: null, fallback: [], policy: 'standard', policies: null },
    { model: 'deepseek-v4-pro', strategy: 'ordered', fallback: [], policy: 'online', policies: ['online', 'experiment'] },
  ],
  policies: [
    {
      name: 'standard',
      base: null,
      builtin: true,
      plugin: null,
      table: { ...ZERO_TABLE, retry_budget: '6', max_rounds: '3', backoff_base: '1s', backoff_max: '30s', round_wait_max: '2m', stall: '45s', deadline: '10m', fallback: true, on_full: 'wait', pushback: rule(true, false, 'unlimited'), unreached: rule(true, true, '3'), transient: rule(true, true, '4'), source_dead: rule(false, true, '1'), request_rejected: rule(false, false, '1') },
    },
    { name: 'online', base: 'standard', builtin: true, plugin: null, table: { ...ZERO_TABLE, deadline: '90s', on_full: 'end' } },
    { name: 'experiment', base: 'standard', builtin: true, plugin: null, table: { ...ZERO_TABLE, deadline: 'none', round_wait_max: 'stall', retry_budget: 'unlimited' } },
  ],
  projects: [{ name: 'eval', origin: 'config', policy: 'experiment', deadline: '6h0m0s', max_concurrency: 4, queue_limit: null, queue_wait_s: null, models: null, accounts: null }],
  keys: [
    { id: 'team-a', projects: ['alpha'], byok: false, no_project: null, source: 'file', origin: 'config' },
    { id: 'lab', projects: [], byok: true, no_project: null, source: 'file', origin: 'config' },
  ],
  auth_plugins: ['auth/key'],
  keys_listed: true,
  keys_complete: true,
  keys_error: null,
  byok: true,
  proxy_set: true,
  forward_all_headers: false,
  expose_account_headers: false,
  records: { detail_limit: 50 },
  events: {
    slow_first_token: { enabled: true, threshold: '30s' },
    merge_gap: '2m',
    running: true,
    budget: { records: 5000, fragments: 4000, associations: 20000, summaries: 1000, inflight: 500, detail_items: 200, edges: 2000, hits: 1000, groups: 200, output_bytes: 1048576 },
  },
}

const slot = (name: Plugins['slots'][number]['slot'], onPath: boolean, ids: string[], disabled: string[] = []): Plugins['slots'][number] => ({
  slot: name,
  on_path: onPath,
  plugins: ids.map((id) => ({ id, builtin: !id.includes('/x-'), enabled: !disabled.includes(id) })),
})

export const PLUGINS: Plugins = {
  slots: [
    slot('ingress', true, ['ingress/openai_chat', 'ingress/anthropic_messages', 'ingress/openai_responses']),
    slot('kind', true, ['kind/chat', 'kind/embedding']),
    slot('auth', true, ['auth/key']),
    slot('transform', true, ['transform/headers']),
    slot('cache', true, ['cache/memory']),
    slot('meter', true, ['meter/tokens']),
    slot('strategy', true, ['strategy/ordered', 'strategy/smart', 'strategy/weighted']),
    slot('upstream', true, ['upstream/openai_compat', 'upstream/anthropic', 'upstream/codex']),
    slot('translator', true, ['translator/chat_to_responses']),
    slot('policy', true, ['policy/standard', 'policy/x-lab'], ['policy/x-lab']),
    slot('observer', false, ['observer/ledger']),
    slot('sink', false, ['sink/log']),
    slot('store', false, ['store/file']),
    slot('api', false, ['api/admin']),
  ],
}

export const file = (adapter: string, rest: Record<string, unknown> = {}): AccountFileView => ({ adapter, ...rest })
