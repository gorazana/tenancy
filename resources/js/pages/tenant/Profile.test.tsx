import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { ConfirmProvider } from '@core/components'
import type { SelfProfilePage } from '../../types/generated'
import Profile from './Profile'

const submit = vi.fn()
vi.mock('@inertiajs/react', () => ({
  router: { post: vi.fn() },
  usePage: () => ({ props: { errors: {} } }),
  useForm: (data: unknown) => ({ data, setData: vi.fn(), submit, processing: false, errors: {}, clearErrors: vi.fn(), reset: vi.fn() }),
}))

const fields = { contact: '', motto: '', phone: '', email: '', website: '', address: '', city: '', region: '', postal_code: '', country: '' }
const page: SelfProfilePage = { name: 'Northwind Example', path: '/settings', logo_url: '', editable: true, profile: fields, profile_form: fields, profile_empty: true, address_lines: [] }

describe('Tenant profile settings', () => {
  it('uses the current tenant name and submits optional details without any tenant selector', () => {
    const { container } = render(<ConfirmProvider><Profile {...page} /></ConfirmProvider>)
    const heading = screen.getByRole('heading', { level: 1, name: 'Northwind Example' })
    expect(container.querySelectorAll('[data-ui-guide="tenancy.branding.review"]')).toHaveLength(1)
    expect(container.querySelector('[data-ui-guide="tenancy.branding.review"]')).toContainElement(heading)
    const form = container.querySelector<HTMLFormElement>('form[action="/settings/profile"]')!
    expect(form).not.toBeNull()
    expect(form.querySelector('[required]')).toBeNull()
    expect(form.querySelector('[name="tenant_id"], [name="tenant"], [name="connection"]')).toBeNull()
    fireEvent.submit(form)
    expect(submit).toHaveBeenCalledWith('post', '/settings/profile', expect.any(Object))
  })

  it('keeps the profile read-only without the update grant', () => {
    const { container } = render(<ConfirmProvider><Profile {...page} editable={false} /></ConfirmProvider>)
    expect(container.querySelector('[data-ui-guide="tenancy.branding.review"]')).toContainElement(screen.getByRole('heading', { level: 1, name: 'Northwind Example' }))
    expect(container.querySelector('.ui-ws-page form')).toBeNull()
    expect(container.querySelector('.ui-ws-page input, .ui-ws-page textarea')).toBeNull()
  })
})
