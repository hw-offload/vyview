const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

test('containers view maps networks and opens container details', async ({ page }) => {
  await page.goto('/containers')
  const nav = page.getByRole('navigation', { name: 'Main navigation' })
  await expect(nav.getByRole('link', { name: 'containers' })).toHaveAttribute('aria-current', 'page')

  const map = page.getByRole('group', { name: 'Container map' })
  await expect(map).toBeVisible()
  await expect(map.locator('.cmap-container')).toHaveCount(5)
  await expect(map.locator('.cmap-container.status-critical')).toHaveCount(1)
  await expect(map.locator('.cmap-container.status-warning')).toHaveCount(1)

  await map.getByRole('link', { name: /^speedtest:/ }).click()
  await expect(page.getByRole('heading', { name: 'speedtest · details' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Record list' }).getByRole('row', { name: /speedtest/ })).toContainText('Exited (1)')

  for (const label of ['Start', 'Stop', 'Restart', 'Remove']) {
    await expect(page.getByRole('button', { name: label, exact: true })).toHaveCount(0)
  }
  const { violations } = await new AxeBuilder({ page }).analyze()
  expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
})

test('containers view stays inside the mobile viewport and handles an unavailable source', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/containers?scoutTheme=light')
  await expect(page.getByRole('group', { name: 'Container map' })).toBeAttached()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)

  await page.goto('/containers?scenario=unavailable')
  await expect(page.locator('.page-heading .source')).toContainText('Podman not answering')
  await expect(page.locator('svg.cmap')).toHaveCount(0)
})
