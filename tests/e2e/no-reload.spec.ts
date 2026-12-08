import { test, expect, visit, expectNoDocumentLoad, unique } from '@tests/e2e/fixtures'

// UX1: saving the organisation profile and working through the landlord
// directory and tiers are Inertia visits; none loads a whole new document.
test('Organisation profile saves without loading a new document @actor', async ({ tenant }) => {
  await visit(tenant, '/settings/profile')
  const motto = unique('Motto')
  const field = tenant.getByRole('textbox', { name: /^Motto/ })
  await expectNoDocumentLoad(tenant, 'save the profile', async () => {
    await field.fill(motto)
    await tenant.getByRole('button', { name: 'Save profile', exact: true }).click()
    await expect(tenant.getByText(/profile was saved/).first()).toBeVisible()
    await expect(field).toHaveValue(motto)
  })
  await visit(tenant, '/settings/profile')
  await expect(field).toHaveValue(motto)
})

test('Landlord directory search, row menus, tabs and tiers open without loading a new document @actor', async ({ landlord }) => {
  test.setTimeout(90_000)
  await visit(landlord, '/admin/tenants')
  const identity = landlord.locator('main table a.ui-identity').first()
  const name = (await identity.locator('.ui-identity-name').textContent())!.trim()
  await expectNoDocumentLoad(landlord, 'search the directory', async () => {
    const search = landlord.getByRole('search').getByRole('searchbox')
    await search.fill(name)
    await search.press('Enter')
    await expect(landlord).toHaveURL(/[?&]q=/)
    await expect(landlord.locator('main table a.ui-identity').first()).toContainText(name)
  })
  await expectNoDocumentLoad(landlord, 'open a record from its row menu and switch tabs', async () => {
    await landlord.getByRole('button', { name: `Actions for ${name}`, exact: true }).click()
    await landlord.getByRole('menuitem', { name: 'View', exact: true }).click()
    await expect(landlord).toHaveURL(/\/admin\/tenants\/\d+$/)
    await landlord.locator('nav.ui-record-nav').getByRole('link', { name: 'Profile', exact: true }).click()
    await expect(landlord).toHaveURL(/tab=profile/)
  })
  await visit(landlord, '/admin/tenants')
  await expectNoDocumentLoad(landlord, 'open a record from its name', async () => {
    await landlord.locator('main table a.ui-identity').first().click()
    await expect(landlord).toHaveURL(/\/admin\/tenants\/\d+/)
  })

  await visit(landlord, '/admin/tiers', /^Tiers and plans/)
  const tier = unique('Reload-free tier')
  await expectNoDocumentLoad(landlord, 'add a tier and open its editor', async () => {
    await landlord.getByRole('link', { name: 'New tier', exact: true }).click()
    let drawer = landlord.getByRole('dialog')
    await drawer.getByRole('textbox', { name: /^Tier name/ }).fill(tier)
    await drawer.getByRole('button', { name: 'Add tier', exact: true }).click()
    await expect(landlord.getByRole('dialog')).toHaveCount(0)
    await landlord.getByRole('button', { name: `Actions for ${tier}`, exact: true }).click()
    await landlord.getByRole('menuitem', { name: 'Edit', exact: true }).click()
    drawer = landlord.getByRole('dialog')
    await expect(drawer.getByRole('textbox', { name: /^Tier name/ })).toHaveValue(tier)
    await drawer.getByRole('link', { name: 'Cancel', exact: true }).click()
    await expect(landlord.getByRole('dialog')).toHaveCount(0)
  })
})
