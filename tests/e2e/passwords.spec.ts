import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import { test as base, expect, visit, fetchIn, csrfToken, revealedPassword, signInWithTemporary, extraTenantHost, browserHostArgs, PASSWORD, PORT, LANDLORD_URL } from '@tests/e2e/fixtures'

// PWD-01: an operator creates a tenant owner, who signs in on the tenant host
// with the generated temporary password and must choose their own before the
// workspace opens; the operator's reset signs the owner out everywhere and
// issues a new temporary password, which again leads through the forced change.
// Each project uses its own synthetic tenant and host.
const host = (project: string) => extraTenantHost(`pwd-${process.env.STARTER_E2E_RUN}-${project}`)
const origin = (project: string) => `http://${host(project)}:${PORT}`
const test = base.extend({ browser: [async ({ playwright, launchOptions }, provide) => {
  const hosts = ['desktop-light', 'desktop-dark', 'phone-light', 'phone-dark'].map(host)
  const browser = await playwright.chromium.launch({ ...launchOptions, args: [...(launchOptions.args ?? []), ...browserHostArgs(hosts)] })
  await provide(browser); await browser.close()
}, { scope: 'worker' }] })

async function api(page: Page, path: string, values: Record<string, unknown>) {
  const response = await fetchIn(page, path, { method: 'POST', headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-CSRF-TOKEN': await csrfToken(page) }, body: JSON.stringify(values) })
  expect(response.status, `${path}: ${response.body.slice(0, 300)}`).toBeLessThan(300)
  return response.body
}

async function accessible(page: Page) {
  await page.evaluate(() => Promise.all(document.getAnimations()
    .filter(animation => animation.playState === 'running' && animation.effect?.getComputedTiming().iterations !== Infinity)
    .map(animation => animation.finished.catch(() => undefined))))
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
  expect(result.violations.map(item => ({ rule: item.id, nodes: item.nodes.map(node => node.target) })), page.url()).toEqual([])
}

test('tenant owner: generated password, forced change, operator reset signs out', async ({ landlord, browser, problems }, info) => {
  test.setTimeout(180_000)
  const nonce = `${Date.now().toString(36)}-${info.project.name}`
  const tenantHost = host(info.project.name)
  const tenantOrigin = origin(info.project.name)
  const ownerEmail = `owner@${tenantHost}`
  await visit(landlord, LANDLORD_URL + '/dashboard')
  const created = await api(landlord, '/api/admin/tenants', { name: `Password Example ${nonce}`, slug: `pwd-${nonce}` })
  const ids = [...created.matchAll(/"id"\s*:\s*(\d+)/g)]
  expect(ids).toHaveLength(1)
  const id = ids[0]![1]!
  await api(landlord, `/api/admin/tenants/${id}/domains`, { host: tenantHost })
  await api(landlord, `/api/admin/tenants/${id}/migrate`, {})

  // The operator creates the owner from name and email only.
  const people = `${LANDLORD_URL}/admin/tenants/${id}?tab=people`
  await visit(landlord, people)
  const section = landlord.getByRole('region', { name: /^Organisation owner/ })
  await expect(section.locator('input[type="password"]')).toHaveCount(0)
  await expect(section.getByText('A temporary password is generated and shown once.')).toBeVisible()
  await section.getByLabel('Name', { exact: true }).fill('Password Owner Example')
  await section.getByLabel('Email', { exact: true }).fill(ownerEmail)
  await section.getByRole('button', { name: 'Create owner', exact: true }).click()
  const first = await revealedPassword(landlord)
  await expect(section.getByText('Must change password', { exact: true })).toBeVisible()
  await accessible(landlord)
  // Shown once: the next render no longer carries it.
  await visit(landlord, people)
  await expect(landlord.getByRole('region', { name: 'Temporary password — shown once' })).toHaveCount(0)
  expect(await landlord.content()).not.toContain(first)

  // The owner signs in on the tenant host and must choose a password first.
  const ownerContext = await browser.newContext({ viewport: info.project.use.viewport, colorScheme: info.project.use.colorScheme, reducedMotion: 'reduce' })
  try {
    const owner = await ownerContext.newPage()
    owner.on('pageerror', error => problems.push(`Owner pageerror: ${error.message}`))
    await owner.goto(`${tenantOrigin}/login`)
    await owner.getByLabel('Email address', { exact: true }).fill(ownerEmail)
    await owner.getByLabel('Password', { exact: true }).fill(first)
    await owner.getByRole('button', { name: 'Sign in', exact: true }).click()
    await owner.waitForURL(`${tenantOrigin}/password/change`)
    // Every other page holds the owner here until the password is chosen.
    await owner.goto(`${tenantOrigin}/dashboard`)
    await expect(owner).toHaveURL(`${tenantOrigin}/password/change`)
    await expect(owner.getByRole('heading', { name: 'Choose a new password', exact: true })).toBeVisible()
    await accessible(owner)
    const held = await fetchIn(owner, '/api/me', { headers: { Accept: 'application/json' } })
    expect(held.status).toBe(403)
    expect(held.body).toContain('password_change_required')
    await owner.getByLabel('New password', { exact: true }).fill(PASSWORD)
    await owner.getByLabel('Confirm password', { exact: true }).fill(PASSWORD)
    await owner.getByRole('button', { name: 'Save new password', exact: true }).click()
    await owner.waitForURL(`${tenantOrigin}/dashboard`)
    await expect(owner.locator('main').first()).toBeVisible()

    await visit(landlord, people)
    await expect(section.getByText('Active', { exact: true })).toBeVisible()
    await expect(section.getByText('Password Owner Example', { exact: true })).toBeVisible()

    // The operator resets the lost password after confirming.
    await section.getByRole('button', { name: 'Reset password', exact: true }).click()
    const dialog = landlord.getByRole('dialog', { name: 'Reset password' })
    await expect(dialog).toContainText('They will be signed out everywhere.')
    await dialog.getByRole('button', { name: 'Reset password', exact: true }).click()
    const second = await revealedPassword(landlord)
    expect(second).not.toBe(first)
    await expect(section.getByText('Must change password', { exact: true })).toBeVisible()

    // The owner's open session ended; the chosen password no longer works.
    await owner.goto(`${tenantOrigin}/dashboard`)
    await expect(owner).toHaveURL(`${tenantOrigin}/login`)
    await owner.getByLabel('Email address', { exact: true }).fill(ownerEmail)
    await owner.getByLabel('Password', { exact: true }).fill(PASSWORD)
    await owner.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(owner).toHaveURL(`${tenantOrigin}/login`)
    await expect(owner.locator('[role="alert"]')).toBeVisible()

    // The new temporary password works and leads through the forced change.
    await signInWithTemporary(owner, tenantOrigin, ownerEmail, second, `${PASSWORD}-2`)
    await expect(owner).toHaveURL(`${tenantOrigin}/dashboard`)
  } finally {
    await ownerContext.close()
  }
})
