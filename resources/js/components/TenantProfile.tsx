import { Panel, EmptyState } from '@core/components'
import { t } from '@core/lib/i18n'
import { DescriptionList, Field, Glyph, Textarea } from '@core/components'
import type { TenantPage } from '../types/generated'
import { usePageForm } from '@core/lib'
import { Button } from '@core/components'
import { TenantLogo } from './TenantLogo'
type ProfilePage = Pick<
  TenantPage,
  | 'name'
  | 'path'
  | 'logo_url'
  | 'editable'
  | 'profile'
  | 'profile_form'
  | 'profile_empty'
  | 'address_lines'
>
export function TenantProfile({ page: p }: { page: ProfilePage }) {
  const form = usePageForm({ ...p.profile_form })
  const { errors } = form
  const f = form.data
  return (
    <Panel className="ui-record-section"
      aria-labelledby="tenant-profile-title"
    >
      <header className="ui-panel-header">
        <div>
          <h2 id="tenant-profile-title">
            <Glyph name="profile" />
            {t('tenancy.profile')}
          </h2>
          <p>
            {t('tenancy.optional_details_about_the_tenant_add')}
          </p>
        </div>
      </header>
      <TenantLogo
        key={p.path}
        name={p.name}
        path={p.path}
        logoURL={p.logo_url}
        editable={p.editable}
      />
      <div className="ui-record-block">
        <h3 className="ui-record-subheading">{t('tenancy.contact_and_address')}</h3>
        {p.editable ? (
          <form
            className="ui-form"
            method="post"
            action={`${p.path}/profile`}
            noValidate
            onSubmit={(e) => {
              e.preventDefault()
              form.submit('post', `${p.path}/profile`)
            }}
          >
            <div className="ui-form-grid">
              <Field
                id="contact"
                name="contact"
                label={t('tenancy.head_of_tenant')}
                optional
                value={f.contact}
                onChange={(e) => form.setData('contact', e.target.value)}
                maxLength={120}
                autoComplete="off"
                error={errors?.contact}
              />
              <Field
                id="motto"
                name="motto"
                label={t('tenancy.motto')}
                optional
                value={f.motto}
                onChange={(e) => form.setData('motto', e.target.value)}
                maxLength={200}
                error={errors?.motto}
              />
              <Field
                id="phone"
                name="phone"
                label={t('tenancy.phone')}
                type="tel"
                optional
                value={f.phone}
                onChange={(e) => form.setData('phone', e.target.value)}
                maxLength={40}
                autoComplete="off"
                error={errors?.phone}
              />
              <Field
                id="profile_email"
                name="email"
                label={t('tenancy.tenant_email')}
                type="email"
                optional
                value={f.email}
                onChange={(e) => form.setData('email', e.target.value)}
                maxLength={254}
                autoComplete="off"
                placeholder={t('tenancy.office_tenant_example')}
                error={errors?.email}
              />
              <Field
                id="website"
                name="website"
                label={t('tenancy.website')}
                type="url"
                optional
                value={f.website}
                onChange={(e) => form.setData('website', e.target.value)}
                maxLength={255}
                placeholder="https://portal.example"
                error={errors?.website}
              />
            </div>
            <Textarea
              id="address"
              name="address"
              label={t('tenancy.street_address')}
              optional
              rows={2}
              value={f.address}
              onChange={(e) => form.setData('address', e.target.value)}
              maxLength={500}
              error={errors?.address}
            />
            <div className="ui-form-grid">
              {(
                [
                  { key: 'city', label: t('tenancy.city'), max: 120 },
                  { key: 'region', label: t('tenancy.state_or_region'), max: 120 },
                  { key: 'postal_code', label: t('tenancy.postal_code'), max: 32 },
                  { key: 'country', label: t('tenancy.country'), max: 120 },
                ] as const
              ).map((item) => (
                <Field
                  key={item.key}
                  id={item.key}
                  name={item.key}
                  label={item.label}
                  optional
                  value={f[item.key]}
                  onChange={(e) => form.setData(item.key, e.target.value)}
                  maxLength={item.max}
                  error={errors?.[item.key]}
                />
              ))}
            </div>
            <div className="ui-form-actions">
              <Button
                type="submit"
                emphasis="solid"
                glyph="save"
                disabled={form.processing}
              >
                {form.processing ? t('tenancy.saving') : t('tenancy.save_profile')}
              </Button>
            </div>
          </form>
        ) : p.profile_empty ? (
          <EmptyState compact title={t('tenancy.no_profile_details_yet')} />
        ) : (
          <DescriptionList
            items={[
              ...(p.profile.contact
                ? [{ term: t('tenancy.head_of_tenant'), value: p.profile.contact }]
                : []),
              ...(p.profile.phone
                ? [{ term: t('tenancy.phone'), value: p.profile.phone }]
                : []),
              ...(p.profile.email
                ? [{ term: t('tenancy.email'), value: p.profile.email }]
                : []),
              ...(p.profile.website
                ? [{ term: t('tenancy.website'), value: p.profile.website }]
                : []),
              ...((p.address_lines || []).length
                ? [{ term: t('tenancy.address'), value: p.address_lines.join(', ') }]
                : []),
            ]}
          />
        )}
      </div>
    </Panel>
  )
}
