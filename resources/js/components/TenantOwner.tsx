import { t } from '@core/lib/i18n'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { usePage } from '@inertiajs/react'
import { Button, Callout, Field, HelpTip, RecordList } from '@core/components'
import { formatDate } from '@core/lib/format'
import type { SharedProps } from '@core/types/page'
import type { LinkReveal as Reveal, PendingOwnerLink, TenantPage } from '../types/generated'
import { RecordForm } from './RecordForm'

/**
 * A one-time invitation or reset link just issued by this operator
 * (ADR-23 R62.1): shown once, with a copy button. The page never stores it;
 * the next visit no longer carries it.
 */
export function LinkReveal({ reveal }: { reveal: Reveal }) {
  const id = useId()
  const region = useRef<HTMLDivElement>(null)
  // The reveal follows a redirect that preserves scroll: bring it into view
  // and move focus to it so keyboard and screen-reader users find it.
  useEffect(() => {
    region.current?.focus({ preventScroll: true })
    region.current?.scrollIntoView?.({ block: 'nearest' })
  }, [reveal.url])
  const [copied, setCopied] = useState<'idle' | 'copied' | 'failed'>('idle')
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(reveal.url)
      setCopied('copied')
    } catch {
      setCopied('failed')
    }
  }
  const title = reveal.purpose === 'reset'
    ? t('tenancy.link_reveal_reset', { email: reveal.email })
    : t('tenancy.link_reveal_invitation', { email: reveal.email })
  const expires = reveal.expires_at ? formatDate(reveal.expires_at) : ''
  const help = `${t('tenancy.link_reveal_once', { date: expires })} ${reveal.mailed ? t('tenancy.link_reveal_emailed') : t('tenancy.link_reveal_not_emailed')}`
  // The kit's Callout renders the account and the help text; the live region
  // that announces a copy sits with the copy button (N25: no local callout text).
  return (
    <Callout tone="warning" icon="lock" role="region" ref={region} tabIndex={-1} className="ui-one-time"
      title={title} titleId={`${id}-title`} message={reveal.name ? `${reveal.name} · ${help}` : help}
      messageId={`${id}-help`} aria-labelledby={`${id}-title`} aria-describedby={`${id}-help`}>
      <div className="ui-one-time-value">
        <code className="ui-secret" data-one-time-secret="">{reveal.url}</code>
        <Button size="small" glyph={copied === 'copied' ? 'check' : undefined}
          label={copied === 'copied' ? t('tenancy.link_copied') : t('tenancy.copy_link')} onClick={copy} />
        <span className="ui-help" role="status">
          {copied === 'copied' ? t('tenancy.link_copied') : copied === 'failed' ? t('core.copy_failed') : ''}
        </span>
      </div>
    </Callout>
  )
}

/**
 * One pending owner link: who it is for, when it expires and whether it was
 * emailed (ADR-23 R64.3 §4), never the link.
 */
function PendingRow({ link, children }: { link: PendingOwnerLink; children: ReactNode }) {
  return (
    <>
      <span className="ui-identity">
        <span className="ui-identity-text">
          <span className="ui-identity-name">{link.name}</span>
          <span className="ui-identity-meta">
            {link.email} · {t('tenancy.expires_at', { date: formatDate(link.expires_at) })} ·{' '}
            {link.mailed ? t('tenancy.pending_link_emailed') : t('tenancy.pending_link_not_emailed')}
          </span>
        </span>
      </span>
      {children}
    </>
  )
}

/**
 * The tenant owner on the people tab (ADR-23 R43, R62.4): invite the owner,
 * see pending invitations (name, email, expiry), issue a new link or
 * withdraw one, and send an active owner a password reset link. A link is
 * shown once after it is issued; no password is chosen or shown here.
 */
export function OwnerSection({ page: p }: { page: TenantPage }) {
  const { errors } = usePage<SharedProps>().props
  const invitations = p.owners?.invitations ?? []
  const resets = p.owners?.resets ?? []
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
        <>
          {invitations.length > 0 && (
            <>
              <h4 className="ui-record-subheading">{t('tenancy.pending_owner_invitations')}</h4>
              <RecordList className="ui-people" rows={invitations} rowKey={(link) => link.account} renderRow={(link) => (
                <PendingRow link={link}>
                  <RecordForm action={`${p.path}/owner/invitation/renew`} label={t('tenancy.new_link')}
                    ariaLabel={`${t('tenancy.new_link')}: ${link.email}`} glyph="sync" emphasis="normal">
                    <input type="hidden" name="account" value={String(link.account)} />
                  </RecordForm>
                  <RecordForm action={`${p.path}/owner/invitation/withdraw`} label={t('tenancy.withdraw_invitation')}
                    ariaLabel={`${t('tenancy.withdraw_invitation')}: ${link.email}`} glyph="delete" emphasis="normal"
                    confirm={{ message: t('tenancy.withdraw_invitation_confirm', { email: link.email }), confirmLabel: t('tenancy.withdraw_invitation'), intent: 'danger' }}>
                    <input type="hidden" name="account" value={String(link.account)} />
                  </RecordForm>
                </PendingRow>
              )} />
            </>
          )}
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
                maxLength={200}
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
                maxLength={254}
                autoComplete="off"
                error={errors?.owner_email}
              />
            </div>
            <p className="ui-help">{t('tenancy.owner_invitation_hint')}</p>
          </RecordForm>
          {resets.length > 0 && (
            <>
              <h4 className="ui-record-subheading">{t('tenancy.pending_owner_resets')}</h4>
              <RecordList className="ui-people" rows={resets} rowKey={(link) => link.account} renderRow={(link) => (
                <PendingRow link={link}>
                  <RecordForm action={`${p.path}/owner/reset/cancel`} label={t('tenancy.cancel_reset_link')}
                    ariaLabel={`${t('tenancy.cancel_reset_link')}: ${link.email}`} glyph="close" emphasis="normal">
                    <input type="hidden" name="account" value={String(link.account)} />
                  </RecordForm>
                </PendingRow>
              )} />
            </>
          )}
          <RecordForm
            action={`${p.path}/owner/reset`}
            label={t('tenancy.send_reset_link')}
            busyLabel={t('tenancy.sending_reset_link')}
            emphasis="normal"
            noValidate
          >
            <Field
              id="reset_email"
              name="reset_email"
              label={t('tenancy.reset_owner_email')}
              type="email"
              required
              maxLength={254}
              autoComplete="off"
              help={t('tenancy.send_reset_link_hint')}
              error={errors?.reset_email}
            />
          </RecordForm>
        </>
      )}
    </section>
  )
}
