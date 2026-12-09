import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ConfirmProvider } from '@core/components'
import { fallback, syncI18n } from '@core/lib/messages'
import type { TenantPage } from '../types/generated'
import { LinkReveal, OwnerSection } from './TenantOwner'

vi.mock('@inertiajs/react', () => ({
  router: { post: vi.fn() },
  usePage: () => ({ props: { errors: {} } }),
}))

beforeEach(() => syncI18n({ ...fallback, messages: {
  'tenancy.send_owner_invitation': 'Send invitation',
  'tenancy.owner_invitation_unavailable': 'Owner invitations are unavailable.',
  'tenancy.copy_link': 'Copy link',
  'tenancy.link_copied': 'Link copied.',
  'tenancy.link_reveal_invitation': 'Invitation link for {email}',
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

describe('LinkReveal', () => {
  it('shows the link once with the person it is for and copies it', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    const url = 'https://org.example.test/invitation/one-time-secret'
    render(<LinkReveal reveal={{ name: 'Ada', email: 'ada@example.test', purpose: 'invitation', url, expires_at: '2026-12-15T09:00:00Z', mailed: false }} />)
    const region = screen.getByRole('region', { name: 'Invitation link for ada@example.test' })
    expect(region).toHaveFocus()
    expect(screen.getByText(url)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Copy link' }))
    expect(region).toHaveTextContent('It was not emailed: give it to the person yourself.')
    expect(region).toHaveAccessibleDescription(/shown only once/)
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Link copied.'))
    expect(writeText).toHaveBeenCalledWith(url)
  })
})

describe('OwnerSection pending links', () => {
  it('lists pending invitations by name, email and expiry, never their link', () => {
    const { container } = show(page({
      owner_invitation_ready: true,
      owners: { invitations: [
        { account: 42, name: 'Ada', email: 'ada@example.test', issued_at: '2026-12-08T09:00:00Z', expires_at: '2026-12-15T09:00:00Z', mailed: true },
        { account: 43, name: 'Grace', email: 'grace@example.test', issued_at: '2026-12-08T09:00:00Z', expires_at: '2026-12-15T09:00:00Z', mailed: false },
      ], resets: [] },
    }))
    expect(screen.getByText('Ada')).toBeInTheDocument()
    // Several owners may be pending; each row says whether it was emailed (ADR-23 R64.3 §3, §4).
    expect(screen.getByText('Ada').closest('li, [role="row"], .ui-identity')?.textContent ?? '').toContain('Emailed')
    expect(screen.getByText('Grace').closest('li, [role="row"], .ui-identity')?.textContent ?? '').toContain('Not emailed')
    expect(container.querySelector('form[action="/admin/tenants/7/owner/invitation/renew"] input[name="account"]')).toHaveValue('42')
    expect(container.querySelector('form[action="/admin/tenants/7/owner/invitation/withdraw"]')).not.toBeNull()
    expect(container.innerHTML).not.toMatch(/https?:\/\//)
  })
})
