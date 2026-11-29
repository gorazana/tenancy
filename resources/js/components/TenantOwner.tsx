import { t } from '@core/lib/i18n'
import { usePage } from '@inertiajs/react'
import { Badge, DescriptionList, Field, HelpTip, OneTimeSecret, Status } from '@core/components'
import type { SharedProps } from '@core/types/page'
import type { TenantPage } from '../types/generated'
import { RecordForm } from './RecordForm'

/**
 * The tenant owner on the people tab (PWD-01): create the owner with a
 * generated temporary password, or review the owner and reset a lost
 * password. A generated password is shown once, above the section body.
 */
export function OwnerSection({ page: p }: { page: TenantPage }) {
  const { errors } = usePage<SharedProps>().props
  const owner = p.owner
  const reveal = p.one_time_reveal
  const invite = !!p.owner_invitation_ready
  // The owner account's own status (an admin may deactivate it).
  const ownerStatus = owner?.status === 'inactive' || owner?.status === 'invited' ? owner.status : 'active'
  const ownerStatusLabel = {
    active: t('tenancy.owner_active'),
    inactive: t('tenancy.owner_inactive'),
    invited: t('tenancy.owner_invited'),
  }[ownerStatus]
  return (
    <section className="ui-record-block" id="owner" aria-labelledby="tenant-owner-title">
      <div className="ui-data-title-line">
        <h3 className="ui-record-subheading" id="tenant-owner-title">
          {t('tenancy.tenant_owner')}
        </h3>
        <HelpTip title={t('tenancy.tenant_owner')} body={t(invite ? 'tenancy.the_first_tenant_account_with_full' : 'tenancy.owner_email_setup_hint')} />
      </div>
      <p className="ui-help">{t('tenancy.tenant_owner_description')}</p>
      {reveal && <OneTimeSecret value={reveal.value} name={reveal.name} email={reveal.email} />}
      {!p.owner_ready ? (
        <p className="ui-help">{t('tenancy.finish_the_checklist_active_tenant_valid')}</p>
      ) : p.owner_unavailable ? (
        <p className="ui-help" role="status">
          {t('tenancy.the_tenant_is_temporarily_unavailable_try')}
        </p>
      ) : owner ? (
        <>
          <DescriptionList
            items={[
              { term: t('tenancy.name'), value: owner.name },
              { term: t('tenancy.email'), value: owner.email },
              {
                term: t('tenancy.status'),
                value: (
                  <>
                    <Status status={ownerStatus} label={ownerStatusLabel} />
                    {owner.password_change_required && (
                      <> <Badge label={t('tenancy.must_change_password')} tone="warning" /></>
                    )}
                  </>
                ),
              },
            ]}
          />
          {owner.status === 'invited' && invite && <RecordForm
            action={`${p.path}/owner/invitation`}
            label={t('tenancy.resend_owner_invitation')}
            busyLabel={t('tenancy.sending_owner_invitation')}
            emphasis="normal"
          />}
          <RecordForm
            action={`${p.path}/owner/password`}
            label={t('tenancy.reset_password')}
            busyLabel={t('tenancy.resetting_password')}
            glyph="key"
            emphasis="normal"
            confirm={{
              title: t('tenancy.reset_password'),
              message: t('tenancy.confirm_reset_owner_password', { name: owner.name }),
              confirmLabel: t('tenancy.reset_password'),
              intent: 'warning',
            }}
          />
        </>
      ) : (
        <RecordForm
          data-ui-guide="tenancy.owner.save"
          action={invite ? `${p.path}/owner/invitation` : `${p.path}/owner`}
          label={t(invite ? 'tenancy.send_owner_invitation' : 'tenancy.create_owner')}
          glyph="add"
          busyLabel={t(invite ? 'tenancy.sending_owner_invitation' : 'tenancy.creating_owner')}
          noValidate
        >
          <div className="ui-form-grid">
            <Field
              id="owner_name"
              name="owner_name"
              label={t('tenancy.name')}
              defaultValue={p.owner_name}
              required
              maxLength={100}
              autoComplete="off"
              error={errors?.owner_name}
            />
            <Field
              id="owner_email"
              name="owner_email"
              label={t('tenancy.email')}
              type="email"
              defaultValue={p.owner_email}
              required
              maxLength={255}
              autoComplete="off"
              error={errors?.owner_email}
            />
          </div>
          <p className="ui-help">{t(invite ? 'tenancy.owner_invitation_hint' : 'tenancy.a_temporary_password_is_generated')}</p>
        </RecordForm>
      )}
    </section>
  )
}
