import React from 'react'
import { describe, it, expect, vi } from 'vitest'
import {
  render,
  screen,
  fireEvent,
  within,
  waitFor,
  cleanup,
} from '@testing-library/react'
import axe from 'axe-core'
import { ConfirmProvider } from '@core/components'
import { router } from '@inertiajs/react'
import Tenant from './Tenant'
import type { TenantPage, TenantDatabase } from '../../types/generated'
vi.mock('@inertiajs/react', () => ({
  Link: ({
    children,
    href,
    preserveState: state,
    preserveScroll: scroll,
    ...rest
  }: {
    children: React.ReactNode
    href: string
    preserveState?: boolean
    preserveScroll?: boolean
  }) => (
    <a
      href={href}
      data-preserve-state={state}
      data-preserve-scroll={scroll}
      {...rest}
    >
      {children}
    </a>
  ),
  router: { post: vi.fn(), visit: vi.fn() },
  useForm: (initial: unknown) => ({
    data: initial,
    setData: vi.fn(),
    processing: false,
    errors: {},
    clearErrors: vi.fn(),
    reset: vi.fn(),
    submit: vi.fn(),
  }),
  usePage: () => ({ props: { errors: {}, csrf_token: 'synthetic-csrf' } }),
}))
const profile = {
  contact: 'Director',
  motto: 'Learning together',
  phone: '',
  email: '',
  website: '',
  address: '',
  city: '',
  region: '',
  postal_code: '',
  country: '',
}
const database: TenantDatabase = {
  id: 'db-fixture-id',
  server: 'Europe',
  created: '2026-11-09',
  servers: [
    { key: 'main', label: 'Main' },
    { key: 'eu', label: 'Europe' },
  ],
  default_server: { key: 'main', label: 'Main' },
  pending: false,
  cleanup: false,
  transfer_target: '',
  transfer_target_label: '',
  destination: 'shared',
  can_run_transfer: true,
  can_isolate: true,
  schema_known: true,
  schema_pending: 0,
}
const props: TenantPage = {
  platform_site: false,
  path: '/admin/tenants/1',
  tab: 'overview',
  tabs: [
    'overview',
    'profile',
    'domains',
    'people',
    'database',
    'lifecycle',
  ].map((key) => ({
    key,
    label: key,
    glyph: 'tenant',
    href: `/admin/tenants/1?tab=${key}`,
    current: key === 'overview',
  })),
  name: 'North Tenant',
  slug: 'north',
  status: 'active',
  license_status: 'active',
  license_starts_at: '',
  license_ends_at: '',
  tier_name: 'Standard',
  logo_url: '',
  site_url: 'https://north.example.test',
  isolated: true,
  busy: false,
 restoring:false,
  archived: false,
  editable: true,
  live: true,
  can: {
    update: true,
    archive: true,
    add_domain: true,
    remove_domain: true,
    manage_owners: true,
    migrate: true,
    transfer: true,
  },
  domains: [{ host: 'north.example.test', primary: true }],
  operators: [{ name: 'Operator', email: 'operator@example.test' }],
  profile,
  profile_form: profile,
  address_lines: [],
  profile_empty: false,
  status_options: [
    { value: 'active', label: 'Active', selected: true },
    { value: 'suspended', label: 'Suspended', selected: false },
  ],
  old_host: '',
  owner_name: '',
  owner_email: '',
  owner_ready: true,
  owner_invitation_ready: true,
  checks: [
    {
      label: 'Organisation is active',
      done: true,
      hint: 'Activate',
      href: '/admin/tenants/1',
    },
  ],
  checks_done: 1,
  checks_total: 1,
}
function show(extra: Partial<TenantPage> = {}) {
  return render(
    <ConfirmProvider>
      <main>
        <Tenant {...props} {...extra} />
      </main>
    </ConfirmProvider>,
  )
}
describe('Tenant record', () => {
  it('shows six server-selected tab links, hero and real checklist without database IDs', () => {
    show()
    expect(
      screen.getByRole('heading', { name: 'North Tenant' }),
    ).toBeInTheDocument()
    expect(
      within(
        screen.getByRole('navigation', { name: 'Organisation sections' }),
      ).getAllByRole('link'),
    ).toHaveLength(6)
    expect(screen.getByRole('link', { name: 'database' })).toHaveAttribute(
      'data-preserve-state',
      'true',
    )
    expect(screen.queryByText('db-fixture-id')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Move to')).not.toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toHaveAttribute(
      'aria-valuenow',
      '1',
    )
  })
  it('uses one destination select and both acknowledgement and dialog before moving', async () => {
    vi.mocked(router.post).mockClear()
    show({ tab: 'database', database })
    expect(screen.getAllByRole('combobox')).toHaveLength(1)
    expect(screen.getByText('db-fixture-id')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Apply updates' }),
    ).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Move Organisation' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: 'Move Organisation' }))
    const dialog = await screen.findByRole('dialog')
    expect(router.post).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Move Organisation' }))
    await waitFor(() =>
      expect(router.post).toHaveBeenCalledWith(
        '/admin/tenants/1/transfer',
        { destination: 'shared', confirm: '1' },
        expect.any(Object),
      ),
    )
  })
  it('preserves recorded recovery target and pauses ordinary changes while busy', () => {
    show({
      tab: 'database',
      busy: true,
      editable: false,
      database: {
        ...database,
        pending: true,
        transfer_target: 'tdb_recorded',
        transfer_target_label: 'recorded isolated database',
      },
    })
    expect(
      screen.getByRole('button', { name: 'Resume the move' }),
    ).toBeInTheDocument()
    expect(screen.queryByLabelText('Move to')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: 'Edit Organisation' }),
    ).not.toBeInTheDocument()
    expect(document.querySelector('input[name="connection"]')).toHaveValue(
      'tdb_recorded',
    )
  })
  it('offers restore only when archived and grants allow it', () => {
    show({ tab: 'lifecycle', archived: true, editable: false })
    expect(
      screen.getByRole('button', { name: 'Restore Organisation' }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Archive Organisation' }),
    ).not.toBeInTheDocument()
  })
  it('invites the owner from name and email only; no password is chosen or shown', () => {
    vi.mocked(router.post).mockClear()
    show({ tab: 'people' })
    const section = screen.getByRole('region', { name: /^Organisation owner/ })
    expect(within(section).queryByLabelText(/password/i)).not.toBeInTheDocument()
    fireEvent.change(within(section).getByLabelText('Name'), {
      target: { value: 'Owner' },
    })
    fireEvent.change(within(section).getByLabelText('Email'), {
      target: { value: 'owner@example.test' },
    })
    fireEvent.click(within(section).getByRole('button', { name: 'Send invitation' }))
    expect(router.post).toHaveBeenCalledWith(
      '/admin/tenants/1/owner/invitation',
      { owner_name: 'Owner', owner_email: 'owner@example.test' },
      expect.any(Object),
    )
  })
  // ADR-23 R62.4: pending owner invitations are listed without any link,
  // with New link and Withdraw; a reset link goes to an active owner.
  it('lists pending owner invitations and offers new links, withdrawal and reset links', () => {
    vi.mocked(router.post).mockClear()
    show({
      tab: 'people',
      owners: {
        invitations: [{ account: 42, name: 'Ada Owner', email: 'ada@example.test', issued_at: '2026-12-08T09:00:00Z', expires_at: '2026-12-15T09:00:00Z', mailed: true }],
        resets: [{ account: 43, name: 'Bo Owner', email: 'bo@example.test', issued_at: '2026-12-08T09:00:00Z', expires_at: '2026-12-09T09:00:00Z', mailed: false }],
      },
    })
    const section = screen.getByRole('region', { name: /^Organisation owner/ })
    expect(within(section).getByText('Ada Owner')).toBeInTheDocument()
    expect(section.innerHTML).not.toMatch(/https?:\/\//)
    fireEvent.click(within(section).getByRole('button', { name: 'New link: ada@example.test' }))
    expect(router.post).toHaveBeenCalledWith('/admin/tenants/1/owner/invitation/renew', { account: '42' }, expect.any(Object))
    fireEvent.click(within(section).getByRole('button', { name: /^Cancel reset link: bo@example.test/ }))
    expect(router.post).toHaveBeenCalledWith('/admin/tenants/1/owner/reset/cancel', { account: '43' }, expect.any(Object))
    fireEvent.change(within(section).getByLabelText(/^Email of the owner/), { target: { value: 'ada@example.test' } })
    fireEvent.click(within(section).getByRole('button', { name: 'Send reset link' }))
    expect(router.post).toHaveBeenCalledWith('/admin/tenants/1/owner/reset', { reset_email: 'ada@example.test' }, expect.any(Object))
  })
  it('shows a link just issued once, on any tab, with a copy button', () => {
    show({
      tab: 'overview',
      link_reveal: { name: 'Ada Owner', email: 'ada@example.test', purpose: 'invitation', url: 'https://north.example.test/invitation/one-time-secret', expires_at: '2026-12-15T09:00:00Z', mailed: false },
    })
    const reveal = screen.getByRole('region', { name: /ada@example.test/ })
    expect(within(reveal).getByText('https://north.example.test/invitation/one-time-secret')).toBeInTheDocument()
    expect(within(reveal).getByRole('button', { name: /Copy link/ })).toBeInTheDocument()
    cleanup()
    show({ tab: 'overview' })
    expect(screen.queryByText(/one-time-secret/)).not.toBeInTheDocument()
  })
  it('marks the primary domain and offers to make another one primary', async () => {
    vi.mocked(router.post).mockClear()
    const { container } = show({
      tab: 'domains',
      domains: [
        { host: 'north.example.test', primary: false },
        { host: 'www.north.example.test', primary: true },
      ],
    })
    const [other, primary] = screen.getAllByRole('listitem') as [
      HTMLElement,
      HTMLElement,
    ]
    expect(within(primary).getByText('Primary')).toBeInTheDocument()
    expect(within(other).queryByText('Primary')).not.toBeInTheDocument()
    // Only the other domain can be made primary; the primary cannot be
    // removed while another domain remains.
    expect(
      screen.getAllByRole('button', { name: /^Make primary:/ }),
    ).toHaveLength(1)
    expect(
      within(primary).queryByRole('button', { name: 'Remove' }),
    ).not.toBeInTheDocument()
    expect(
      within(other).getByRole('button', { name: 'Remove' }),
    ).toBeInTheDocument()
    expect((await axe.run(container)).violations).toEqual([])
    fireEvent.click(
      screen.getByRole('button', {
        name: 'Make primary: north.example.test',
      }),
    )
    await waitFor(() =>
      expect(router.post).toHaveBeenCalledWith(
        '/admin/tenants/1/domains/primary',
        { host: 'north.example.test' },
        expect.any(Object),
      ),
    )
  })
  it('lets the last domain be removed even though it is primary', () => {
    show({
      tab: 'domains',
      domains: [{ host: 'north.example.test', primary: true }],
    })
    expect(screen.getByRole('button', { name: 'Remove' })).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /^Make primary:/ }),
    ).not.toBeInTheDocument()
  })
  it.each([
    'overview',
    'profile',
    'domains',
    'people',
    'database',
    'lifecycle',
  ])('has no automated accessibility violations on the %s tab', async (tab) => {
    const { container } = show({
      tab,
      database: tab === 'database' ? database : undefined,
    })
    expect((await axe.run(container)).violations).toEqual([])
    cleanup()
  })
})

