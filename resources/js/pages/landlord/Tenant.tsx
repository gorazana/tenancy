import { PageHeader, Panel, RecordList, EmptyState } from '@core/components'
import { t } from '@core/lib/i18n'
import { Link, usePage } from '@inertiajs/react'
import {
  Avatar,
  Badge,
  Button,
  Callout,
  DescriptionList,
  Field,
  Glyph,
  HelpTip,
  Select,
  Status,
} from '@core/components'
import { formatDate, sentence } from '@core/lib/format'
import type { SharedProps } from '@core/types/page'
import type { TenantPage } from '../../types/generated'
import { RecordForm, Confirmation } from '../../components/RecordForm'
import { OwnerSection } from '../../components/TenantOwner'
import { TenantDatabase } from '../../components/TenantDatabase'
import { TenantProfile } from '../../components/TenantProfile'
export default function Tenant(p: TenantPage) {
  const { errors } = usePage<SharedProps>().props
  const date = (value: string, empty: string) =>
    value ? formatDate(value) : empty
  const contact = [
    ...(p.profile.contact
      ? [{ term: t('tenancy.head_of_tenant'), value: p.profile.contact }]
      : []),
    ...(p.profile.phone ? [{ term: t('tenancy.phone'), value: p.profile.phone }] : []),
    ...(p.profile.email
      ? [
          {
            term: t('tenancy.email'),
            value: <a href={`mailto:${p.profile.email}`}>{p.profile.email}</a>,
          },
        ]
      : []),
    ...(p.profile.website
      ? [
          {
            term: t('tenancy.website'),
            value: (
              <a
                href={p.profile.website}
                target="_blank"
                rel="noopener noreferrer"
              >
                {p.profile.website}
              </a>
            ),
          },
        ]
      : []),
    ...((p.address_lines || []).length
      ? [
          {
            term: t('tenancy.address'),
            value: (
              <>
                {p.address_lines.map((line, i) => (
                  <span key={i}>
                    {i > 0 && <br />}
                    {line}
                  </span>
                ))}
              </>
            ),
          },
        ]
      : []),
  ]
  return (
    <div data-ui-guide="tenancy.owner.tabs" className="ui-ws-page">
      <PageHeader variant="record" title={p.name} kicker={<>{t('tenancy.tenant')}{' '}<code>{p.slug}</code></>}
        mark={p.logo_url ? (
            <img
              className="ui-record-logo"
              src={p.logo_url}
              width="72"
              height="72"
              alt={t('tenancy.name_logo', { name: p.name })}
            />
          ) : (
            <Avatar name={p.name} size="xl" shape="tile" />
          )} description={p.profile.motto} context={<>{p.platform_site && <Badge label={t('tenancy.platform_site')} tone="info" />}
              <Status status={p.status} label={t('tenancy.tenant_status_2', { status: p.status })} />
              <Status
                status={p.license_status}
                label={t('tenancy.licence_license_status', { license_status: p.license_status })}
              />
              <span
                className="ui-status"
                data-tone={p.live ? 'success' : 'warning'}
              >
                {p.live ? t('tenancy.ready_for_sign_in') : t('tenancy.setup_incomplete')}
              </span></>}
        actions={<>{p.site_url && (
              <a
                className="ui-button"
                href={p.site_url}
                target="_blank"
                rel="noopener noreferrer"
              >
                <Glyph name="globe" />
                {t('tenancy.open_tenant_site')}
              </a>
            )}
            {p.editable && (
              <Button href={`${p.path}/edit`} emphasis="solid" glyph="edit">
                {t('tenancy.edit_tenant')}
              </Button>
            )}</>}
        facts={<DescriptionList variant="record" items={[
            { glyph: 'tier', label: t('tenancy.tier'), value: p.tier_name || t('tenancy.no_tier') },
            {
              glyph: 'calendar',
              label: t('tenancy.licence_window'),
              value: `${date(p.license_starts_at, t('tenancy.open'))} → ${date(p.license_ends_at, t('tenancy.no_end'))}`,
            },
            {
              glyph: 'database',
              label: t('tenancy.storage'),
              value: p.isolated ? t('tenancy.isolated_database') : t('tenancy.shared_database'),
            },
            {
              glyph: 'globe',
              label: t('tenancy.domains'),
              value: (p.domains || []).length,
            },
            {
              glyph: 'people',
              label: t('tenancy.operators'),
              value: (p.operators || []).length,
            },].map(f=>({term:<><Glyph name={f.glyph}/>{f.label}</>,value:f.value}))}/>}/>
      <nav data-ui-guide="tenancy.domain.tabs" className="ui-record-nav" aria-label={t('tenancy.tenant_sections')}>
        {p.tabs.map((t) => (
          <Link
            key={t.key}
            href={t.href}
            preserveState
            preserveScroll
            data-tab={t.key}
            aria-current={t.current ? 'page' : undefined}
          >
            <Glyph name={t.glyph} />
            {t.label}
          </Link>
        ))}
      </nav>
      {p.database_alerts && (
        <Callout
          {...p.database_alerts}
          tone={p.database_alerts.tone === 'danger' ? 'danger' : 'warning'}
        />
      )}
      {p.busy && (
        <Callout
          tone="warning"
          title={t(p.restoring ? 'tenancy.restore_in_progress_title' : 'tenancy.database_transfer_needs_completion')}
          message={t(p.restoring ? 'tenancy.restore_in_progress' : 'tenancy.ordinary_changes_are_paused_until_the')}
          action={p.restoring ? undefined : { label: t('tenancy.open_database'), href: `${p.path}?tab=database` }}
        />
      )}
      {p.archived && (
        <Callout
          tone="warning"
          title={t('tenancy.this_tenant_is_archived')}
          message={t('tenancy.its_data_is_retained_and_tenant')}
          action={{ label: t('tenancy.open_lifecycle'), href: `${p.path}?tab=lifecycle` }}
        />
      )}
      <div className="ui-record-layout">
        <div className="ui-record-main" key={`${p.path}:${p.tab}`}>
          {p.tab === 'overview' && (
            <Panel className="ui-record-section"
              aria-labelledby="tenant-summary"
            >
              <header className="ui-panel-header">
                <div>
                  <h2 id="tenant-summary">
                    <Glyph name="tenant" />
                    {t('tenancy.overview')}
                  </h2>
                  <p>
                    {t('tenancy.access_requires_an_active_tenant_an')}
                  </p>
                </div>
              </header>
              <DescriptionList
                items={[
                  { term: t('tenancy.identifier'), value: <code>{p.slug}</code> },
                  { term: t('tenancy.tenant_status'), value: sentence(p.status) },
                  { term: t('tenancy.licence_status'), value: sentence(p.license_status) },
                  { term: t('tenancy.tier'), value: p.tier_name || t('tenancy.no_tier') },
                  {
                    term: t('tenancy.first_day_of_access'),
                    value: date(p.license_starts_at, t('tenancy.no_start_limit')),
                  },
                  {
                    term: t('tenancy.first_day_without_access'),
                    value: date(p.license_ends_at, t('tenancy.no_end_limit')),
                  },
                ]}
              />
              {!p.profile_empty ? (
                <>
                  <h3 className="ui-record-subheading">{t('tenancy.contact')}</h3>
                  <DescriptionList items={contact} />
                </>
              ) : (
                p.editable && (
                  <p className="ui-help">
                    <Link href={`${p.path}?tab=profile`}>
                      {t('tenancy.add_a_logo_address_and_contact')}
                    </Link>{' '}
                    {t('tenancy.whenever_youre_ready')}
                  </p>
                )
              )}
              {p.editable && (
                <RecordForm
                  action={`${p.path}/status`}
                  label={t('tenancy.update_status')}
                  busyLabel={t('tenancy.updating')}
                  className="ui-inline-fields"
                >
                  <Select
                    id="status"
                    name="status"
                    label={t('tenancy.tenant_status')}
                    options={p.status_options}
                    defaultValue={p.status}
                    error={errors?.status}
                  />
                </RecordForm>
              )}
            </Panel>
          )}
          {p.tab === 'profile' && <TenantProfile page={p} />}
          {p.tab === 'domains' && (
            <Panel className="ui-record-section"
              aria-labelledby="tenant-domains-title"
            >
              <header className="ui-panel-header">
                <div>
                  <div className="ui-data-title-line">
                    <h2 id="tenant-domains-title">
                      <Glyph name="globe" />
                      {t('tenancy.domains')}{' '}
                      <span
                        className="ui-count-badge"
                        aria-label={t('tenancy.count_domains', { count: (p.domains || []).length })}
                      >
                        {(p.domains || []).length}
                      </span>
                    </h2>
                    <HelpTip title={t('tenancy.domains')} body={t('tenancy.tip_domains')} />
                  </div>
                  <p>
                    {t('tenancy.exact_web_addresses_where_people_sign')}{' '}
                    {t('tenancy.primary_domain_explained')}
                  </p>
                </div>
              </header>
              {(p.domains || []).length ? (
                <RecordList rows={p.domains} rowKey={d=>d.host} renderRow={d=><>
                      <span className="ui-record-list-main">
                        <Glyph name="globe" />
                        <a
                          href={`https://${d.host}`}
                          target="_blank"
                          rel="noopener noreferrer"
                        >
                          <code>{d.host}</code>
                        </a>
                        {d.primary && (
                          <Badge label={t('tenancy.primary_domain')} tone="info" />
                        )}
                      </span>
                      {!d.primary && p.can.add_domain && !p.busy && !p.archived && (
                        <RecordForm
                          action={`${p.path}/domains/primary`}
                          label={t('tenancy.make_primary')}
                          ariaLabel={t('tenancy.make_host_primary', { host: d.host })}
                          glyph="pin"
                        >
                          <input type="hidden" name="host" value={d.host} />
                        </RecordForm>
                      )}
                      {p.can.remove_domain && !p.busy && !p.archived &&
                        (!d.primary || p.domains.length === 1) && (
                        <RecordForm
                          action={`${p.path}/domains/remove`}
                          label={t('tenancy.remove')}
                          glyph="delete"
                          confirm={{
                            message: t('tenancy.remove_host_from_this_tenant_people', { host: d.host }),
                            confirmLabel: t('tenancy.remove_domain'),
                          }}
                        >
                          <input type="hidden" name="host" value={d.host} />
                        </RecordForm>
                      )}
                </>} />
              ) : (
                <EmptyState compact title={t('tenancy.no_domain_yet_add_the_tenants')} />
              )}
              {p.can.add_domain && !p.busy && !p.archived && (
                <RecordForm
                  data-ui-guide="tenancy.domain.save"
                  action={`${p.path}/domains`}
                  label={t('tenancy.add_domain')}
                  glyph="add"
                  busyLabel={t('tenancy.adding')}
                  className="ui-inline-fields"
                >
                  <Field
                    id="host"
                    name="host"
                    label={t('tenancy.add_a_domain')}
                    defaultValue={p.old_host}
                    placeholder="portal.example.org"
                    required
                    maxLength={253}
                    error={errors?.host}
                  />
                </RecordForm>
              )}
            </Panel>
          )}
          {p.tab === 'people' && (
            <Panel className="ui-record-section"
              aria-labelledby="tenant-people-title"
            >
              <header className="ui-panel-header">
                <div>
                  <h2 id="tenant-people-title">
                    <Glyph name="people" />
                    {t('tenancy.people')}
                  </h2>
                  <p>
                    {t('tenancy.platform_operators_manage_this_tenant_here')}
                  </p>
                </div>
              </header>
              <h3 className="ui-record-subheading">{t('tenancy.platform_operators')}</h3>
              {(p.operators || []).length ? (
                <RecordList className="ui-people" rows={p.operators} rowKey={(_,i)=>i} renderRow={o=>(
                      <span className="ui-identity">
                        <Avatar name={o.name} size="sm" shape="tile" />
                        <span className="ui-identity-text">
                          <span className="ui-identity-name">{o.name}</span>
                          <span className="ui-identity-meta">{o.email}</span>
                        </span>
                      </span>
                )} />
              ) : (
                <EmptyState compact title={t('tenancy.no_platform_operators_assigned')} />
              )}
              {p.editable && p.can.provision_owner && <OwnerSection page={p} />}
            </Panel>
          )}
          {p.tab === 'database' && p.database && (
            <TenantDatabase page={p} database={p.database} />
          )}
          {p.tab === 'lifecycle' &&
            !p.busy &&
            (p.can.archive || p.can.update) && (
              <Panel className="ui-danger-zone ui-record-section"
                aria-labelledby="tenant-lifecycle-title"
              >
                <header className="ui-panel-header">
                  <div>
                    <div className="ui-data-title-line">
                      <h2 id="tenant-lifecycle-title">
                        <Glyph name="archive" />
                        {t('tenancy.lifecycle')}
                      </h2>
                      <HelpTip title={t('tenancy.lifecycle')} body={t('tenancy.tip_lifecycle')} />
                    </div>
                    <p>
                      {t('tenancy.archiving_retains_all_tenant_data_and')}
                    </p>
                  </div>
                </header>
                {p.archived
                  ? p.can.update && (
                      <RecordForm
                        action={`${p.path}/restore`}
                        label={t('tenancy.restore_tenant')}
                        glyph="sync"
                        busyLabel={t('tenancy.restoring')}
                      />
                    )
                  : p.can.archive && (
                      <RecordForm
                        action={`${p.path}/archive`}
                        label={t('tenancy.archive_tenant')}
                        glyph="archive"
                        intent="danger"
                        busyLabel={t('tenancy.archiving')}
                        confirm={{
                          message:
                            t('tenancy.archive_this_tenant_tenant_access_will'),
                          confirmLabel: t('tenancy.archive_tenant'),
                        }}
                      >
                        <Confirmation
                          id="archive-confirm"
                          errorKey="archive_confirm"
                          label={t('tenancy.i_understand_this_will_disable_tenant')}
                        />
                      </RecordForm>
                    )}
              </Panel>
            )}
        </div>
        <aside className="ui-record-side" aria-label={t('tenancy.go_live_checklist')}>
          <Panel className="ui-checklist-card">
            <header className="ui-panel-header">
              <div>
                <h2>
                  <Glyph name="check-circle" />
                  {t('tenancy.go_live_checklist')}
                </h2>
                <p>
                  {p.checks_done} of {p.checks_total} done
                </p>
              </div>
            </header>
            <div
              className="ui-progress"
              role="progressbar"
              aria-valuemin={0}
              aria-valuemax={p.checks_total}
              aria-valuenow={p.checks_done}
              aria-label={t('tenancy.setup_progress')}
              data-progress={`${p.checks_done}-${p.checks_total}`}
            >
              <span />
            </div>
            <RecordList ordered className="ui-steps" rows={p.checks} rowKey={c=>c.label}
              rowProps={c=>({className:'ui-step','data-done':c.done?'':undefined})} renderRow={c=><>
                  <span className="ui-step-mark" aria-hidden="true">
                    {c.done && <Glyph name="check" />}
                  </span>
                  <span className="ui-step-text">
                    <span className="ui-step-label">
                      {c.label}
                      <span className="ui-sr-only">
                        {', '}
                        {c.done ? t('tenancy.check_done') : t('tenancy.check_to_do')}
                      </span>
                    </span>
                    {!c.done && (
                      <Link className="ui-step-hint" href={c.href}>
                        {c.hint}
                      </Link>
                    )}
                  </span>
            </>} />
          </Panel>
        </aside>
      </div>
    </div>
  )
}
