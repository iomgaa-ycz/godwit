import { definePageMessages } from '../../i18n/pages'

// The page's own strings; the words of the key blocks (tree, form, summary,
// dialogs) are theirs, shared ones come from the shared namespace.
const zh = {
  owner: {
    label: '归属人',
    all: '全部归属人',
    off: '{{name}}（已停用）',
    pick: '选择归属人',
    hint: '项目、模型和账号按归属人已有的权限列出',
  },
  strip: {
    label: 'Key 总览',
    active: '活跃 Key',
    split: '主 Key {{roots}} · 子 Key {{children}}',
    origin: '存储 {{store}} · 配置文件 {{config}}',
    readOnly: '查看只读 Key',
    share: '7 天请求占比',
    rest: '其余 Key',
    noCalls: '这 7 天没有请求',
    ledgerOff: '未启用调用账本，不显示请求占比',
  },
  list: 'Key 目录',
  none: {
    text: '还没有 Key',
    owner: '这位归属人还没有 Key',
    create: '创建第一把 Key',
  },
  detail: {
    label: 'Key 详情',
    copyId: '复制 Key ID',
    owner: '归属人',
    parent: '上级 Key',
    children: '活跃子 Key',
    created: '创建时间',
    archived: '归档时间',
  },
  acts: {
    label: 'Key 操作',
    session: '派生、轮换与调整权限',
    onlyRoot: '子 Key 不能再派生下一层',
    full: '活跃子 Key 已满 {{max}} 把，禁用不用的子 Key 后再派生',
    expired: 'Key 已过期，先调整到期时间',
    archived: '这把 Key 已禁用并归档，不能恢复。',
  },
  out: {
    label: '范围外账号',
    narrowed: '{{id}}：上级 Key 可用，这把 Key 已排除',
    beyond: '{{id}}：不在权限范围内',
  },
  use: {
    title: '过去 7 天',
    curve: '过去 7 天的请求量',
    noCalls: '这 7 天没有请求',
    ledgerOff: '未启用调用账本，不显示用量和最近调用',
  },
  recent: {
    title: '最近调用',
    all: '查看全部调用 →',
    open: '打开调用 {{id}} 的详情页',
  },
}

const en: typeof zh = {
  owner: {
    label: 'Owner',
    all: 'All owners',
    off: '{{name}} (disabled)',
    pick: 'Choose an owner',
    hint: 'Projects, models and accounts are those the owner already has',
  },
  strip: {
    label: 'Key overview',
    active: 'Active keys',
    split: '{{roots}} root · {{children}} derived',
    origin: '{{store}} stored · {{config}} in the configuration file',
    readOnly: 'View read-only keys',
    share: 'Share of requests, 7 days',
    rest: 'Other keys',
    noCalls: 'No requests in these 7 days',
    ledgerOff: 'The call ledger is off, so shares of requests are not shown',
  },
  list: 'Key directory',
  none: {
    text: 'No keys yet',
    owner: 'This owner has no keys yet',
    create: 'Create the first key',
  },
  detail: {
    label: 'Key details',
    copyId: 'Copy key ID',
    owner: 'Owner',
    parent: 'Parent key',
    children: 'Active derived keys',
    created: 'Created',
    archived: 'Archived',
  },
  acts: {
    label: 'Key actions',
    session: 'Derive, rotate and adjust access',
    onlyRoot: 'A derived key cannot have keys of its own',
    full: 'All {{max}} active derived keys are in use; disable one before deriving another',
    expired: 'The key has expired; change its expiry first',
    archived: 'This key is disabled and archived. It cannot be restored.',
  },
  out: {
    label: 'Accounts out of scope',
    narrowed: '{{id}}: the parent key may use it, this key excludes it',
    beyond: '{{id}}: out of scope',
  },
  use: {
    title: 'Past 7 days',
    curve: 'Requests over the past 7 days',
    noCalls: 'No requests in these 7 days',
    ledgerOff: 'The call ledger is off, so usage and recent calls are not shown',
  },
  recent: {
    title: 'Recent calls',
    all: 'View all calls →',
    open: 'Open the page of call {{id}}',
  },
}

export const NS = definePageMessages('keys', zh, en)