it('hides every ordinary write form during a transfer, even with grants', () => {
  for (const tab of ['overview', 'profile', 'domains', 'people', 'lifecycle']) {
    const { container } = show({ tab, busy: true, editable: false })
    for (const suffix of [
      '/archive',
      '/status',
      '/owner/invitation',
      '/domains',
      '/profile',
      '/logo',
    ]) {
      expect(
        container.querySelector(`form[action="/admin/tenants/1${suffix}"]`),
      ).toBeNull()
    }
    cleanup()
  }
})

it('keeps the domain and owner native form endpoints and inputs', () => {
  const domains = show({ tab: 'domains' })
  const domain = domains.container.querySelector('form[action="/admin/tenants/1/domains"]')
  expect(domain).toBeInstanceOf(HTMLFormElement)
  expect(domain?.getAttribute('action')).toBe('/admin/tenants/1/domains')
  expect(domain?.querySelector('input[name="host"]')).not.toBeNull()
  cleanup()
  const people = show({ tab: 'people' })
  const owner = people.container.querySelector('form[action="/admin/tenants/1/owner/invitation"]')
  expect(owner).toBeInstanceOf(HTMLFormElement)
  expect(owner?.getAttribute('action')).toBe('/admin/tenants/1/owner/invitation')
  expect(owner?.querySelector('input[name="owner_name"]')).not.toBeNull()
})
