import { DrawerSection, DrawerSectionHeader, ChoiceInput, InlineFeedback } from '@core/components'
import { t } from '@core/lib/i18n'
import { useRef } from 'react'
import { Drawer, Field, DateTimeField, Select, Glyph, Button, HelpTip } from '@core/components'
import { usePageForm } from '@core/lib'
import type { TenantDrawer as Model } from '../types/generated'
import { licenceEnd, licenceDays } from '../lib/licenceDuration'
const slugify = (value: string) =>
  value
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 63)
    .replace(/-+$/g, '')
export function TenantDrawer({ drawer }: { drawer: Model }) {
  const days = licenceDays(drawer.form.license_starts_at, drawer.form.license_ends_at)
  const form = usePageForm({ ...drawer.form,
    license_duration_unit: days ? 'days' : drawer.form.license_ends_at ? 'keep' : 'none',
    license_duration_count: days || '30',
  })
  const duration = form.data.license_duration_unit
  const end = duration === 'keep' ? form.data.license_ends_at : licenceEnd(form.data.license_starts_at, duration, form.data.license_duration_count)
  const following = useRef(
    !form.data.slug || form.data.slug === slugify(form.data.name),
  )
  const nameChanged = (value: string) => {
    form.setData({
      ...form.data,
      name: value,
      slug:
        drawer.creating && following.current ? slugify(value) : form.data.slug,
    })
  }
  return (
    <Drawer
      title={drawer.creating ? t('tenancy.add_a_tenant') : t('tenancy.edit_tenant')}
      subtitle={t('tenancy.drawer_access_help')}
      closeUrl={drawer.close_url}
      glyph="tenant"
      tone="secondary"
      footer={
        <>
          <Button href={drawer.close_url} emphasis="ghost">
            {t('tenancy.cancel')}
          </Button>
          <Button
            form="tenant-form"
            type="submit"
            glyph="save"
            emphasis="solid"
            disabled={form.processing}
          >
            {form.processing
              ? drawer.creating
                ? t('tenancy.creating_tenant')
                : t('tenancy.saving')
              : drawer.creating
                ? t('tenancy.create_tenant')
                : t('tenancy.save_changes')}
          </Button>
        </>
      }
    >
      <form
        className="ui-form"
        id="tenant-form"
        action={drawer.action}
        method="post"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          form.submit('post', drawer.action)
        }}
      >
        <DrawerSection aria-labelledby="tenant-details">
          <DrawerSectionHeader glyph="tenant" titleId="tenant-details" title={t('tenancy.tenant_details')}
            description={drawer.creating?t('tenancy.your_platform_account_becomes_the_tenants'):undefined}/>
          <div className="ui-form-grid">
            <Field
              id="name"
              name="name"
              label={t('tenancy.tenant_name')}
              value={form.data.name}
              required
              maxLength={200}
              error={form.errors.name}
              onChange={(e) => nameChanged(e.target.value)}
            />
            <Field id="slug" name="slug" label={t('tenancy.tenant_identifier')}
              labelHelp={<HelpTip title={t('tenancy.tenant_identifier')} body={t('tenancy.a_short_permanent_code_used_in')} align="end"/>}
              value={form.data.slug} maxLength={63} pattern="[a-z0-9]+(-[a-z0-9]+)*" autoComplete="off" spellCheck={false}
              help={(drawer.creating?t('tenancy.filled_in_from_the_tenant_name'):'')+t('tenancy.lowercase_letters_numbers_and_hyphens')}
              error={form.errors.slug}
              onChange={e=>{const value=e.target.value;following.current=!value||value===slugify(form.data.name);form.setData('slug',value)}}/>
            {drawer.creating && (
              <Field id="host" name="host" label={t('tenancy.web_address')} value={form.data.host}
                required maxLength={253} autoComplete="off" spellCheck={false} inputMode="url"
                help={t('tenancy.web_address_help')} error={form.errors.host}
                onChange={(e) => form.setData('host', e.target.value)} />
            )}
          </div>
        </DrawerSection>
        {drawer.creating && drawer.owner_fields && (
          <DrawerSection aria-labelledby="tenant-owner">
            <DrawerSectionHeader glyph="tenant" titleId="tenant-owner" title={t('tenancy.tenant_owner')}
              description={t('tenancy.owner_invitation_optional')}/>
            <div className="ui-form-grid">
              <Field id="owner_name" name="owner_name" label={t('tenancy.name')} value={form.data.owner_name}
                maxLength={200} autoComplete="off" error={form.errors.owner_name}
                onChange={(e) => form.setData('owner_name', e.target.value)} />
              <Field id="owner_email" name="owner_email" label={t('tenancy.email')} type="email" value={form.data.owner_email}
                maxLength={254} autoComplete="off" error={form.errors.owner_email}
                onChange={(e) => form.setData('owner_email', e.target.value)} />
            </div>
          </DrawerSection>
        )}
        {drawer.creating && (
          <DrawerSection
            aria-labelledby="tenant-storage"
          >
            <DrawerSectionHeader glyph="database" titleId="tenant-storage" title={t('tenancy.where_the_tenants_data_lives')}
              description={t('tenancy.choose_shared_or_isolated_now_you')}/>
            <div
              className="ui-choice-cards"
              role="radiogroup"
              aria-labelledby="tenant-storage"
            >
              <label className="ui-choice-card" htmlFor="storage-shared">
                <ChoiceInput id="storage-shared"
                  type="radio"
                  name="storage"
                  value="shared"
                  checked={form.data.storage !== 'isolated'}
                  onChange={() => form.setData('storage', 'shared')}
                />
                <span className="ui-choice-card-head">
                  <Glyph name="database" />
                  <span className="ui-choice-card-title">{t('tenancy.shared_database')}</span>
                  <span className="ui-chip" data-tone="secondary">
                    {t('tenancy.recommended')}
                  </span>
                </span>
                <span className="ui-choice-card-body">
                  {t('tenancy.stored_with_other_tenants_and_kept')}
                </span>
              </label>
              {drawer.can_isolate && (
                <label className="ui-choice-card" htmlFor="storage-isolated">
                  <ChoiceInput id="storage-isolated"
                    type="radio"
                    name="storage"
                    value="isolated"
                    checked={form.data.storage === 'isolated'}
                    onChange={() => form.setData('storage', 'isolated')}
                  />
                  <span className="ui-choice-card-head">
                    <Glyph name="lock" />
                    <span className="ui-choice-card-title">
                      {t('tenancy.isolated_database')}
                    </span>
                  </span>
                  <span className="ui-choice-card-body">
                    {t('tenancy.a_new_database_is_created_for')}
                  </span>
                </label>
              )}
            </div>
            {form.errors.storage && (
              <InlineFeedback error>{form.errors.storage}</InlineFeedback>
            )}
            {form.data.storage === 'isolated' &&
              drawer.can_isolate &&
              (drawer.servers || []).length > 1 && (
                <Select
                  id="server"
                  name="server"
                  label={t('tenancy.server_for_the_isolated_database')}
                  value={form.data.server}
                  onChange={(e) => form.setData('server', e.target.value)}
                  options={[
                    { value: '', label: t('tenancy.tier_default_2') },
                    ...drawer.servers.map((s) => ({
                      value: s.key,
                      label: s.label,
                    })),
                  ]}
                  error={form.errors.server}
                  help={t('tenancy.used_only_for_an_isolated_database')}
                />
              )}
          </DrawerSection>
        )}
        <DrawerSection aria-labelledby="tenant-licence">
          <DrawerSectionHeader glyph="tier" titleId="tenant-licence" title={t('tenancy.tier_and_licence')}
            description={t('tenancy.dates_use_utc_the_end_date')} help={<HelpTip title={t('tenancy.tier_and_licence')} body={t('tenancy.tip_tier_licence')}/>}/>
          <div className="ui-form-grid">
            <Select
              id="tier_code"
              name="tier_code"
              label={t('tenancy.tier')}
              options={drawer.tier_options}
              value={form.data.tier_code}
              onChange={(e) => form.setData('tier_code', e.target.value)}
              error={form.errors.tier_code}
            />
            <Select
              id="license_status"
              name="license_status"
              label={t('tenancy.licence_status')}
              options={drawer.license_options}
              value={form.data.license_status}
              onChange={(e) => form.setData('license_status', e.target.value)}
              error={form.errors.license_status}
            />
            <DateTimeField
              id="license_starts_at"
              name="license_starts_at"
              label={t('tenancy.first_day_of_access')}
              optional={duration === 'none' || duration === 'keep'}
              required={duration !== 'none' && duration !== 'keep'}
              value={form.data.license_starts_at}
              onChange={(e) =>
                form.setData('license_starts_at', e.target.value)
              }
              error={form.errors.license_starts_at}
            />
            <Select id="license_duration" name="license_duration_unit" label={t('tenancy.licence_duration')}
              value={duration === 'months' ? form.data.license_duration_count : duration}
              options={[
                { value: 'none', label: t('tenancy.no_end_limit') },
                ...(drawer.form.license_ends_at && !days ? [{ value: 'keep', label: t('tenancy.keep_licence_end') }] : []),
                { value: 'days', label: t('tenancy.duration_custom') },
                { value: '1', label: t('tenancy.duration_month') },
                ...[3, 6, 12].map((count) => ({ value: String(count), label: t('tenancy.duration_months', { count }) })),
              ]}
              error={form.errors.license_duration_unit || (duration !== 'days' ? form.errors.license_duration_count : undefined)}
              onChange={(e) => {
                const value = e.target.value
                form.setData('license_duration_unit', ['none', 'keep', 'days'].includes(value) ? value : 'months')
                form.setData('license_duration_count', ['none', 'keep', 'days'].includes(value) ? '30' : value)
              }} />
            {duration === 'days' && <Field id="license_duration_days" name="license_duration_count" type="number" min={1} step={1}
              label={t('tenancy.duration_days')} value={form.data.license_duration_count} required error={form.errors.license_duration_count}
              onChange={(e) => form.setData('license_duration_count', e.target.value)} />}
            <DateTimeField
              id="license_ends_at"
              name="license_ends_at"
              label={t('tenancy.first_day_without_access')}
              optional
              readOnly
              value={end}
              help={t('tenancy.duration_end_help')}
              error={form.errors.license_ends_at}
            />
          </div>
        </DrawerSection>
      </form>
    </Drawer>
  )
}
