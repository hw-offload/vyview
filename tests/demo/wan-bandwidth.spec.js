const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`WAN bandwidth tab lists every provider at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport)
    await page.goto('/internet?scenario=normal&scoutTheme=light')
    if (viewport.width < 640) {
      await page.getByText('View: Vitals', { exact: true }).click()
    } else {
      await expect(page.getByRole('main').getByRole('navigation', { name: 'Section views' })).toHaveCount(0)
    }
    const subpages = page.getByRole('navigation', { name: 'Section views' })
    await subpages.getByRole('link', { name: 'Bandwidth', exact: true }).click()
    await expect(page).toHaveURL(/tab=bandwidth/)
    await expect(page).toHaveURL(/scoutTheme=light/)
    if (viewport.width < 640) {
      await expect(page.getByText('View: Bandwidth', { exact: true })).toBeVisible()
    } else {
      await expect(page.locator('.rail').getByRole('link', { name: 'Bandwidth', exact: true })).toHaveAttribute('aria-current', 'page')
    }

    const table = page.getByRole('region', { name: 'Provider results' })
    for (const name of ['Download', 'Upload', 'Ping', 'Jitter', 'Last test', 'Next test', 'History']) {
      await expect(table.getByRole('columnheader', { name })).toBeVisible()
    }
    const rows = table.locator('tbody tr')
    await expect(rows).toHaveCount(6)
    await expect(rows.locator('.bw-name')).toHaveText(['ookla', 'fast', 'mlab', 'cloudflare', 'fastly', 'waveform'])
    await expect(rows.nth(0).getByRole('rowheader')).toContainText('ookla')
    await expect(rows.nth(0)).toContainText('918 Mb/s')
    await expect(rows.nth(0)).toContainText('0.350 ms')
    await expect(rows.nth(0).getByRole('cell').nth(4)).toHaveText('09:00 UTC')
    await expect(rows.nth(0).getByRole('cell').nth(5)).toHaveText('in 0:42:00')
    await expect(rows.nth(1).getByRole('rowheader')).toContainText('fast')
    await expect(rows.nth(1).getByRole('cell').nth(1)).toHaveText('—')
    await expect(rows.nth(3)).toContainText('Partial')
    await expect(rows.nth(3)).toContainText('local byte budget')
    await expect(table.locator('svg.btop-spark')).toHaveCount(6)
    await expect(rows.nth(0).locator('svg.btop-spark')).toHaveAccessibleName('ookla bandwidth history, 48 runs')
    await expect(page.getByText('Run at 14:00 UTC')).toBeVisible()
    await expect(page.locator('#wan-vitals, vy-chart')).toHaveCount(0)

    const results = await new AxeBuilder({ page }).include('#wan-bandwidth').analyze()
    expect(results.violations).toEqual([])
  })
}

test('WAN bandwidth tab shows failed and unavailable scenarios', async ({ page }) => {
  await page.goto('/internet?tab=bandwidth&scenario=warning')
  const failed = page.locator('tbody tr', { hasText: 'waveform' })
  await expect(failed).toContainText('Failed')
  await expect(failed).toContainText('maximum total payload bytes reached · 1.40 GiB transferred · last result 13:00 UTC')
  await expect(failed.getByRole('cell').nth(0)).toHaveText('934 Mb/s')
  await expect(failed.getByRole('cell').nth(1)).toHaveText('897 Mb/s')
  await expect(failed.locator('svg.btop-spark')).toHaveCount(1)

  await page.goto('/internet?tab=bandwidth&scenario=unavailable')
  await expect(page.getByText('This fixture source is unavailable.')).toBeVisible()
  await expect(page.locator('svg.btop-spark')).toHaveCount(0)
})

test('WAN bandwidth countdown to the next test ticks every second', async ({ page }) => {
  await page.clock.install({ time: new Date('2029-12-31T23:59:00Z') })
  await page.clock.pauseAt(new Date('2030-01-01T00:00:00Z'))
  await page.route('**/internet?tab=bandwidth*', async (route) => {
    const response = await route.fetch()
    const body = (await response.text()).replace('in 0:42:00', '<time datetime="2030-01-01T01:02:03Z" data-countdown>in 0:42:00</time>')
    await route.fulfill({ response, body })
  })
  await page.goto('/internet?tab=bandwidth&scenario=normal')
  const next = page.locator('time[data-countdown]')
  await expect(next).toHaveText('in 1:02:03')
  await page.clock.runFor(2000)
  await expect(next).toHaveText('in 1:02:01')
  await page.clock.runFor(3600 * 1000)
  await expect(next).toHaveText('in 2:01')
  await page.clock.runFor(130 * 1000)
  await expect(next).toHaveText('due now')
})
