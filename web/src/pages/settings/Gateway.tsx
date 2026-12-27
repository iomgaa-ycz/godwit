import { Fragment } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { CopyButton } from '../../components/ui/copy-button'
import { useConfig, useStatus } from '../../data'
import { configFacts, processFacts } from '../../data/views/settings'
import { NS } from './i18n'
import { Card, Row, SectionHead, State } from './parts'
import { ReloadCard } from './Reload'

/** A sentence that names a file, a header or a variable: the name is set in Mono. */
function Named({ k }: { k: string }) {
  const { t } = useTranslation(NS)
  return <Trans t={t} i18nKey={k} components={{ s: <span className="mono" /> }} />
}

/** A path to read and to copy: it breaks after a slash, a name in it only when it is wider than the line. */
function Path({ path, label }: { path: string; label: string }) {
  return (
    <span className="set-pathval">
      <span className="mono" title={path}>
        {(path.match(/\/?[^/]+\/?|\//g) ?? []).map((part, i) => (
          <Fragment key={i}>
            {part}
            <wbr />
          </Fragment>
        ))}
      </span>
      <CopyButton text={path} label={label} />
    </span>
  )
}

/** 网关: the reload with its one button, what runs and what it reads, and the forwarding switches (read-only). Each block reads on its own. */
export function GatewaySection() {
  const { t, i18n } = useTranslation(NS)
  const status = useStatus()
  const config = useConfig()
  const process = status.data ? processFacts(status.data, i18n.language) : null
  const facts = config.data ? configFacts(config.data) : null
  /** Neither has answered or failed yet: one line says so for both. */
  const waiting = !process && !facts && !status.isError && !config.isError
  const onOff = (v: boolean) => <State on={v}>{v ? t('gateway.fwd.on') : t('gateway.fwd.off')}</State>
  return (
    <section className="set-sec" aria-labelledby="set-gateway">
      <SectionHead id="set-gateway" title={t('nav.gateway')} sub={<Named k="gateway.sub" />} />
      <div className="set-cards">
        <ReloadCard />
        <div className="set-pair">
          <Card id="set-process" title={t('gateway.process')}>
            <div className="set-rows set-rows--kv">
              {process ? (
                <Row label={t('gateway.version')}>
                  <span className="mono">{process.version}</span>
                </Row>
              ) : null}
              {facts ? (
                <>
                  <Row label={t('gateway.listen')}>
                    <span className="mono">{facts.listen}</span>
                  </Row>
                  <Row label={t('gateway.config')}>
                    <Path path={facts.configPath} label={t('gateway.copy')} />
                  </Row>
                  <Row label={t('gateway.accounts')}>
                    <Path path={facts.accountsDir} label={t('gateway.copy')} />
                  </Row>
                </>
              ) : null}
              {process ? (
                <Row label={t('gateway.started')}>
                  <span className="mono">{process.startedAt}</span>
                </Row>
              ) : null}
            </div>
            {process && facts && !status.isError && !config.isError ? null : (
              <div className="panel__body">
                {process ? <StaleNote query={status} /> : <DataState query={status} />}
                {facts ? <StaleNote query={config} /> : waiting ? null : <DataState query={config} />}
              </div>
            )}
          </Card>

          <Card id="set-fwd" title={t('gateway.fwd.title')}>
            {facts && config.isError ? (
              <div className="panel__body">
                <DataState query={config} />
              </div>
            ) : null}
            {facts ? (
              <div className="set-rows set-rows--switch">
                <Row label={t('gateway.fwd.proxy')} note={<Named k={facts.proxySet ? 'gateway.fwd.proxyNoteSet' : 'gateway.fwd.proxyNoteUnset'} />}>
                  <State on={facts.proxySet}>{facts.proxySet ? t('gateway.fwd.proxySet') : t('gateway.fwd.proxyUnset')}</State>
                </Row>
                <Row label={t('gateway.fwd.allHeaders')} note={<Named k={facts.forwardAllHeaders ? 'gateway.fwd.allHeadersOn' : 'gateway.fwd.allHeadersOff'} />}>
                  {onOff(facts.forwardAllHeaders)}
                </Row>
                <Row label={t('gateway.fwd.account')} note={<Named k="gateway.fwd.accountNote" />}>
                  {onOff(facts.exposeAccountHeaders)}
                </Row>
              </div>
            ) : (
              <div className="panel__body">
                <DataState query={config} />
              </div>
            )}
          </Card>
        </div>
      </div>
    </section>
  )
}
