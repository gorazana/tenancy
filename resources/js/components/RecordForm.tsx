import { t } from '@core/lib/i18n'
import { useRef, useState, type ReactNode, type FormEvent } from 'react'
import { router, usePage } from '@inertiajs/react'
import { Button, ChoiceInput, useConfirm, type ConfirmOptions } from '@core/components'
import { focusFirstError } from '@core/lib/form'
import type { SharedProps } from '@core/types/page'

// Record forms keep the native field names and validation, with Inertia transport.
export function RecordForm({
  action,
  children,
  label,
  busyLabel = t('tenancy.saving'),
  glyph,
  intent,
  emphasis = 'solid',
  confirm,
  className = 'ui-form',
  noValidate = false,
  ariaLabel,
  'data-ui-guide': guide,
}: {
  action: string
  children?: ReactNode
  label: string
  /** Names the button precisely when several rows repeat the same label. */
  ariaLabel?: string
  'data-ui-guide'?: string
  busyLabel?: string
  glyph?: string
  intent?: 'danger'
  /** A secondary action (for example a reset beside a summary) uses "normal". */
  emphasis?: 'solid' | 'normal'
  confirm?: ConfirmOptions
  className?: string
  noValidate?: boolean
}) {
  const ask = useConfirm()
  const pending = useRef(false)
  const [busy, setBusy] = useState(false)
  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    if (pending.current) return
    const form = e.currentTarget
    pending.current = true
    const finish = () => {
      pending.current = false
      setBusy(false)
      form
        .querySelectorAll<HTMLInputElement>('input[type="password"]')
        .forEach((input) => {
          input.value = ''
        })
    }
    if (confirm && !(await ask(confirm))) {
      finish()
      return
    }
    // Busy only once the request is really going out: an open confirmation
    // must not announce a save that has not started.
    setBusy(true)
    const data = Object.fromEntries(new FormData(form).entries())
    router.post(action, data, {
      preserveScroll: true,
      onError: () => {
        setTimeout(() => focusFirstError(), 0)
      },
      onFinish: finish,
    })
  }
  return (
    <form
      data-ui-guide={guide}
      className={className}
      action={action}
      method="post"
      onSubmit={submit}
      noValidate={noValidate}
      aria-busy={busy}
    >
      {children}
      <Button
        type="submit"
        emphasis={emphasis}
        glyph={glyph}
        intent={intent}
        ariaLabel={ariaLabel}
        disabled={busy}
        isBusy={busy}
      >
        {busy ? busyLabel : label}
      </Button>
    </form>
  )
}
export function Confirmation({
  id,
  errorKey,
  label,
}: {
  id: string
  errorKey: string
  label: string
}) {
  const { errors } = usePage<SharedProps>().props
  const error = errors?.[errorKey]
  return (
    <div className="ui-form-field">
      <label className="ui-check" htmlFor={id}>
        <ChoiceInput
          type="checkbox"
          id={id}
          name="confirm"
          value="1"
          required
          aria-invalid={!!error || undefined}
          aria-describedby={`${id}-error`}
        />
        <span className="ui-check-label">{label}</span>
      </label>
      <p className="ui-error" id={`${id}-error`} hidden={!error}>
        {error}
      </p>
    </div>
  )
}
