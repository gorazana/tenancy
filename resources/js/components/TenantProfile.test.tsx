import React, { useState } from 'react'
import { it, expect, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { ConfirmProvider } from '@core/components'
import { TenantProfile } from './TenantProfile'
import type { ComponentProps } from 'react'
const submit = vi.hoisted(() => vi.fn())
vi.mock('@inertiajs/react', () => ({
  router: { post: vi.fn() },
  usePage: () => ({ props: { csrf_token: 'synthetic', old: {}, errors: {} } }),
  useForm: (initial: Record<string, unknown>) => {
    const [data, set] = useState(initial)
    return {
      data,
      processing: false,
      errors: {},
      setData: (key: string, value: unknown) =>
        set((current) => ({ ...current, [key]: value })),
      clearErrors: vi.fn(),
      reset: () => set(initial),
      submit: (method: string, url: string, options: unknown) =>
        submit(method, url, options, data),
    }
  },
}))
const profile = {
  contact: '',
  motto: '',
  phone: '',
  email: '',
  website: '',
  address: '',
  city: '',
  region: '',
  postal_code: '',
  country: '',
}
const page: ComponentProps<typeof TenantProfile>['page'] = {
  name: 'North',
  path: '/admin/tenants/1',
  logo_url: '',
  editable: true,
  profile,
  profile_form: profile,
  profile_empty: true,
  address_lines: [],
}
function show() {
  return render(
    <ConfirmProvider>
      <main>
        <TenantProfile page={page} />
      </main>
    </ConfirmProvider>,
  )
}
it('rejects unsupported and oversized images before upload', () => {
  submit.mockClear()
  show()
  const input = screen.getByLabelText('Choose a logo')
  fireEvent.change(input, {
    target: {
      files: [new File(['<svg/>'], 'logo.svg', { type: 'image/svg+xml' })],
    },
  })
  expect(screen.getByText('Use a PNG or JPEG image.')).toBeVisible()
  // WebP cannot be re-encoded on the server, so it is refused too.
  fireEvent.change(input, {
    target: { files: [new File(['RIFF'], 'logo.webp', { type: 'image/webp' })] },
  })
  expect(screen.getByText('Use a PNG or JPEG image.')).toBeVisible()
  const large = new File([new Uint8Array(2097153)], 'large.png', {
    type: 'image/png',
  })
  fireEvent.change(input, { target: { files: [large] } })
  expect(screen.getByText('Choose an image of up to 2 MB.')).toBeVisible()
  expect(submit).not.toHaveBeenCalled()
})
it('previews through a data URL and sends multipart via the existing endpoint', async () => {
  submit.mockClear()
  show()
  const file = new File(['png-fixture'], 'logo.png', { type: 'image/png' })
  fireEvent.change(screen.getByLabelText('Choose a logo'), {
    target: { files: [file] },
  })
  const preview = await screen.findByAltText('Selected logo preview')
  expect(preview.getAttribute('src')).toMatch(/^data:image\/png;base64,/)
  // jsdom file fixtures do not populate the native file-input value.
  fireEvent.submit(
    screen.getByRole('button', { name: 'Upload' }).closest('form')!,
  )
  await waitFor(() =>
    expect(submit).toHaveBeenCalledWith(
      'post',
      '/admin/tenants/1/logo',
      expect.objectContaining({ forceFormData: true }),
      expect.objectContaining({ logo: file }),
    ),
  )
})
it('clears a valid preview when a later file is invalid', async () => {
  show()
  const input = screen.getByLabelText('Choose a logo')
  fireEvent.change(input, {
    target: {
      files: [new File(['jpeg'], 'valid.jpg', { type: 'image/jpeg' })],
    },
  })
  await screen.findByAltText('Selected logo preview')
  fireEvent.change(input, {
    target: {
      files: [new File(['bad'], 'invalid.txt', { type: 'text/plain' })],
    },
  })
  expect(screen.queryByAltText('Selected logo preview')).not.toBeInTheDocument()
})
it('keeps the profile form field names and submits updated details', () => {
  submit.mockClear()
  show()
  fireEvent.change(screen.getByLabelText(/Main contact/), {
    target: { value: 'Director' },
  })
  fireEvent.change(screen.getByLabelText(/Street address/), {
    target: { value: 'Main street' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save profile' }))
  expect(submit).toHaveBeenCalledWith(
    'post',
    '/admin/tenants/1/profile',
    expect.any(Object),
    expect.objectContaining({ contact: 'Director', address: 'Main street' }),
  )
})
