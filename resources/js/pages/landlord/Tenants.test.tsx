import React, { useState } from 'react'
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
import { syncI18n } from '@core/lib/i18n'
import Tenants from './Tenants'
import type { TenantsPage } from '../../types/generated'
const submitted = vi.hoisted(() => vi.fn())
vi.mock('@inertiajs/react', () => ({
  Link: ({ children, href, ...rest }: { children: React.ReactNode; href: string } & Record<string, unknown>) => (
    <a href={href} {...Object.fromEntries(Object.entries(rest).filter(([key]) => !key.startsWith('preserve')))}>{children}</a>
  ),
  router: { post: vi.fn(), visit: vi.fn(), get: vi.fn() },
  usePage: () => ({ props: { old: {}, errors: {} }, version: 'tenants-v1' }),
  useForm: (initial: Record<string, string>) => {
    const [data, set] = useState(initial)
    return {
      data,
      setData: (key: string | Record<string, string>, value?: string) =>
        set((current) =>
          typeof key === 'string' ? { ...current, [key]: value || '' } : key,
        ),
      errors: {},
      processing: false,
      submit: (method: string, url: string) => submitted(method, url, data),
    }
  },
}))
const props: TenantsPage = {
  rows: [
    {
      id: 1,
      name: 'North & South',
      slug: 'north-south',
      status: 'active',
      license_status: 'trial',
      license_ends_at: '2027-01-01',
      tier_name: 'Standard',
      isolated: true,
      platform_site: false,
      view_url: '/admin/tenants/1',
      menu: [
        { label: 'View', href: '/admin/tenants/1' },
        {
          label: 'Archive',
          action: '/admin/tenants/1/archive',
          separator: true,
          intent: 'danger',
          confirm:
            'Archive North & South? Access is disabled and its data is retained.',
          confirmLabel: 'Archive Organisation',
          fields: { confirm: '1' },
        },
      ],
    },
  ],
  query: '',
  per_page: 25,
  filtered: false,
  can_create: true,
  can_view_tiers: true,
  list_url: '/admin/tenants',
  create_url: '/admin/tenants/create',
  filter_menu: {
    label: 'Filters',
    glyph: 'filter',
    form: 'tenants-query',
    count: 0,
    clear: '/admin/tenants',
    groups: [],
  },
  filter_chips: [],
  columns: [
    { key: 'status', label: 'Status' },
    { key: 'database', label: 'Database' },
  ],
  pagination: {
    from: 1,
    to: 1,
    count: 1,
    total: 1,
    current: 1,
    noun: 'tenants',
    hasPrevious: false,
    hasNext: false,
    pages: [],
    sizes: [],
    path: '/admin/tenants',
    perPage: 25,
    hidden: {},
  },
}
const drawer: NonNullable<TenantsPage['drawer']> = {
  creating: true,
  action: '/admin/tenants',
  close_url: '/admin/tenants?q=old',
  form: {
    name: '',
    slug: '',
    host: '',
    tier_code: '',
    license_status: 'active',
    license_starts_at: '',
    license_ends_at: '',
    storage: 'shared',
    server: '',
    owner_name: '',
    owner_email: '',
  },
  can_isolate: true,
  servers: [
    { key: 'main', label: 'Main' },
    { key: 'eu', label: 'Europe' },
  ],
  tier_options: [{ value: '', label: 'No tier', selected: true }],
  license_options: [{ value: 'active', label: 'Active', selected: true }],
  owner_fields: true,
}
function show(extra: Partial<TenantsPage> = {}) {
  return render(
    <ConfirmProvider>
      <main>
        <Tenants {...props} {...extra} />
      </main>
    </ConfirmProvider>,
  )
}

// Inline style markup is forbidden; the shared DataTable shell's CSSOM-set
// --ui-table-* geometry properties are the approved exception.
function inlineStyled(root: ParentNode): string[] {
  return Array.from(root.querySelectorAll<HTMLElement>('[style]'))
    .filter((el) => !(el.classList.contains('ui-table-shell') && Array.from(el.style).every((name) => name.startsWith('--ui-table-'))))
    .map((el) => el.outerHTML.slice(0, 120))
}

