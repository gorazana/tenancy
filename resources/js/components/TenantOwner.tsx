import { t } from '@core/lib/i18n'
import { usePage } from '@inertiajs/react'
import { Field, HelpTip } from '@core/components'
import type { SharedProps } from '@core/types/page'
import type { TenantPage } from '../types/generated'
import { RecordForm } from './RecordForm'

/**
 * The tenant owner on the people tab (ADR-23 R43): invite the owner through
 * the identity provider, which sends its own invitation. No password is
 * chosen, shown or reset here; a lost password is reset from the sign-in page.
 */
export function OwnerSection({ page: p }: { page: TenantPage }) {
  const { errors } = usePage<SharedProps>().props
  return (
    <section className="ui-record-block" id="owner" aria-labelledby="tenant-owner-title">
      <div className="ui-data-title-line">
        <h3 className="ui-record-subheading" id="tenant-owner-title">
          {t('tenancy.tenant_owner')}
        </h3>
        <HelpTip title={t('tenancy.tenant_owner')} body={t('tenancy.the_first_tenant_account_with_full')} />
      </div>
      <p className="ui-help">{t('tenancy.tenant_owner_description')}</p>
      {!p.owner_ready ? (
        <p className="ui-help">{t('tenancy.finish_the_checklist_active_tenant_valid')}</p>
      ) : !p.owner_invitation_ready ? (
        <p className="ui-help" role="status">
          {t('tenancy.owner_invitation_unavailable')}
        </p>
      ) : (
        <RecordForm
          action={`${p.path}/owner/invitation`}
          label={t('tenancy.send_owner_invitation')}
          glyph="add"
          busyLabel={t('tenancy.sending_owner_invitation')}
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
          <p className="ui-help">{t('tenancy.owner_invitation_hint')}</p>
        </RecordForm>
      )}
    </section>
  )
}
