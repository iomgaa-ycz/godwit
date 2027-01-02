import i18n from 'i18next'

const zh = {
  title: '实时流量',
  graph: '实时流量图：左侧是项目，右侧是{{to}}',
  side: { projects: '项目', accounts: '账号', models: '模型' },
  inFlight: '在途',
  queued: '排队',
  awaiting: '等待首字',
  streaming: '流式输出',
  waiting: '等待下一轮',
  ofThem: '其中 {{n}} 个正在重试',
  ofThemQueued: '含排队的共 {{n}} 个正在重试',
  node: { key: '节点图例', idle: '空闲', normal: '正常，有请求', switch: '正在换号重试' },
  throughput: '实时吞吐',
  perSecond: '{{n}}/s',
  noProject: '未报项目',
  restProjects_one: '其余 {{n}} 个项目',
  restProjects_other: '其余 {{n}} 个项目',
  restModels_one: '其余 {{n}} 个模型',
  restModels_other: '其余 {{n}} 个模型',
  rest: { normal: '其余 {{n}} 个正常', resting: '{{n}} 个恢复中', attention: '{{n}} 个要处理' },
  goesTo: '去向最多',
  comesFrom: '来自最多',
  share: '{{name}} {{n}}',
  join: '、',
  flows: '调用最多的走向',
  flow: '{{from}} 到 {{to}}：{{counts}}',
  count: '{{what}} {{n}}',
  unassigned: '还没选定',
  recent: '最近 {{s}} 秒：完成 {{ended}}，救回 {{recovered}}',
  recentLost: '最近 {{s}} 秒：完成 {{ended}}，救回 {{recovered}}，没救回来 {{lost}}',
  omitted: '另有 {{n}} 个在途未画出',
  connecting: '正在连接实时流量',
  broken: '实时连接暂停，正在重连 · 数字每 15 秒更新',
  refused: '没有查看实时流量的权限 · 数字每 15 秒更新',
}

const en: typeof zh = {
  title: 'Live traffic',
  graph: 'Live traffic: projects on the left, {{to}} on the right',
  side: { projects: 'projects', accounts: 'accounts', models: 'models' },
  inFlight: 'In flight',
  queued: 'Queued',
  awaiting: 'Awaiting first token',
  streaming: 'Streaming',
  waiting: 'Awaiting next round',
  ofThem: '{{n}} of them retrying',
  ofThemQueued: '{{n}} retrying, queued ones included',
  node: { key: 'Node key', idle: 'Idle', normal: 'Normal, in use', switch: 'Retrying on another account' },
  throughput: 'Throughput',
  perSecond: '{{n}}/s',
  noProject: 'No project',
  restProjects_one: '{{n}} more project',
  restProjects_other: '{{n}} more projects',
  restModels_one: '{{n}} more model',
  restModels_other: '{{n}} more models',
  rest: { normal: '{{n}} more normal', resting: '{{n}} recovering', attention: '{{n}} need action' },
  goesTo: 'Mostly to',
  comesFrom: 'Mostly from',
  share: '{{name}} {{n}}',
  join: ', ',
  flows: 'Flows with the most calls',
  flow: '{{from}} to {{to}}: {{counts}}',
  count: '{{what}} {{n}}',
  unassigned: 'not chosen yet',
  recent: 'Last {{s}} s: {{ended}} ended, {{recovered}} recovered',
  recentLost: 'Last {{s}} s: {{ended}} ended, {{recovered}} recovered, {{lost}} not recovered',
  omitted: '{{n}} more in flight not drawn',
  connecting: 'Connecting to live traffic',
  broken: 'Live connection paused, reconnecting · figures update every 15 seconds',
  refused: 'No permission to watch live traffic · figures update every 15 seconds',
}

export const NS_LIVE = 'live'

function register(): void {
  i18n.addResourceBundle('zh-CN', NS_LIVE, zh, true, true)
  i18n.addResourceBundle('en', NS_LIVE, en, true, true)
}

if (i18n.store) register()
else i18n.on('initialized', register)
