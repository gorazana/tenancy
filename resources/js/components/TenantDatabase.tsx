import { Panel, DescriptionList, Select } from '@core/components'
import { t } from '@core/lib/i18n'
import { usePage } from '@inertiajs/react'
import { Callout, Glyph, HelpTip } from '@core/components'
import { formatDate } from '@core/lib/format'
import type { SharedProps } from '@core/types/page'
import type { TenantPage, TenantDatabase as Model } from '../types/generated'
import { RecordForm, Confirmation } from './RecordForm'
export function TenantDatabase({
  page: p,
  database: d,
}: {
  page: TenantPage
  database: Model
}) {
  const { errors } = usePage<SharedProps>().props
  const many = (d.servers || []).length > 1
  return (
    <Panel className="ui-record-section"
      aria-labelledby="tenant-database-title"
    >
      <header className="ui-panel-header">
        <div>
          <div className="ui-data-title-line">
            <h2 id="tenant-database-title">
              <Glyph name="database" />
              {t('tenancy.database')}
            </h2>
            <HelpTip title={t('tenancy.database')} body={t('tenancy.tip_database')} />
          </div>
          <p>
            {t('tenancy.where_this_tenants_records_are_stored')}
          </p>
        </div>
      </header>
      <div className="ui-placement" data-isolated={p.isolated}>
        <span className="ui-placement-art" aria-hidden="true">
          <Glyph name={p.isolated ? 'lock' : 'database'} />
        </span>
        <div className="ui-placement-text">
          <p className="ui-placement-kicker">{t('tenancy.storage_in_use')}</p>
          <p className="ui-placement-title">
            {p.isolated
              ? `${t('tenancy.isolated_database')}${many && d.server ? ' · ' + d.server : ''}`
              : t('tenancy.shared_database')}
          </p>
          <p className="ui-placement-body">
            {p.isolated
              ? t('tenancy.used_by_this_tenant_alone')
              : t('tenancy.shared_with_other_tenants_every_record')}
          </p>
        </div>
        <span className="ui-chip" data-tone={p.isolated ? 'secondary' : 'stone'}>
          {p.isolated ? t('tenancy.isolated') : t('tenancy.shared')}
        </span>
      </div>
      {p.isolated && (
        <DescriptionList variant="facts" className="ui-placement-facts" items={[
          {term:<>{t('tenancy.database_id')}{' '}<HelpTip title={t('tenancy.database_id')} body={t('tenancy.a_random_identifier_the_platform_gave')}/></>,value:<code className="ui-database-id">{d.id}</code>},
          ...(d.server?[{term:t('tenancy.server'),value:d.server}]:[]),
          ...(d.created?[{term:t('tenancy.created'),value:formatDate(d.created)}]:[]),
        ]}/>

      )}
      {d.pending && (
        <Callout
          tone="warning"
          title={t('tenancy.a_move_is_in_progress')}
          message={t('tenancy.records_are_being_moved_to_transfer', { transfer_target_label: d.transfer_target_label })}
        />
      )}
      {d.cleanup && (
        <Callout
          tone="info"
          title={t('tenancy.clean_up_pending')}
          message={t('tenancy.the_previous_database_still_holds_a')}
        />
      )}
      {p.can.transfer && !p.archived && (
        <div className="ui-record-block">
          <h3 className="ui-record-subheading">
            {d.transfer_target ? t('tenancy.finish_the_move') : t('tenancy.change_storage')}{' '}
            <HelpTip
              title={t('tenancy.changing_storage')}
              body={t('tenancy.the_tenant_pauses_briefly_while_its')}
            />
          </h3>
          {!d.can_run_transfer ? (
            <p className="ui-help">
              {t('tenancy.activate_the_tenant_before_changing_its')}
            </p>
          ) : !d.can_isolate ? (
            <p className="ui-help">
              {t('tenancy.changing_storage_is_not_available_on')}
            </p>
          ) : (
            <RecordForm
              action={`${p.path}/transfer`}
              label={d.transfer_target ? t('tenancy.resume_the_move') : t('tenancy.move_tenant')}
              glyph="sync"
              busyLabel={t('tenancy.moving_records')}
              confirm={{
                message:
                  t('tenancy.move_this_tenants_records_now_the'),
                confirmLabel: t('tenancy.move_tenant'),
              }}
            >
              {d.transfer_target ? (
                <>
                  <p>{t('tenancy.resume_the_recorded_move_to')}{' '}{d.transfer_target_label}.</p>
                  <input
                    type="hidden"
                    name="connection"
                    value={d.transfer_target}
                  />
                </>
              ) : (
                <Select className="ui-destination" id="destination" name="destination" label={t('tenancy.move_to')}
                  defaultValue={d.destination} error={errors?.destination}
                  help={t(p.isolated?'tenancy.leaving_this_database_deletes_it_once':'tenancy.new_database_help')}
                  options={[
                    ...(p.isolated?[{value:'shared',label:t('tenancy.shared_database')}]:[]),
                    ...(!many?[{value:'new',label:t(p.isolated?'tenancy.new_isolated_database_replaces':'tenancy.new_isolated_database')}]:[]),
                  ]}
                  groups={many?[{label:t(p.isolated?'tenancy.new_isolated_database_replaces':'tenancy.new_isolated_database'),options:[
                    {value:'new',label:`${t('tenancy.on')} ${d.default_server.label} ${t('tenancy.tier_default')}`},
                    ...d.servers.filter(server=>server.key!==d.default_server.key).map(server=>({value:`new:${server.key}`,label:`${t('tenancy.on')} ${server.label}`})),
                  ]}]:undefined}/>

              )}
              <Confirmation
                id="transfer-confirm"
                errorKey="transfer_confirm"
                label={t('tenancy.i_understand_the_tenant_pauses_while')}
              />
            </RecordForm>
          )}
        </div>
      )}
      {p.can.migrate && (
        <div className="ui-record-block ui-record-row">
          <div>
            <h3 className="ui-record-subheading">
              {t('tenancy.tenant_tables')}{' '}
              {d.schema_known && (
                <span
                  className="ui-status"
                  data-tone={d.schema_pending ? 'warning' : 'success'}
                >
                  {d.schema_pending
                    ? `${d.schema_pending} ${d.schema_pending === 1 ? 'update' : 'updates'} waiting`
                    : t('tenancy.up_to_date')}
                </span>
              )}
            </h3>
            <p className="ui-help">
              {t('tenancy.created_automatically_when_a_tenant_is')}{' '}<code>{t('tenancy.artisan_tenant_migrate')}</code>.
            </p>
          </div>
          {!p.busy &&
            !p.archived &&
            (!d.schema_known || d.schema_pending > 0) && (
              <RecordForm
                action={`${p.path}/migrate`}
                label={t('tenancy.apply_updates')}
                glyph="sync"
                busyLabel={t('tenancy.applying_updates')}
              />
            )}
        </div>
      )}
    </Panel>
  )
}
