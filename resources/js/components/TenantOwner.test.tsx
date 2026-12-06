import { render, screen } from '@testing-library/react'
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
  'tenancy.owner_invitation_unavailable': 'Owner invitations are unavailable.',
} }))
afterEach(() => syncI18n(undefined))

const page = (changes: Partial<TenantPage> = {}) => ({ path: '/admin/tenants/7', owner_ready: true, owner_name: '', owner_email: '', owner_invitation_ready: false, ...changes }) as TenantPage
const show = (p: TenantPage) => render(<ConfirmProvider><OwnerSection page={p} /></ConfirmProvider>)

describe('OwnerSection invitation', () => {
  it('invites the owner without any password field', () => {
    const { container } = show(page({ owner_invitation_ready: true }))
    expect(screen.getByRole('button', { name: 'Send invitation' }).closest('form')).toHaveAttribute('action', '/admin/tenants/7/owner/invitation')
    expect(container.querySelector('input[type="password"]')).toBeNull()
  })

  it('explains that invitations are unavailable and offers no form', () => {
    show(page())
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.getByRole('status')).toHaveTextContent('Owner invitations are unavailable.')
  })

  it('does not offer onboarding while the tenant cannot be entered', () => {
    show(page({ owner_invitation_ready: true, owner_ready: false }))
    expect(screen.queryByRole('button')).toBeNull()
  })
})
