const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`overview is usable and accessible at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport)
    await page.goto('/')
    await expect(page.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible()
    await expect(page.locator('.demo-badge')).toBeVisible()
    await expect(page.locator('.demo-badge')).toContainText('Demo data')
    await expect(page.locator('.verdict-state')).toHaveText('Degraded')
    const clusters = page.locator('.overview-clusters')
    await expect(clusters.locator('.overview-cluster h2')).toHaveText([
      'WAN & internet', 'Interfaces & LAN', /^Network services\s*1 needs attention$/,
      'Security & firewall', /^Tunnels & routing\s*1 needs attention$/, 'System & hardware',
    ])
    await expect(page.locator('.attention-card')).toHaveText([/DHCP pools\s+91\s%/, /WireGuard\s+5\s\/\s6/])
    await expect(page.locator('.overview-health .kpi h3')).toHaveText(['CPU', 'Temperature', 'Fans', 'Power'])
    await expect(page.locator('.overview-health').getByRole('link', { name: 'CPU', exact: true })).toHaveAttribute('href', '/system')
    await expect(page.locator('.overview .port-strip .port-tile')).toHaveCount(5)
    await expect(page.locator('.overview .port-idle').first()).toContainText('No carrier')
    await expect(page.locator('.overview .port-fault')).toContainText('2 rx err')
    await expect(page.locator('#cluster-security').getByRole('link', { name: 'Conntrack', exact: true })).toHaveAttribute('href', '/conntrack')
    await expect(page.locator('#cluster-wan').getByRole('link', { name: 'WAN identity', exact: true })).toHaveAttribute('href', '/internet')
    await expect(page.locator('#cluster-wan').getByRole('link', { name: 'DHCP lease', exact: true })).toHaveAttribute('href', '/interfaces/eth0')
    await expect(page.locator('#cluster-wan .vital', { hasText: 'DHCP lease' })).toContainText('Renews in 9h')
    await expect(page.locator('#cluster-services .vital-warning')).toHaveCount(1)
    await expect(page.locator('.overview > :last-child')).toHaveClass('overview-clusters')
    await expect(clusters.locator(':scope > :last-child')).toHaveAttribute('id', 'cluster-system')
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    const results = await new AxeBuilder({ page }).analyze()
    expect(results.violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])

    if (viewport.width < 640) {
      await page.getByRole('navigation', { name: 'Page navigation' }).getByRole('link', { name: 'wan' }).click()
      await expect(page).toHaveURL(/\/internet/)
    }
  })
}

test('fixture scenarios and missing vitals are explicit', async ({ page }) => {
  await page.goto('/?scenario=normal')
  await expect(page.locator('.verdict-state')).toHaveText('Healthy')
  await expect(page.locator('.attention-card')).toHaveCount(0)
  await page.goto('/?scenario=unavailable')
  await expect(page.getByText('No current fixture sample is available.')).toBeVisible()
  await expect(page.locator('.verdict-state')).toHaveText('Unknown')
  await expect(page.locator('.overview-cluster')).toHaveCount(1)
  await expect(page.locator('#cluster-wan .vital-unknown')).toHaveCount(1)
  const results = await new AxeBuilder({ page }).analyze()
  expect(results.violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
})

test('a vital card opens its deep dive from anywhere on the card', async ({ page }) => {
  await page.goto('/')
  const card = page.locator('.vital', { has: page.getByRole('link', { name: 'Memory', exact: true }) })
  await card.scrollIntoViewIfNeeded()
  const box = await card.boundingBox()
  await page.mouse.click(box.x + box.width - 8, box.y + box.height - 8)
  await expect(page).toHaveURL(/\/system$/)
})

test('keyboard skip link and mobile navigation work', async ({ page }) => {
  await page.goto('/')
  await page.keyboard.press('Tab')
  await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/#main$/)
  await page.setViewportSize({ width: 390, height: 800 })
  await page.getByRole('navigation', { name: 'Page navigation' }).getByRole('link', { name: 'wan' }).click()
  await expect(page).toHaveURL(/\/internet/)
})