describe('Tenants directory', () => {
  it('uses the configured everyday name without changing the record name', () => {
    syncI18n(undefined, { name: 'Campus', tenantLabel: 'School', tenantLabelPlural: 'Schools' })
    try {
      show({ drawer })
      expect(screen.getByRole('heading', { level: 1, name: 'Schools' })).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'Add School' })).toBeInTheDocument()
      expect(screen.getByLabelText('School name')).toBeInTheDocument()
      expect(screen.getByLabelText('School identifier')).toBeInTheDocument()
      expect(screen.getByText('North & South')).toBeInTheDocument()
      expect(screen.queryByLabelText('Tenant name')).toBeNull()
    } finally {
      syncI18n(undefined)
    }
  })
  it('calculates licence dates from presets and keeps existing end-only windows', () => {
    const bounded = { ...drawer, creating: false, form: { ...drawer.form, license_starts_at: '2028-01-31', license_ends_at: '2028-02-29' } }
    const first = show({ drawer: bounded })
    expect(screen.getByLabelText('Number of days')).toHaveValue(29)
    expect(screen.getByLabelText(/^First day without access/)).toHaveAttribute('readonly')
    fireEvent.change(screen.getByLabelText('Duration'), { target: { value: '12' } })
    expect(screen.getByLabelText(/^First day without access/)).toHaveValue('2029-01-31')
    fireEvent.change(screen.getByLabelText('Duration'), { target: { value: 'none' } })
    expect(screen.getByLabelText(/^First day without access/)).toHaveValue('')
    first.unmount()
    show({ drawer: { ...bounded, form: { ...bounded.form, license_starts_at: '' } } })
    expect(screen.getByLabelText('Duration')).toHaveValue('keep')
    expect(screen.getByLabelText(/^First day without access/)).toHaveValue('2028-02-29')
  })
  it('renders placement and health alerts without inventing sort or bulk actions', () => {
    show({
      database_alerts: {
        tone: 'danger',
        role: 'alert',
        title: '1 Organisation cannot open',
        message: 'Restore the server’s original settings.',
        items: [
          {
            label: 'North & South',
            detail: 'Cannot open',
            href: '/admin/tenants/1?tab=database',
          },
        ],
      },
    })
    expect(screen.getByRole('alert')).toHaveTextContent('1 Organisation cannot open')
    expect(screen.getByText('Isolated')).toBeInTheDocument()
    expect(
      within(screen.getByRole('table')).queryByRole('checkbox'),
    ).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Add Organisation' })).toHaveAttribute(
      'href',
      '/admin/tenants/create',
    )
  })
  it('opens pages from menus, alerts and search without a document load (UX1-03)', () => {
    vi.mocked(router.get).mockClear()
    show({
      database_alerts: {
        tone: 'danger',
        role: 'alert',
        title: '1 Organisation cannot open',
        message: 'Restore the server’s original settings.',
        items: [{ label: 'North & South', detail: 'Cannot open', href: '/admin/tenants/1?tab=database' }],
      },
    })
    // Core RowMenu and Callout render same-origin pages as Inertia links.
    fireEvent.click(screen.getByRole('button', { name: 'Actions for North & South' }))
    expect(screen.getByRole('menuitem', { name: 'View' })).toHaveAttribute('href', '/admin/tenants/1')
    expect(within(screen.getByRole('alert')).getByRole('link', { name: 'North & South' })).toHaveAttribute('href', '/admin/tenants/1?tab=database')
    fireEvent.submit(screen.getByRole('search'))
    expect(router.get).toHaveBeenCalledWith('/admin/tenants', expect.any(Object), { preserveState: true })
  })
  it('marks the platform-site tenant with a badge', () => {
    show({ rows: [{ ...props.rows[0]!, platform_site: true }] })
    expect(within(screen.getByRole('table')).getByText('Platform site')).toBeInTheDocument()
  })
  it('keeps archive behind a confirmation with its required field', async () => {
    vi.mocked(router.post).mockClear()
    show()
    fireEvent.click(
      screen.getByRole('button', { name: 'Actions for North & South' }),
    )
    fireEvent.click(screen.getByRole('menuitem', { name: 'Archive' }))
    const dialog = await screen.findByRole('dialog')
    expect(router.post).not.toHaveBeenCalled()
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Archive Organisation' }),
    )
    await waitFor(() =>
      expect(router.post).toHaveBeenCalledWith(
        '/admin/tenants/1/archive',
        { confirm: '1' },
        expect.any(Object),
      ),
    )
  })
  it('follows the name until the identifier is edited and resumes when cleared', () => {
    show({ drawer })
    fireEvent.change(screen.getByLabelText('Organisation name'), {
      target: { value: 'École Saint-Exupéry' },
    })
    expect(screen.getByLabelText('Organisation identifier')).toHaveValue(
      'ecole-saint-exupery',
    )
    fireEvent.change(screen.getByLabelText('Organisation identifier'), {
      target: { value: 'custom' },
    })
    fireEvent.change(screen.getByLabelText('Organisation name'), {
      target: { value: 'Other' },
    })
    expect(screen.getByLabelText('Organisation identifier')).toHaveValue('custom')
    fireEvent.change(screen.getByLabelText('Organisation identifier'), {
      target: { value: '' },
    })
    fireEvent.change(screen.getByLabelText('Organisation name'), {
      target: { value: 'New name' },
    })
    expect(screen.getByLabelText('Organisation identifier')).toHaveValue('new-name')
  })
  it('shows server choice only for isolated storage and submits the existing fields', () => {
    show({ drawer })
    expect(
      screen.queryByLabelText('Server for the isolated database'),
    ).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('radio', { name: /Isolated database/ }))
    fireEvent.change(
      screen.getByLabelText('Server for the isolated database'),
      { target: { value: 'eu' } },
    )
    fireEvent.change(screen.getByLabelText('Organisation name'), {
      target: { value: 'North' },
    })
    fireEvent.change(screen.getByLabelText(/^Web address/), {
      target: { value: 'north.example.test' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Create Organisation' }))
    expect(submitted).toHaveBeenCalledWith(
      'post',
      '/admin/tenants',
      expect.objectContaining({
        name: 'North',
        slug: 'north',
        host: 'north.example.test',
        storage: 'isolated',
        server: 'eu',
        license_status: 'active',
      }),
    )
  })
  // ADR-23 R62.3: the web address is required; the owner to invite is
  // offered only to operators who may invite owners.
  it('asks for the web address and offers the owner only with the permission', () => {
    show({ drawer })
    expect(screen.getByLabelText(/^Web address/)).toBeRequired()
    expect(screen.getByRole('region', { name: /owner/i })).toBeInTheDocument()
    cleanup()
    show({ drawer: { ...drawer, owner_fields: false } })
    expect(screen.getByLabelText(/^Web address/)).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: /owner/i })).not.toBeInTheDocument()
    expect(document.querySelector('input[name="owner_email"]')).toBeNull()
  })
  it('does not offer isolated storage when unavailable or change edit identifiers', () => {
    show({
      drawer: {
        ...drawer,
        creating: false,
        action: '/admin/tenants/1',
        can_isolate: false,
        form: { ...drawer.form, name: 'North', slug: 'north' },
      },
    })
    expect(
      within(screen.getByRole('dialog', { name: 'Edit Organisation' })).queryByRole(
        'radio',
      ),
    ).not.toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Organisation name'), {
      target: { value: 'New' },
    })
    expect(screen.getByLabelText('Organisation identifier')).toHaveValue('north')
    expect(screen.queryByLabelText(/^Web address/)).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Cancel' })).toHaveAttribute(
      'href',
      '/admin/tenants?q=old',
    )
  })
  // Give the full DOM axe audit a bounded budget on constrained CI workers.
  it('has no automated accessibility violations in directory and drawer', async () => {
    const { container } = show({ drawer })
    const result = await axe.run(document.body)
    expect(result.violations).toEqual([])
    expect(inlineStyled(container)).toEqual([])
  }, 15_000)
})
