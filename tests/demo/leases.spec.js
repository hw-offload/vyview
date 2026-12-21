const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

test('leases tab lists one row per device with its addresses, pools and router advertisements', async ({ page }) => {
  await page.goto('/clients?tab=leases')
  await expect(page.getByRole('heading', { name: 'Devices' })).toBeVisible()
  await expect(page.locator('#firewall-rules')).toHaveCount(0)
  for (const card of ['DHCPv4 pools', 'IPv6 leases', 'Online now', 'Expiring within 1 h', 'MAC-based IPv6 (EUI-64)']) {
    await expect(page.locator('.kpi-grid').getByRole('heading', { name: card })).toBeVisible()
  }
  const devices = page.getByRole('region', { name: 'Devices with leases' })
  await expect(devices.locator('tbody tr')).toHaveCount(11)
  const tv = devices.locator('tbody tr', { hasText: 'tv-livingroom' })
  await expect(tv).toContainText('192.0.2.52')
  await expect(tv).toContainText('Online')
  await expect(tv.locator('.lease-tag-eui')).toHaveText('EUI-64')
  await expect(page.getByRole('heading', { name: 'DHCP pools' })).toBeVisible()
  await expect(page.getByRole('heading', { name: /br0 · LAN → SLAAC and DHCPv6 addresses/ })).toBeVisible()

  const { violations } = await new AxeBuilder({ page }).include('main').analyze()
  expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
})

test('a search with one match opens the device, with the EUI-64 advice', async ({ page }) => {
  await page.goto('/clients?tab=leases')
  await page.getByLabel('Find a device').fill('94:db:56')
  await page.getByRole('button', { name: 'Apply' }).click()
  await expect(page).toHaveURL(/q=94%3Adb%3A56/)
  const detail = page.locator('#lease-details')
  await expect(detail.getByRole('heading', { name: 'tv-livingroom' })).toBeVisible()
  await expect(detail).toContainText('IPv4 lease')
  await expect(detail.getByRole('note')).toContainText('MAC-based IPv6 address (EUI-64)')
  await expect(detail.getByRole('link', { name: 'RFC 8064' })).toHaveAttribute('href', 'https://www.rfc-editor.org/rfc/rfc8064')
  await detail.getByRole('link', { name: 'Close' }).click()
  await expect(page.locator('#lease-details')).toHaveCount(0)
})

test('filters narrow the devices and ended leases stay hidden until asked for', async ({ page }) => {
  await page.goto('/clients?tab=leases&st=idle')
  const rows = page.getByRole('region', { name: 'Devices with leases' }).locator('tbody tr')
  await expect(rows).toHaveCount(3)
  await page.goto('/clients?tab=leases&all=1')
  await expect(rows).toHaveCount(13)
  await expect(rows.filter({ hasText: 'old-laptop' })).toContainText('expired')
  await page.goto('/clients?tab=leases')
  await page.getByRole('link', { name: 'Show them' }).click()
  await expect(rows).toHaveCount(6)
  await expect(page.getByText('Showing devices with a MAC-based IPv6 address')).toBeVisible()
})

test('the Overview DHCP pools card opens the Leases tab', async ({ page }) => {
  await page.goto('/')
  await page.locator('[data-id="dhcp-pools"]').getByRole('link', { name: 'DHCP pools' }).click()
  await expect(page).toHaveURL(/\/clients\?.*tab=leases/)
  await expect(page.getByRole('heading', { name: 'Devices' })).toBeVisible()
})
