import { it, expect, vi } from 'vitest'
import { act, render, screen, fireEvent, waitFor } from '@testing-library/react'
import { ConfirmProvider } from '@core/components'
import { RecordForm } from './RecordForm'

const post = vi.hoisted(() => vi.fn())
vi.mock('@inertiajs/react', () => ({
  router: { post },
  usePage: () => ({ props: { csrf_token: 'synthetic', old: {}, errors: {} } }),
}))

// UI-LOAD-01: while the visit runs the submit button is busy, says so and
// shows the shared spinner; it returns to its label when the visit finishes.
it('shows a busy submit button with the shared spinner until the visit finishes', async () => {
  const { container } = render(
    <ConfirmProvider>
      <RecordForm action="/admin/tiers" label="Save tier" busyLabel="Saving tier" glyph="save">
        <input name="name" defaultValue="Synthetic tier" />
      </RecordForm>
    </ConfirmProvider>,
  )
  fireEvent.submit(screen.getByRole('button', { name: 'Save tier' }).closest('form') as HTMLFormElement)
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  const button = screen.getByRole('button', { name: 'Saving tier' })
  expect(button).toHaveAttribute('aria-busy', 'true')
  expect(container.querySelector('form')).toHaveAttribute('aria-busy', 'true')
  expect(container.querySelector('.ui-spinner')).not.toBeNull()
  expect(post.mock.calls[0]?.[1]).toEqual({ name: 'Synthetic tier' })
  const options = post.mock.calls[0]?.[2] as { onFinish: () => void }
  act(() => options.onFinish())
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save tier' })).not.toHaveAttribute('aria-busy'))
  expect(container.querySelector('.ui-spinner')).toBeNull()
})

// R2-REVIEW: an open confirmation is not a save in progress; cancelling it
// never shows the busy state and sends nothing.
it('stays idle while the confirmation is open and after it is cancelled', async () => {
  post.mockClear()
  const { container } = render(
    <ConfirmProvider>
      <RecordForm
        action="/admin/tiers/remove"
        label="Remove tier"
        busyLabel="Removing tier"
        confirm={{ message: 'Remove the synthetic tier?', confirmLabel: 'Remove', cancelLabel: 'Keep' }}
      >
        <input name="id" defaultValue="synthetic" />
      </RecordForm>
    </ConfirmProvider>,
  )
  fireEvent.submit(container.querySelector('form') as HTMLFormElement)
  const keep = await screen.findByRole('button', { name: 'Keep', hidden: true })
  const submit = screen.getByRole('button', { name: 'Remove tier' })
  expect(submit).not.toHaveAttribute('aria-busy')
  expect(container.querySelector('form')).toHaveAttribute('aria-busy', 'false')
  expect(container.querySelector('.ui-spinner')).toBeNull()
  fireEvent.click(keep)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Remove tier' })).not.toBeDisabled())
  expect(post).not.toHaveBeenCalled()
})
