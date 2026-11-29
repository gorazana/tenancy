import { t } from '@core/lib/i18n'
import { useEffect, useRef, useState } from 'react'
import { Avatar, Button, FileInput } from '@core/components'
import { usePageForm } from '@core/lib'
import { RecordForm } from './RecordForm'
export function TenantLogo({
  name,
  path,
  logoURL,
  editable,
}: {
  name: string
  path: string
  logoURL: string
  editable: boolean
}) {
  const form = usePageForm<{ logo: File | null }>({ logo: null })
  const [preview, setPreview] = useState('')
  const [error, setError] = useState<string | null>(null)
  const reader = useRef<FileReader | null>(null)
  const input = useRef<HTMLInputElement>(null)
  useEffect(
    () => () => {
      reader.current?.abort()
      reader.current = null
    },
    [],
  )
  const select = (file?: File) => {
    reader.current?.abort()
    reader.current = null
    setPreview('')
    form.clearErrors('logo')
    let message = ''
    if (file && !/^image\/(png|jpeg)$/.test(file.type))
      message = t('tenancy.use_a_png_or_jpeg')
    else if (file && file.size > 2097152)
      message = t('tenancy.choose_an_image_of_up_to')
    setError(message)
    form.setData('logo', message ? null : file || null)
    if (message) {
      if (input.current) input.current.value = ''
      return
    }
    if (!file) return
    const next = new FileReader()
    reader.current = next
    next.onload = () => {
      if (reader.current === next && typeof next.result === 'string')
        setPreview(next.result)
    }
    next.onerror = () => {
      if (reader.current === next) {
        setError(t('tenancy.logo_read_failed'))
        form.setData('logo', null)
      }
    }
    next.readAsDataURL(file)
  }
  const problem = error === null ? form.errors.logo : error
  return (
    <div className="ui-logo-editor">
      <div className="ui-logo-preview" data-pending={preview ? '' : undefined}>
        {preview ? (
          <img
            src={preview}
            width="96"
            height="96"
            alt={t('tenancy.selected_logo_preview')}
          />
        ) : logoURL ? (
          <img src={logoURL} width="96" height="96" alt={t('tenancy.name_logo', { name })} />
        ) : (
          <Avatar name={name} size="xl" shape="tile" />
        )}
      </div>
      <div className="ui-logo-body">
        <h3 className="ui-record-subheading">{t('tenancy.tenant_logo')}</h3>
        <p className="ui-help" id="logo-help">
          {t('tenancy.logo_types_hint')}
        </p>
        {editable && (
          <>
            <div className="ui-logo-actions">
              <form
                className="ui-logo-form"
                method="post"
                action={`${path}/logo`}
                encType="multipart/form-data"
                onSubmit={(e) => {
                  e.preventDefault()
                  if (!form.data.logo || problem || form.processing) return
                  form.submit('post', `${path}/logo`, {
                    forceFormData: true,
                    onError: () => setError(null),
                    onSuccess: () => {
                      reader.current?.abort()
                      reader.current = null
                      form.reset()
                      setPreview('')
                      setError(null)
                      if (input.current) input.current.value = ''
                    },
                  })
                }}
              >
                <FileInput variant="button" inputRef={input} id="tenant-logo" name="logo"
                  label={logoURL?t('tenancy.choose_a_new_logo'):t('tenancy.choose_a_logo')}
                  buttonLabel={form.data.logo?.name||(logoURL?t('tenancy.choose_a_new_logo'):t('tenancy.choose_a_logo'))}
                  accept="image/png,image/jpeg" required disabled={form.processing}
                  aria-describedby="logo-help logo-error" aria-invalid={!!problem||undefined}
                  onFiles={files=>select(files[0])}/>

                <Button
                  type="submit"
                  emphasis="solid"
                  size="small"
                  disabled={form.processing}
                >
                  {form.processing ? t('tenancy.uploading') : t('tenancy.upload')}
                </Button>
              </form>
              {logoURL && (
                <RecordForm
                  action={`${path}/logo/remove`}
                  label={t('tenancy.remove')}
                  glyph="delete"
                  confirm={{
                    message:
                      t('tenancy.remove_this_tenants_logo_its_initials'),
                    confirmLabel: t('tenancy.remove_logo'),
                  }}
                />
              )}
            </div>
            <p className="ui-error" id="logo-error" hidden={!problem}>
              {problem}
            </p>
          </>
        )}
      </div>
    </div>
  )
}
