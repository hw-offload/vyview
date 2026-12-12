const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`WAN vitals load after the page at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport)
    let release
    const gate = new Promise((resolve) => { release = resolve })
    await page.route('**/fragments/wan/vitals*', async (route) => {
      await gate
      await route.continue()
    })
    await page.goto('/internet?scenario=normal')
    const vitals = page.locator('#wan-vitals')
    await expect(vitals).toHaveAttribute('aria-busy', 'true')
    await expect(vitals.locator('.kpi-value').first()).toHaveText('—')
    await expect(vitals.getByText('Loading…').first()).toBeVisible()

    release()
    await expect(vitals).not.toHaveAttribute('aria-busy')
    const wan4 = vitals.locator('.kpi', { has: page.getByRole('heading', { name: 'WAN IPv4' }) })
    await expect(wan4.locator('.kpi-value')).toHaveText('203.0.113.24')
    await expect(vitals.getByRole('heading', { name: 'DNS resolvers' })).toBeVisible()
    await expect(vitals.getByRole('cell', { name: 'DoT' }).first()).toBeVisible()
    await expect(vitals.getByRole('rowheader', { name: 'waveform' })).toBeVisible()
    await expect(page.getByRole('img', { name: /Bandwidth history/ })).toBeVisible()

    const results = await new AxeBuilder({ page }).include('#wan-vitals').analyze()
    expect(results.violations).toEqual([])
  })
}

test('WAN vitals show scenario states and a failed load', async ({ page }) => {
  await page.goto('/internet?scenario=warning')
  const v6 = page.locator('#wan-vitals .kpi', { has: page.getByRole('heading', { name: 'Public IPv6' }) })
  await expect(v6).toContainText('No IPv6 connectivity')
  await expect(page.getByRole('cell', { name: /timeout/ })).toBeVisible()

  await page.route('**/fragments/wan/vitals*', (route) => route.fulfill({ status: 503, body: 'unavailable' }))
  await page.goto('/internet')
  const vitals = page.locator('#wan-vitals')
  await expect(vitals).not.toHaveAttribute('aria-busy')
  await expect(vitals).toHaveAttribute('data-failed', 'true')
  await expect(vitals.getByText('These checks could not be loaded. Reload the page to try again.')).toBeVisible()
  await expect(vitals.getByText('Loading…')).toHaveCount(0)
})
