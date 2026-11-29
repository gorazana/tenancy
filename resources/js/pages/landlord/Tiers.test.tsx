import React, { useRef, useState } from 'react'
import { it, expect, vi } from 'vitest'
import {
  render,
  screen,
  fireEvent,
  within,
  waitFor,
} from '@testing-library/react'
import axe from 'axe-core'
import { ConfirmProvider } from '@core/components'
import { router } from '@inertiajs/react'
import Tiers from './Tiers'
import type { TiersPage, TierDrawer } from '../../types/generated'
const submit = vi.hoisted(() => vi.fn())
vi.mock('@inertiajs/react', () => ({
  Link: ({ children, href, ...rest }: { children: React.ReactNode; href: string } & Record<string, unknown>) => (
    <a href={href} {...Object.fromEntries(Object.entries(rest).filter(([key]) => !key.startsWith('preserve')))}>{children}</a>
  ),
  router: { post: vi.fn(), visit: vi.fn(), get: vi.fn() },
  usePage: () => ({ props: { old: {}, errors: {} } }),
  useForm: (initial: Record<string, unknown>) => {
    const [data, set] = useState(initial)
    const transform = useRef((value: Record<string, unknown>) => value)
    return {
      data,
      processing: false,
      errors: {},
      setData: (key: string, value: unknown) =>
        set((current) => ({ ...current, [key]: value })),
      transform: (fn: typeof transform.current) => {
        transform.current = fn
      },
      submit: (method: string, url: string) =>
        submit(method, url, transform.current(data)),
    }
  },
}))
const props: TiersPage = {
  rows: [
    {
      code: 'standard',
      name: 'Standard',
      description: 'Standard tier',
      active: true,
      server_label: 'Europe',
      menu: [
        { label: 'Edit', href: '/admin/tiers?edit=standard' },
        {
          label: 'Delete',
          action: '/admin/tiers/standard/delete',
          separator: true,
          intent: 'danger',
          confirm:
            'Delete the tier “Standard”? Only unused tiers can be deleted.',
          confirmLabel: 'Delete tier',
          fields: { confirm: '1' },
        },
      ],
    },
  ],
  search: '',
  total: 1,
  can_create: true,
  columns: [
    { key: 'description', label: 'Description' },
    { key: 'status', label: 'Status' },
  ],
  related: [],
}
const drawer: TierDrawer = {
  editing: true,
  action: '/admin/tiers/standard',
  close_url: '/admin/tiers',
  form: {
    code: 'standard',
    name: 'Standard',
    description: 'Standard tier',
    active: true,
    server: 'eu',
  },
  servers: [
    { key: 'main', label: 'Main' },
    { key: 'eu', label: 'Europe' },
  ],
}
function show(extra: Partial<TiersPage> = {}) {
  return render(
    <ConfirmProvider>
      <main>
        <Tiers {...props} {...extra} />
      </main>
    </ConfirmProvider>,
  )
}
it('retains tier placement labels and gates creation', () => {
  show({ can_create: false })
  expect(screen.getByText(/Europe/)).toBeInTheDocument()
  expect(
    screen.queryByRole('link', { name: 'New tier' }),
  ).not.toBeInTheDocument()
  expect(screen.getByLabelText('Search tiers')).toBeInTheDocument()
})
it('opens the edit drawer and searches without a document load (UX1-03)', () => {
  show()
  fireEvent.click(screen.getByRole('button', { name: 'Actions for Standard' }))
  expect(screen.getByRole('menuitem', { name: 'Edit' })).toHaveAttribute('href', '/admin/tiers?edit=standard')
  fireEvent.submit(screen.getByRole('search'))
  expect(router.get).toHaveBeenCalledWith('/admin/tiers', expect.any(Object), { preserveState: true })
})
it('confirms deletion and passes the required confirmation field', async () => {
  vi.mocked(router.post).mockClear()
  show()
  fireEvent.click(screen.getByRole('button', { name: 'Actions for Standard' }))
  fireEvent.click(screen.getByRole('menuitem', { name: 'Delete' }))
  const dialog = await screen.findByRole('dialog')
  expect(router.post).not.toHaveBeenCalled()
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete tier' }))
  await waitFor(() =>
    expect(router.post).toHaveBeenCalledWith(
      '/admin/tiers/standard/delete',
      { confirm: '1' },
      expect.any(Object),
    ),
  )
})
it('edits placement without asking for a code and serializes checkbox as the native value', () => {
  submit.mockClear()
  show({ drawer })
  expect(screen.queryByLabelText('Tier code')).not.toBeInTheDocument()
  expect(screen.getByLabelText('New isolated databases go to')).toHaveValue(
    'eu',
  )
  fireEvent.change(screen.getByLabelText('New isolated databases go to'), {
    target: { value: 'main' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(submit).toHaveBeenLastCalledWith(
    'post',
    '/admin/tiers/standard',
    expect.objectContaining({ active: '1', server: 'main' }),
  )
  fireEvent.click(screen.getByLabelText(/Active tier/))
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(submit).toHaveBeenLastCalledWith(
    'post',
    '/admin/tiers/standard',
    expect.objectContaining({ active: '' }),
  )
})
it('omits server field when placement selector is absent and supports empty catalogue', async () => {
  submit.mockClear()
  const { container } = show({
    rows: [],
    drawer: {
      ...drawer,
      editing: false,
      action: '/admin/tiers',
      servers: [],
    },
  })
  expect(screen.getByText('No tiers yet.')).toBeInTheDocument()
  expect(
    screen.queryByLabelText('New isolated databases go to'),
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Add tier' }))
  expect(submit.mock.calls[0]?.[2]).not.toHaveProperty('server')
  expect(submit.mock.calls[0]?.[2]).not.toHaveProperty('code')
  expect((await axe.run(document.body)).violations).toEqual([])
  expect(container.querySelector('[style]')).toBeNull()
})
it('is the Tiers and plans area: links to the per-tier pages and one primary action', () => {
  show({ related: [{ label: 'What each tier includes', href: '/admin/licensing/tiers', glyph: 'results' }, { label: 'Prices', href: '/admin/billing/plans', glyph: 'billing' }] })
  expect(screen.getByRole('heading', { level: 1, name: 'Tiers and plans' })).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'What each tier includes' })).toHaveAttribute('href', '/admin/licensing/tiers')
  expect(screen.getByRole('link', { name: 'Prices' })).toHaveAttribute('href', '/admin/billing/plans')
  expect(screen.getAllByRole('link', { name: 'New tier' })).toHaveLength(1)
  expect(screen.getByText('1 tier')).toBeInTheDocument()
})
it('keeps the only New tier action in the empty state', () => {
  show({ rows: [], total: 0 })
  expect(screen.getAllByRole('link', { name: 'New tier' })).toHaveLength(1)
  expect(document.querySelector('.ui-empty img')?.getAttribute('src')).toMatch(/\/tier\.svg$/)
})
it('keeps New tier in the header while a search matches nothing', () => {
  show({ rows: [], total: 0, search: 'zzz' })
  expect(screen.getAllByRole('link', { name: 'New tier' })).toHaveLength(1)
  expect(screen.getByRole('link', { name: 'Clear filters' })).toBeInTheDocument()
})
it('describes the area without pointing at links that are not shown', () => {
  show({ related: [] })
  expect(screen.getByText('Tiers group Organisations by what is included.')).toBeInTheDocument()
  expect(screen.queryByText(/linked here/)).toBeNull()
})
