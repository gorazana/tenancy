import { test, expect, visit } from '@tests/e2e/fixtures'

test('Tiers and plans: one area that links to what each tier includes and costs @actor', async ({ landlord }) => {
  const tiers = await visit(landlord, '/admin/tiers', /^Tiers and plans/)
  await expect(tiers.getByRole('heading', { level: 1, name: 'Tiers and plans' })).toBeVisible()
  await expect(tiers.getByRole('link', { name: 'Prices', exact: true })).toHaveAttribute('href', '/admin/billing/plans')
  await tiers.getByRole('link', { name: 'What each tier includes', exact: true }).click()
  await expect(landlord).toHaveURL(/\/admin\/licensing\/tiers$/)
  // The drawer's Cancel is ghost, Save the one primary.
  await visit(landlord, '/admin/tiers?new=1')
  const drawer = landlord.getByRole('dialog')
  await expect(drawer.getByRole('link', { name: 'Cancel', exact: true })).toHaveAttribute('data-emphasis', 'ghost')
})
