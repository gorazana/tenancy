import { t } from '@core/lib/i18n'
import { useRef } from 'react'
import { Link, router } from '@inertiajs/react'
import {
  Badge,
  DataTable,
  PageHeader,
  EmptyState,
  Pagination,
  Button,
  RowMenu,
  Avatar,
  Status,
  Callout,
  useConfirm,
  type DataTableColumn,
  type RowMenuItem,
} from '@core/components'
import {
  DataToolbar,
  OptionMenu,
  FilterChips,
} from '@core/components/DataToolbar'
import { usePagedRows } from '@core/lib/pagedRows'
import { formatDate } from '@core/lib/format'
import type { TenantsPage, TenantRow, Action } from '../../types/generated'
import { TenantDrawer } from '../../components/TenantDrawer'
import routes from '../../routes.generated'

export default function Tenants(props: TenantsPage) {
  return <Directory key={props.list_url} {...props} />
}
function Directory(props: TenantsPage) {
  const { rows, pagination, root, loading, loadMore, loadFailed } = usePagedRows(
    props.rows,
    props.pagination,
    props.list_url,
    'tenancy/landlord/Tenants',
  )
  const confirm = useConfirm()
  const pending = useRef(false)
  const act = async (item: Action) => {
    if (pending.current || !item.action) return
    pending.current = true
    const accepted =
      !item.confirm ||
      (await confirm({
        title: item.confirmLabel || item.label,
        message: item.confirm,
        confirmLabel: item.confirmLabel,
        intent: item.intent === 'danger' ? 'danger' : undefined,
      }))
    if (!accepted) {
      pending.current = false
      return
    }
    router.post(item.action, item.fields || {}, {
      preserveScroll: true,
      onFinish: () => {
        pending.current = false
      },
    })
  }
  const menu = (row: TenantRow): RowMenuItem[] =>
    row.menu.flatMap((item) => {
      const entry: RowMenuItem = {
        label: item.label,
        glyph: item.glyph,
        href: item.href,
        intent: item.intent === 'danger' ? 'danger' : undefined,
        onClick: item.action
          ? () => {
              void act(item)
            }
          : undefined,
      }
      return item.separator ? [{ label: '', separator: true }, entry] : [entry]
    })
  const columns: DataTableColumn<TenantRow>[] = [
    {
      key: 'name',
      label: t('tenancy.tenant_2'),
      hideable: false,
      render: (r) => (
        <Link className="ui-identity" href={r.view_url}>
          <Avatar name={r.name} size="sm" shape="tile" />
          <span className="ui-identity-text">
            <span className="ui-identity-name">{r.name}</span>
            <span className="ui-identity-meta">{r.slug}</span>
          </span>
          {r.platform_site && <Badge label={t('tenancy.platform_site')} tone="info" />}
        </Link>
      ),
    },
    {
      key: 'status',
      label: t('tenancy.status'),
      render: (r) => <Status status={r.status} />,
    },
    {
      key: 'licence',
      label: t('tenancy.licence'),
      render: (r) => (
        <>
          <Status status={r.license_status} />
          {r.license_ends_at && (
            <span className="ui-cell-muted">
              {' '}
              until {formatDate(r.license_ends_at)}
            </span>
          )}
        </>
      ),
    },
    {
      key: 'tier',
      label: t('tenancy.tier'),
      render: (r) =>
        r.tier_name ? (
          <span className="ui-chip">{r.tier_name}</span>
        ) : (
          <span className="ui-cell-muted">{t('tenancy.no_tier')}</span>
        ),
    },
    {
      key: 'database',
      label: t('tenancy.database'),
      render: (r) => (
        <span className="ui-chip" data-tone={r.isolated ? 'secondary' : 'stone'}>
          {r.isolated ? t('tenancy.isolated') : t('tenancy.shared')}
        </span>
      ),
    },
  ]
  return (
    <div data-ui-guide="tenancy.domain.choose" className="ui-ws-page">
      <PageHeader
        glyph="tenant"
        tone="secondary"
        title={t('tenancy.tenants')}
        help={{
          title: t('tenancy.about_tenants'),
          body: t('tenancy.each_tenant_is_a_tenant_with'),
        }}
        description={t('tenancy.every_tenant_on_the_platform_with')}
        actions={
          props.can_create ? (
            <Button
              label={t('tenancy.add_tenant')}
              href={props.create_url}
              emphasis="solid"
              glyph="add"
            />
          ) : undefined
        }
      />
      {props.database_alerts && (
        <Callout
          {...props.database_alerts}
          tone={props.database_alerts.tone === 'danger' ? 'danger' : 'warning'}
        />
      )}
      <section data-ui-guide="tenancy.owner.choose" className="ui-data">
        <h2 className="ui-sr-only" id="tenants-heading">
          {t('tenancy.tenant_directory')}
        </h2>
        <DataToolbar
          form="tenants-query"
          action={routes.tenants.index.url()}
          search={props.query}
          label={t('tenancy.search_tenants')}
          placeholder={t('tenancy.search_by_tenant_name_or_identifier')}
          hidden={{ per_page: props.per_page }}
          menus={<OptionMenu {...props.filter_menu} />}
          table="tenants"
          columns={props.columns}
          links={
            props.can_view_tiers
              ? [
                  {
                    label: t('tenancy.tiers_and_plans'),
                    glyph: 'tier',
                    href: routes.tiers.index.url(),
                  },
                ]
              : []
          }
        />
        <FilterChips chips={props.filter_chips || []} />
        {rows.length ? (
          <div ref={root} aria-busy={loading}>
            <DataTable
              name="tenants"
              labelledby="tenants-heading"
              columns={columns}
              rows={rows}
              rowKey="id"
              rowMenu={(r) => (
                <RowMenu label={t('tenancy.actions_for_name', { name: r.name })} items={menu(r)} />
              )}
            />
          </div>
        ) : (
          <EmptyState
            icon="tenants"
            title={
              props.filtered
                ? t('tenancy.no_tenants_match_these_filters')
                : t('tenancy.no_tenants_yet')
            }
            body={
              props.filtered
                ? t('tenancy.try_another_name_status_or_tier')
                : t('tenancy.add_a_tenant_to_start_managing')
            }
            action={
              props.filtered
                ? { label: t('tenancy.clear_filters'), href: routes.tenants.index.url() }
                : props.can_create
                  ? {
                      label: t('tenancy.add_tenant'),
                      href: props.create_url,
                      emphasis: 'solid',
                      glyph: 'add',
                    }
                  : undefined
            }
          />
        )}
        <Pagination {...pagination} loadMore={loadMore} loadingMore={loading} loadFailed={loadFailed} />
      </section>
      {props.drawer && (
        <TenantDrawer key={props.drawer.action} drawer={props.drawer} />
      )}
    </div>
  )
}
