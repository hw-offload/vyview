const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

test('containers view maps networks and links each container to its page', async ({ page }) => {
  await page.goto('/containers')
  const nav = page.getByRole('navigation', { name: 'Main navigation' })
  await expect(nav.getByRole('link', { name: 'container', exact: true })).toHaveAttribute('aria-current', 'page')

  const map = page.getByRole('group', { name: 'Container map' })
  await expect(map).toBeVisible()
  await expect(map.locator('.cmap-container')).toHaveCount(5)
  await expect(map.locator('.cmap-container.status-critical')).toHaveCount(1)
  await expect(map.locator('.cmap-container.status-warning')).toHaveCount(1)

  await expect(page.getByRole('region', { name: 'Record list' }).getByRole('row', { name: /speedtest/ })).toContainText('Exited (1)')
  await map.getByRole('link', { name: /^speedtest:/ }).click()
  await expect(page).toHaveURL(/\/containers\/speedtest$/)
  await expect(page.getByRole('heading', { level: 1, name: 'speedtest' })).toBeVisible()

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

test('container page shows six read-only tabs', async ({ page }) => {
  await page.goto('/containers')
  await page.getByRole('region', { name: 'Record list' }).getByRole('link', { name: 'homeassistant' }).click()
  await expect(page).toHaveURL(/\/containers\/homeassistant$/)
  const nav = page.getByRole('navigation', { name: 'Main navigation' })
  await expect(nav.getByRole('link', { name: 'container', exact: true })).toHaveClass(/nav-section-active/)
  await expect(nav.getByRole('link', { name: 'Overview', exact: true })).toHaveAttribute('aria-current', 'page')
  for (const tab of ['Overview', 'Network', 'Storage', 'Security', 'Config', 'Logs']) {
    await expect(page.getByRole('link', { name: tab, exact: true })).toBeVisible()
  }
  const records = page.getByRole('region', { name: 'Record list' })
  await expect(records.getByRole('row', { name: /^Health/ })).toContainText('failed 3 times in a row')

  await page.getByRole('link', { name: 'Storage', exact: true }).click()
  await expect(records.getByRole('row', { name: /\/media/ })).toContainText('Read-only')

  await page.getByRole('link', { name: 'Config', exact: true }).click()
  await expect(records.getByRole('row', { name: /MQTT_PASSWORD/ })).toContainText('[REDACTED]')
  await expect(page.locator('main')).not.toContainText('SUPER-SECRET')

  await page.getByRole('link', { name: 'Logs', exact: true }).click()
  await expect(records.getByRole('row').last()).toContainText('health check')

  for (const label of ['Start', 'Stop', 'Restart', 'Remove']) {
    await expect(page.getByRole('button', { name: label, exact: true })).toHaveCount(0)
  }
  const { violations } = await new AxeBuilder({ page }).analyze()
  expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])

  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
})
