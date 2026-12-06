import { DataHead } from '@core/components'
import { t } from '@core/lib/i18n'
import type { SelfProfilePage } from '../../types/generated'
import { TenantProfile } from '../../components/TenantProfile'

export default function Profile(page: SelfProfilePage) {
  return <div className="ui-ws-page">
    <DataHead title={page.name} description={t('tenancy.profile')} />
    <TenantProfile page={page} />
  </div>
}
