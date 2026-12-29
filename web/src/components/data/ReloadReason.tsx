import { useTranslation } from 'react-i18next'
import { reasonWords, type ReloadItem } from '../../data/views/reload'
import { definePageMessages } from '../../i18n/pages'

const zh = {
  line: '第 {{n}} 行',
  unknownReason: '未知原因：{{phrase}}',
  reason: {
    noYaml: '文件里没有 YAML 内容',
    manyYaml: '文件里有不止一份 YAML',
    yamlSyntax: 'YAML 写法有误',
    unknownField: '有不认识的字段',
    wrongType: '字段的值类型不对',
    duplicateKey: '同一个键写了两次',
    pluginEmpty: 'plugins 里有一项是空的',
    pluginConfig: '某个插件的配置不合法',
    modelEntryEmpty: 'models 里有一项是空的',
    modelTable: 'models 配置不合法',
    policyTable: 'policies 配置不合法',
    records: 'records 配置不合法',
    events: 'events 配置不合法',
    projects: 'projects 配置不合法',
    trustedProxies: 'admin.trusted_proxies 不合法',
    secretEnvRemoved: 'admin.secret_env 已不再支持，请从配置里删掉',
    stateDirRequired: 'admin.state_dir 必须写',
    stateDirInvalid: 'admin.state_dir 不合法',
    proxy: 'proxy 不合法',
    listen: 'listen 不合法',
    dataDirRequired: 'data_dir 必须写',
    dataDirInvalid: 'data_dir 不合法',
    shutdownWait: 'shutdown_wait 不合法',
    restart: '改 listen、data_dir 或 admin 要重启网关',
    projectNameStored: 'projects 里有项目和网关里存的项目重名',
    staticKeyIdStored: 'static-keys 里有 key ID 和网关里存的 key 重复',
    configInvalid: '配置文件不合法',
    accountInvalid: '账号文件不合法',
  },
}

const en: typeof zh = {
  line: 'line {{n}}',
  unknownReason: 'Unknown reason: {{phrase}}',
  reason: {
    noYaml: 'The file has no YAML in it',
    manyYaml: 'The file has more than one YAML document',
    yamlSyntax: 'The YAML is malformed',
    unknownField: 'A field is not known',
    wrongType: 'A value has the wrong type',
    duplicateKey: 'A key is written twice',
    pluginEmpty: 'An entry in plugins is empty',
    pluginConfig: 'A plugin’s config is invalid',
    modelEntryEmpty: 'An entry in models is empty',
    modelTable: 'The models config is invalid',
    policyTable: 'The policies config is invalid',
    records: 'The records config is invalid',
    events: 'The events config is invalid',
    projects: 'The projects config is invalid',
    trustedProxies: 'admin.trusted_proxies is invalid',
    secretEnvRemoved: 'admin.secret_env is no longer supported, remove it from the config',
    stateDirRequired: 'admin.state_dir is required',
    stateDirInvalid: 'admin.state_dir is invalid',
    proxy: 'proxy is invalid',
    listen: 'listen is invalid',
    dataDirRequired: 'data_dir is required',
    dataDirInvalid: 'data_dir is invalid',
    shutdownWait: 'shutdown_wait is invalid',
    restart: 'Changing listen, data_dir or admin needs a restart',
    projectNameStored: 'A project in the config has the name of a stored project',
    staticKeyIdStored: 'A key in static-keys has the ID of a stored key',
    configInvalid: 'The config file is invalid',
    accountInvalid: 'The account file is invalid',
  },
}

const NS = definePageMessages('reload-reason', zh, en)

export function ReloadReason({ item }: { item: ReloadItem }) {
  const { t } = useTranslation(NS)
  const words = item.reason ?? reasonWords(null)
  if (!words) return null
  const line = words.line === null ? '' : ` (${t('line', { n: words.line })})`
  return <span>{` ${words.key ? t(`reason.${words.key}`) : t('unknownReason', { phrase: words.phrase })}${line}`}</span>
}
