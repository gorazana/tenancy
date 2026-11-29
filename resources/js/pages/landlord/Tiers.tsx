import { DrawerSection } from '@core/components'
import { t } from '@core/lib/i18n'
import { useRef } from 'react'
import { router } from '@inertiajs/react'
import {
  Button,
  Checkbox,
  DataTable,
  Drawer,
  EmptyState,
  Field,
  Glyph,
  PageHeader,
  RowMenu,
  Select,
  Status,
  Textarea,
  useConfirm,
  type DataTableColumn,
  type RowMenuItem,
} from '@core/components'
import { DataToolbar } from '@core/components/DataToolbar'
import { usePageForm } from '@core/lib'
import type {
  TiersPage,
  TierRow,
  TierDrawer as DrawerModel,
  Action,
} from '../../types/generated'
import routes from '../../routes.generated'
export default function Tiers(p: TiersPage) {
  const confirm = useConfirm()
  const pending = useRef(false)
  const act = async (item: Action) => {
    if (pending.current || !item.action) return
    pending.current = true
    const accepted =
      !item.confirm ||
      (await confirm({
        message: item.confirm,
        confirmLabel: item.confirmLabel,
        intent: 'danger',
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
  const columns: DataTableColumn<TierRow>[] = [
    {
      key: 'name',
      label: t('tenancy.tier'),
      hideable: false,
      render: (r) => (
        <span className="ui-identity">
          <span className="ui-data-mark ui-data-mark-sm" data-tone="purple">
            <Glyph name="tier" />
          </span>
          <span className="ui-identity-text">
            <span className="ui-identity-name">{r.name}</span>
            <span className="ui-identity-meta">
              <code>{r.code}</code>
              {r.server_label && ` · ${r.server_label}`}
            </span>
          </span>
        </span>
      ),
    },
    {
      key: 'description',
      label: t('tenancy.description'),
      render: (r) =>
        r.description || <span className="ui-cell-muted">{t('tenancy.no_description')}</span>,
    },
    {
      key: 'status',
      label: t('tenancy.status'),
      render: (r) => <Status status={r.active ? 'active' : 'inactive'} />,
    },
  ]
  const items = (r: TierRow): RowMenuItem[] =>
    r.menu.flatMap((item) => {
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
  return (
    <div className="ui-ws-page">
      <PageHeader
        glyph="tier"
        tone="purple"
        title={t('tenancy.tiers_and_plans')}
        help={{
          title: t('tenancy.about_tiers'),
          body: t('tenancy.tiers_group_tenant_licences_tenants_assigned'),
        }}
        description={t(p.related.length ? 'tenancy.tiers_and_plans_description' : 'tenancy.tiers_and_plans_description_unlinked')}
        actions={
          <>
            {p.related.map((link) => (
              <Button key={link.href} label={link.label} href={link.href} emphasis="ghost" glyph={link.glyph} />
            ))}
            {p.can_create && (p.rows.length > 0 || p.search) && (
              <Button
                label={t('tenancy.new_tier')}
                href={routes.tiers.index.url({}, { query: { new: 1 } })}
                emphasis="solid"
                glyph="add"
              />
            )}
          </>
        }
      />
      <section className="ui-data">
        <h2 className="ui-sr-only" id="tiers-heading">
          {t('tenancy.tier_catalogue')}
        </h2>
        <DataToolbar
          form="tiers-query"
          action={routes.tiers.index.url()}
          search={p.search}
          label={t('tenancy.search_tiers')}
          placeholder={t('tenancy.search_tiers_by_code_name_or')}
          table="tiers"
          columns={p.columns}
          summary={t('tenancy.tier_count', { count: p.total })}
        />
        {p.rows.length ? (
          <DataTable
            name="tiers"
            labelledby="tiers-heading"
            rows={p.rows}
            rowKey="code"
            columns={columns}
            rowMenu={(r) => (
              <RowMenu label={t('tenancy.actions_for_name', { name: r.name })} items={items(r)} />
            )}
          />
        ) : (
          <EmptyState
            icon="tier"
            title={p.search ? t('tenancy.no_tiers_match_your_search') : t('tenancy.no_tiers_yet')}
            body={
              p.can_create
                ? t('tenancy.tenants_can_operate_without_a_tier')
                : t('tenancy.tenants_can_operate_without_a_tier_2')
            }
            action={
              p.search
                ? { label: t('tenancy.clear_filters'), href: routes.tiers.index.url(), emphasis: 'ghost' }
                : p.can_create
                  ? {
                      label: t('tenancy.new_tier'),
                      href: routes.tiers.index.url({}, { query: { new: 1 } }),
                      glyph: 'add',
                    }
                  : undefined
            }
          />
        )}
      </section>
      {p.drawer && <TierDrawer key={p.drawer.action} drawer={p.drawer} />}
    </div>
  )
}
function TierDrawer({ drawer: d }: { drawer: DrawerModel }) {
  const form = usePageForm({ ...d.form })
  const servers = d.servers || []
  return (
    <Drawer
      title={d.editing ? t('tenancy.edit_tier') : t('tenancy.new_tier')}
      subtitle={t('tenancy.tier_drawer_subtitle')}
      closeUrl={d.close_url}
      glyph="tier"
      tone="purple"
      footer={
        <>
          <Button href={d.close_url} emphasis="ghost">
            {t('tenancy.cancel')}
          </Button>
          <Button
            type="submit"
            form="tier-form"
            emphasis="solid"
            glyph="save"
            disabled={form.processing}
          >
            {form.processing
              ? t('tenancy.saving')
              : d.editing
                ? t('tenancy.save_changes')
                : t('tenancy.add_tier')}
          </Button>
        </>
      }
    >
      <form
        data-ui-guide="tenancy.tier.save"
        className="ui-form"
        id="tier-form"
        action={d.action}
        method="post"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          form.transform((data) => ({
            name: data.name,
            description: data.description,
            active: data.active ? '1' : '',
            ...(servers.length ? { server: data.server } : {}),
          }))
          form.submit('post', d.action)
        }}
      >
        <DrawerSection aria-label={t('tenancy.tier_details')}>
          <div className="ui-form-grid">
            <Field
              id="name"
              name="name"
              label={t('tenancy.tier_name')}
              value={form.data.name}
              onChange={(e) => form.setData('name', e.target.value)}
              required
              maxLength={200}
              error={form.errors.name}
            />
          </div>
          <Textarea
            id="description"
            name="description"
            label={t('tenancy.description')}
            value={form.data.description}
            onChange={(e) => form.setData('description', e.target.value)}
            optional
            maxLength={10000}
            rows={3}
            error={form.errors.description}
          />
          {servers.length > 0 && (
            <Select
              id="server"
              name="server"
              label={t('tenancy.new_isolated_databases_go_to')}
              value={form.data.server}
              onChange={(e) => form.setData('server', e.target.value)}
              options={servers.map((s) => ({ value: s.key, label: s.label }))}
              help={t('tenancy.where_a_tenant_on_this_tier')}
              error={form.errors.server}
            />
          )}
          <Checkbox
            name="active"
            value="1"
            label={t('tenancy.active_tier')}
            hint={t('tenancy.tenants_assigned_to_an_inactive_tier')}
            checked={form.data.active}
            onChange={(e) => form.setData('active', e.target.checked)}
          />
        </DrawerSection>
      </form>
    </Drawer>
  )
}
