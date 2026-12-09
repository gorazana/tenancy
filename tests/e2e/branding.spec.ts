import { test, expect, visit, captureReview } from '@tests/e2e/fixtures'

for (const realm of ['landlord', 'tenant'] as const) {
  test(`${realm}: previews, reviews, applies and inherits token branding under CSP @actor`, async ({ landlord, tenant }) => {
    test.setTimeout(90_000)
    const page = realm === 'landlord' ? landlord : tenant
    const path = realm === 'landlord' ? '/admin/settings/branding' : '/settings/branding'
    const review = page.getByRole('button', { name: 'Review changes', exact: true })
    const validate = page.getByRole('button', { name: 'Validate and preview', exact: true })
    await visit(page, path)
    if (realm === 'landlord') await captureReview(page, 'branding-editor')
    try {
      await page.getByLabel('Find a design token', { exact: true }).fill('radius-card')
      await page.getByLabel('Radius card', { exact: true }).fill('0.25rem')
      await expect(review).toBeDisabled()
      await validate.click()
      await expect(review).toBeEnabled()
      for (const index of [0, 1]) {
        const root = page.frameLocator('iframe').nth(index).locator('html')
        await expect(root).toHaveAttribute('data-ui-theme', index === 0 ? 'light' : 'dark')
        await expect.poll(() => root.evaluate((node) => getComputedStyle(node).getPropertyValue('--ui-radius-card').trim())).toBe('0.25rem')
      }
      await page.emulateMedia({ forcedColors: 'active' })
      for (const index of [0, 1]) {
        await expect.poll(() => page.frameLocator('iframe').nth(index).locator('html').evaluate((node) => getComputedStyle(node).getPropertyValue('--ui-canvas').trim())).toBe('Canvas')
      }
      await page.emulateMedia({ forcedColors: 'none' })
      await review.click()
      await expect(page.getByRole('heading', { name: 'Review changes', exact: true })).toBeVisible()
      await expect(page.getByRole('cell', { name: '0.25rem', exact: true })).toBeVisible()
      if (realm === 'landlord') await captureReview(page, 'branding-review')
      await page.getByRole('button', { name: /^Apply / }).click()
      await expect(page).toHaveURL(new RegExp(`${path}$`))
      await expect.poll(() => page.locator('html').evaluate((node) => getComputedStyle(node).getPropertyValue('--ui-radius-card').trim())).toBe('0.25rem')
      const sheet = page.locator('link[rel="stylesheet"][href^="/theme.css?version="]')
      await expect(sheet).toHaveCount(1)
      const url = await sheet.getAttribute('href')
      const cache = await page.evaluate(async (url) => (await fetch(url!)).headers.get('cache-control'), url)
      expect(cache).toContain('no-store')
    } finally {
      await page.emulateMedia({ forcedColors: 'none' })
      await visit(page, path)
      const inherit = page.getByRole('button', { name: 'Inherit appearance', exact: true })
      if (await inherit.isEnabled()) {
        await inherit.click()
        await validate.click()
        await expect(review).toBeEnabled()
        await review.click()
        await page.getByRole('button', { name: /^Apply / }).click()
        await expect(page).toHaveURL(new RegExp(`${path}$`))
      }
    }
    await expect(page.locator('link[rel="stylesheet"][href^="/theme.css"]')).toHaveCount(0)
  })
}
