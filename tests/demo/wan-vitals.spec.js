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
    await expect(vitals.getByRole('heading', { name: 'Time sources' })).toBeVisible()
    await expect(vitals.getByText('Bandwidth by provider')).toHaveCount(0)
    await expect(page.getByText('Bandwidth history')).toHaveCount(0)
    await expect(page.locator('vy-chart, .detail-chart')).toHaveCount(0)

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

test('WAN vitals refresh themselves while a speed test is measuring', async ({ page }) => {
  let calls = 0
  await page.route('**/fragments/wan/vitals*', (route) => {
    calls++
    if (calls === 2) return route.fulfill({ status: 503, body: 'restarting' })
    const body = calls === 1
      ? '<article class="kpi"><p class="kpi-value">904 Mb/s</p></article><p class="empty">First run in progress: measuring fastly.</p><p class="muted wan-vitals-updated" data-async-refresh="1">Checked 21:33:10 UTC</p>'
      : '<p class="empty">Run at 21:36 UTC</p><p class="muted wan-vitals-updated">Checked 21:36:10 UTC</p>'
    return route.fulfill({ status: 200, contentType: 'text/html; charset=utf-8', body })
  })
  await page.goto('/internet')
  const vitals = page.locator('#wan-vitals')
  await expect(vitals.getByText('First run in progress: measuring fastly.')).toBeVisible()
  await expect.poll(() => calls).toBe(2)
  await expect(vitals).not.toHaveAttribute('data-failed')
  await expect(vitals.getByText('904 Mb/s')).toBeVisible()
  await expect(vitals.getByText('Run at 21:36 UTC')).toBeVisible()
  await page.waitForTimeout(1500)
  expect(calls).toBe(3)
})
