import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ConfirmProvider } from '@core/components'
import { fallback, syncI18n } from '@core/lib/messages'
import type { TenantPage } from '../types/generated'
import { OwnerSection } from './TenantOwner'

vi.mock('@inertiajs/react', () => ({
  router: { post: vi.fn() },
  usePage: () => ({ props: { errors: {} } }),
}))

beforeEach(() => syncI18n({ ...fallback, messages: {
  'tenancy.send_owner_invitation': 'Send invitation',
  'tenancy.resend_owner_invitation': 'Resend invitation',
  'tenancy.owner_email_setup_hint': 'Configure an email provider in Notifications to send invitations.',
} }))
afterEach(() => syncI18n(undefined))

const page = (changes: Partial<TenantPage> = {}) => ({ path: '/admin/tenants/7', owner_ready: true, owner_name: '', owner_email: '', owner_invitation_ready: false, ...changes }) as TenantPage
const show = (p: TenantPage) => render(<ConfirmProvider><OwnerSection page={p} /></ConfirmProvider>)

describe('OwnerSection invitation options', () => {
  it('offers an invitation only when server data confirms real delivery', () => {
    const { container } = show(page({ owner_invitation_ready: true }))
    expect(screen.getByRole('button', { name: 'Send invitation' }).closest('form')).toHaveAttribute('action', '/admin/tenants/7/owner/invitation')
    expect(container.querySelector('input[type="password"]')).toBeNull()
  })

  it('keeps temporary-password provisioning and explains mail setup when unavailable', () => {
    const { container } = show(page())
    expect(screen.queryByRole('button', { name: 'Send invitation' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Create owner' }).closest('form')).toHaveAttribute('action', '/admin/tenants/7/owner')
    fireEvent.click(container.querySelector('.ui-helptip > summary')!)
    expect(screen.getByRole('note')).toHaveTextContent('Configure an email provider in Notifications')
  })

  it('allows an outstanding invitation to be resent', () => {
    show(page({ owner_invitation_ready: true, owner: { name: 'Ada', email: 'ada@example.test', status: 'invited', password_change_required: false } }))
    expect(screen.getByRole('button', { name: 'Resend invitation' }).closest('form')).toHaveAttribute('action', '/admin/tenants/7/owner/invitation')
  })

  it('never invites an already active owner', () => {
    show(page({ owner_invitation_ready: true, owner: { name: 'Ada', email: 'ada@example.test', status: 'active', password_change_required: false } }))
    expect(screen.queryByRole('button', { name: /invitation/i })).toBeNull()
  })

  it('does not offer onboarding while the tenant cannot be entered', () => {
    show(page({ owner_invitation_ready: true, owner_ready: false }))
    expect(screen.queryByRole('button')).toBeNull()
  })
})
