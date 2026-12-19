const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

const providerLinks = [
  ['Speedtest by Ookla', 'https://www.speedtest.net/'],
  ['FAST.com (Netflix)', 'https://fast.com/'],
  ['HowFastly (Fastly Compute)', 'https://speed.edgecompute.app/'],
  ['Apple Network Quality', 'https://developer.apple.com/videos/play/wwdc2021/10239/?time=178'],
  ['M-Lab Speed Test (NDT)', 'https://speed.measurementlab.net/'],
  ['Cloudflare Speed Test', 'https://speed.cloudflare.com/'],
]

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`WAN bandwidth tab lists every provider at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport)
    await page.goto('/internet?scenario=normal&scoutTheme=light')
    if (viewport.width < 640) {
      await page.getByText('View: wan', { exact: true }).click()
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
    const rows = table.locator('tbody tr')
    await expect(rows).toHaveCount(6)
    if (viewport.width < 640) {
      await expect(table.getByRole('columnheader')).toHaveText(['Provider', 'Download', 'Upload'])
      await expect(rows.nth(0)).toContainText('918 Mb/s')
      const results = await new AxeBuilder({ page }).include('#wan-bandwidth').analyze()
      expect(results.violations).toEqual([])
      return
    }
    await expect(table.getByRole('columnheader')).toHaveText([
      'Provider', 'Download', 'Upload', 'Ping', 'Jitter', 'Last test', 'Next test', 'Run', 'History',
    ])
    for (const [index, [name, href]] of providerLinks.entries()) {
      const link = rows.nth(index).getByRole('rowheader').getByRole('link', { name, exact: true })
      await expect(link).toHaveAttribute('href', href)
      await expect(link).toHaveAttribute('target', '_blank')
      await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    }
    for (const [index, [name]] of providerLinks.entries()) {
      const run = rows.nth(index).getByRole('cell').nth(6).getByRole('button', { name: `Run now ${name}`, exact: true })
      await expect(run).toBeVisible()
      if (index === 4) await expect(run).toBeDisabled()
      else await expect(run).toBeEnabled()
    }
    await expect(rows.nth(4).getByRole('cell').nth(6)).toContainText('Available 15:20 UTC')
    await expect(table.locator('.status-icon')).toHaveCount(0)
    for (const label of ['Complete', 'Partial', 'Pending', 'Scheduled', 'Failed']) {
      await expect(table.getByText(label, { exact: true })).toHaveCount(0)
    }
    await expect(page.getByText('Run now starts that test on the router immediately', { exact: false })).toBeVisible()
    await expect(rows.nth(3)).not.toContainText('networkQuality in Terminal')
    await expect(rows.nth(0)).toContainText('918 Mb/s')
    await expect(rows.nth(0)).toContainText('0.350 ms')
    await expect(rows.nth(0).getByRole('cell').nth(4)).toHaveText('09:00 UTC')
    await expect(rows.nth(0).getByRole('cell').nth(5)).toHaveText('in 0:42:00')
    await expect(rows.nth(1).getByRole('cell').nth(1)).toHaveText('—')
    await expect(rows.nth(5)).toContainText('local byte budget')
    await expect(table.locator('svg.btop-spark')).toHaveCount(6)
    await expect(rows.nth(0).locator('svg.btop-spark')).toHaveAccessibleName('Speedtest by Ookla bandwidth history, 48 runs')
    await expect(page.getByText('Run at 14:00 UTC')).toBeVisible()
    await expect(page.locator('#wan-vitals, vy-chart')).toHaveCount(0)

    const results = await new AxeBuilder({ page }).include('#wan-bandwidth').analyze()
    expect(results.violations).toEqual([])
  })
}

const bandwidthColumns = ['Provider', 'Download', 'Upload', 'Ping', 'Jitter', 'Last test', 'Next test', 'Run', 'History']

test('provider column hugs the provider names instead of leaving a gap before Download', async ({ page }) => {
  for (const width of [1600, 1100]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/internet?tab=bandwidth&scenario=normal')
    const geometry = await page.locator('#wan-bandwidth table').evaluate((table) => {
      const names = Array.from(table.querySelectorAll('tbody .bw-name'), (el) => el.getBoundingClientRect().right)
      return {
        nameRight: Math.max(...names),
        downloadLeft: table.querySelectorAll('thead th')[1].getBoundingClientRect().left,
        nameLines: Math.max(...Array.from(table.querySelectorAll('tbody .bw-name'), (el) => el.getClientRects().length)),
      }
    })
    expect(geometry.downloadLeft - geometry.nameRight).toBeLessThan(48)
    if (width === 1600) expect(geometry.nameLines).toBe(1)
  }
})

test('narrow screens drop bandwidth columns from the right and always keep Download and Upload', async ({ page }) => {
  // The sidebar collapses below 700px, so the table can widen as the viewport narrows;
  // compare column counts against the table's own width, not the viewport's.
  const fits = []
  let previous = bandwidthColumns.length
  for (const width of [1600, 1280, 1100, 960, 820, 700, 560, 390]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/internet?tab=bandwidth&scenario=normal')
    const wrap = page.getByRole('region', { name: 'Provider results' })
    const visible = await wrap.getByRole('columnheader').allTextContents()
    expect(visible.map((text) => text.trim()), `${width}px`).toEqual(bandwidthColumns.slice(0, visible.length))
    expect(visible.length).toBeGreaterThanOrEqual(3)
    fits.push({ width: await wrap.evaluate((el) => el.clientWidth), columns: visible.length })
    previous = visible.length
    for (const row of await wrap.locator('tbody tr').all()) {
      await expect(row.getByRole('cell')).toHaveCount(visible.length - 1)
    }
    const fit = await wrap.evaluate((el) => el.scrollWidth - el.clientWidth)
    expect(fit, `${width}px overflow`).toBeLessThanOrEqual(1)
  }
  expect(previous).toBe(3)
  fits.sort((a, b) => b.width - a.width)
  for (let i = 1; i < fits.length; i++) {
    expect(fits[i].columns, `${fits[i].width}px table`).toBeLessThanOrEqual(fits[i - 1].columns)
  }

  await page.setViewportSize({ width: 1600, height: 900 })
  await expect(page.getByRole('region', { name: 'Provider results' }).getByRole('columnheader')).toHaveCount(bandwidthColumns.length)
})

test('WAN bandwidth tab shows failed and unavailable scenarios', async ({ page }) => {
  await page.goto('/internet?tab=bandwidth&scenario=warning')
  const failed = page.locator('tbody tr', { hasText: 'Waveform Bufferbloat Test' })
  await expect(failed.getByRole('link')).toHaveAttribute('href', 'https://www.waveform.com/tools/bufferbloat')
  await expect(failed).toContainText('maximum total payload bytes reached · 1.40 GiB transferred · last result 13:00 UTC')
  await expect(failed.getByRole('cell').nth(0)).toHaveText('934 Mb/s')
  await expect(failed.getByRole('cell').nth(1)).toHaveText('897 Mb/s')
  await expect(failed.locator('svg.btop-spark')).toHaveCount(1)

  await page.goto('/internet?tab=bandwidth&scenario=unavailable')
  await expect(page.getByText('This fixture source is unavailable.')).toBeVisible()
  await expect(page.locator('svg.btop-spark')).toHaveCount(0)
})

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test(`provider status detail wraps without widening the table at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport)
    await page.goto('/internet?scenario=normal')
    if (viewport.width < 640) {
      await page.getByText('View: wan', { exact: true }).click()
    }
    const subpages = page.getByRole('navigation', { name: 'Section views' })
    await subpages.getByRole('link', { name: 'Bandwidth', exact: true }).click()

    const table = page.locator('#wan-bandwidth table')
    const detail = page.locator('#wan-bandwidth .bw-detail').nth(5)
    const before = await table.evaluate((el) => ({
      width: el.getBoundingClientRect().width,
      providerColumn: el.querySelector('tbody th').getBoundingClientRect().width,
    }))

    await detail.evaluate((el) => {
      el.textContent = 'cloudflare run ended with stop reason rate limited · 15.1 MiB transferred'
    })

    const after = await table.evaluate((el) => ({
      width: el.getBoundingClientRect().width,
      providerColumn: el.querySelector('tbody th').getBoundingClientRect().width,
    }))
    const wrappedLines = await detail.evaluate((el) => {
      const range = document.createRange()
      range.selectNodeContents(el)
      return range.getClientRects().length
    })
    expect(after.width).toBe(before.width)
    expect(after.providerColumn).toBe(before.providerColumn)
    expect(wrappedLines).toBeGreaterThan(1)
  })
}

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

test('Run now asks vyview to start that provider and reports refusals', async ({ page }) => {
  const requests = []
  let reply = { status: 202, body: { provider: 'cloudflare', status: 'started' } }
  await page.route('**/api/speedtest/run', async (route) => {
    const request = route.request()
    requests.push({ method: request.method(), headers: request.headers(), body: request.postDataJSON() })
    await route.fulfill({ status: reply.status, contentType: 'application/json', body: JSON.stringify(reply.body) })
  })
  await page.goto('/internet?tab=bandwidth&scenario=normal')
  const status = page.locator('[data-speedtest-status]')
  const run = page.getByRole('button', { name: 'Run now Cloudflare Speed Test', exact: true })
  const font = (el) => { const s = getComputedStyle(el); return `${s.fontSize} ${s.fontWeight}` }
  expect(await run.evaluate(font)).toBe(await page.locator('.rail nav .nav-sub a:not([aria-current])').first().evaluate(font))
  const ready = page.locator('button[data-speedtest-run]:enabled')
  const readyCount = await ready.count()
  await run.click()
  await expect(status).toHaveText('Cloudflare Speed Test is measuring now. Results appear here when it finishes.')
  const measuring = page.getByRole('button', { name: 'Measuring Cloudflare Speed Test', exact: true })
  await expect(measuring).toBeDisabled()
  await expect(ready).toHaveCount(0)
  const busy = page.getByRole('button', { name: /^Another test is running / })
  await expect(busy).toHaveCount(readyCount - 1)
  for (const button of await busy.all()) await expect(button).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Another test is running Speedtest by Ookla', exact: true })).toBeVisible()
  await expect(page.locator('#wan-bandwidth .bw-run-note', { hasText: 'Another test is running' })).toHaveCount(0)
  expect(requests).toHaveLength(1)
  expect(requests[0].method).toBe('POST')
  expect(requests[0].body).toEqual({ provider: 'cloudflare' })
  expect(requests[0].headers['x-vyview-action']).toBe('speedtest')
  expect(requests[0].headers['content-type']).toBe('application/json')

  reply = { status: 409, body: { error: 'Another speed test is running. Try again when it ends.' } }
  await page.reload()
  const ookla = page.getByRole('button', { name: 'Run now Speedtest by Ookla', exact: true })
  await ookla.click()
  await expect(status).toHaveText('Another speed test is running. Try again when it ends.')
  await expect(ookla).toBeEnabled()
  await expect(ready).toHaveCount(readyCount)
  await expect(page.getByRole('button', { name: /^Another test is running / })).toHaveCount(0)
  expect(requests[1].body).toEqual({ provider: 'ookla' })
})

test('provider switches lead each row and save through the provider endpoint', async ({ page }) => {
  const requests = []
  let reply = { status: 200, body: { provider: 'fast', enabled: false } }
  await page.route('**/api/speedtest/providers', async (route) => {
    const request = route.request()
    requests.push({ headers: request.headers(), body: request.postDataJSON() })
    await route.fulfill({ status: reply.status, contentType: 'application/json', body: JSON.stringify(reply.body) })
  })
  await page.goto('/internet?tab=bandwidth&scenario=normal')
  const rows = page.getByRole('region', { name: 'Provider results' }).locator('tbody tr')
  for (const [index, [name]] of providerLinks.entries()) {
    const toggle = rows.nth(index).getByRole('rowheader').getByRole('switch', { name: `Scheduled tests ${name}`, exact: true })
    await expect(toggle).toBeChecked()
    // The switch is the first control in the row, before the provider link.
    expect(await rows.nth(index).getByRole('rowheader').locator('button, a').first().getAttribute('data-speedtest-switch')).not.toBeNull()
  }
  const fast = page.getByRole('switch', { name: 'Scheduled tests FAST.com (Netflix)', exact: true })
  const status = page.locator('[data-speedtest-status]')
  await fast.click()
  await expect(fast).not.toBeChecked()
  await expect(fast.locator('use')).toHaveAttribute('href', '#icon-toggle-off')
  await expect(rows.nth(1)).toHaveClass(/bw-row-off/)
  await expect(status).toHaveText('FAST.com (Netflix) is switched off and will not run on schedule.')
  expect(requests).toHaveLength(1)
  expect(requests[0].body).toEqual({ provider: 'fast', enabled: false })
  expect(requests[0].headers['x-vyview-action']).toBe('speedtest')
  expect(requests[0].headers['content-type']).toBe('application/json')

  reply = { status: 500, body: { error: 'Unable to save the provider switch.' } }
  const ookla = page.getByRole('switch', { name: 'Scheduled tests Speedtest by Ookla', exact: true })
  await ookla.click()
  await expect(status).toHaveText('Unable to save the provider switch.')
  await expect(ookla).toBeChecked()
  await expect(ookla.locator('use')).toHaveAttribute('href', '#icon-toggle-on')
  expect(requests[1].body).toEqual({ provider: 'ookla', enabled: false })

  await page.emulateMedia({ colorScheme: 'light' })
  const box = await ookla.boundingBox()
  expect(box.width).toBeGreaterThanOrEqual(28)
  const results = await new AxeBuilder({ page }).include('#wan-bandwidth').analyze()
  expect(results.violations).toEqual([])
})

test('WAN throughput chart hides individual test dots beyond 24h while keeping stats and tooltips', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const t0 = Math.floor(Date.now() / 1000) - 7200
  const windowByRange = { '24h': 86400, '7d': 7 * 86400, '30d': 30 * 86400, '90d': 90 * 86400 }
  await page.route('**/api/series?*', (route) => {
    const url = new URL(route.request().url())
    const range = url.searchParams.get('range') || '24h'
    route.fulfill({
      json: {
        metric: 'wan:speedtest',
        range,
        unit: 'bps',
        mode: 'speed',
        windowSec: windowByRange[range] || 86400,
        timestamps: [t0, t0 + 3600, t0 + 7200],
        values: [
          [2.8e9, 3.0e9, 3.1e9], [2.4e9, 2.6e9, 2.7e9], [5, 5.5, 6], [2, 8, 4],
          [5.4e9, null, 5.2e9], [4.6e9, null, 4.5e9], [5, null, 7], [2, null, 4],
          [null, 4.9e9, null], [null, 4.1e9, null], [null, 6, null], [null, 8, null],
        ],
        series: [
          { label: 'Download average', color: '--chart-rx', unit: 'bps', headline: true },
          { label: 'Upload average', color: '--chart-tx', unit: 'bps', headline: true },
          { label: 'Ping average', color: '--chart-10', unit: 'ms', scale: 'ms', headline: true },
          { label: 'Jitter average', color: '--chart-11', unit: 'ms', scale: 'ms', headline: true },
          { label: 'ookla download', color: '--chart-1', unit: 'bps', style: 'markers', legend: 'ookla' },
          { label: 'ookla upload', color: '--chart-1', unit: 'bps', style: 'markers', legend: 'ookla' },
          { label: 'ookla ping', color: '--chart-1', unit: 'ms', scale: 'ms', style: 'markers', legend: 'ookla' },
          { label: 'ookla jitter', color: '--chart-1', unit: 'ms', scale: 'ms', style: 'markers', legend: 'ookla' },
          { label: 'fast download', color: '--chart-2', unit: 'bps', style: 'markers', legend: 'fast' },
          { label: 'fast upload', color: '--chart-2', unit: 'bps', style: 'markers', legend: 'fast' },
          { label: 'fast ping', color: '--chart-2', unit: 'ms', scale: 'ms', style: 'markers', legend: 'fast' },
          { label: 'fast jitter', color: '--chart-2', unit: 'ms', scale: 'ms', style: 'markers', legend: 'fast' },
        ],
      },
    })
  })

  const probeDots = async (range) => {
    await page.goto(`/test/wan-bandwidth?tab=bandwidth&range=${range}`)
    const chart = page.locator('#bandwidth-chart')
    await expect(chart.locator('.vy-stat-note').nth(0)).toContainText('best 5.40 Gb/s · ookla')
    await expect(chart.locator('.vy-stat-note').nth(1)).toContainText('best 4.60 Gb/s · ookla')
    const result = await chart.evaluate(async (el) => {
      const u = el._uplot
      const markerShows = el._markers.map((isMarker, i) => (isMarker ? u.series[i + 1].show : null)).filter((v) => v !== null)
      const draw = async () => {
        u.setData(el._data)
        await new Promise(requestAnimationFrame)
        return u.ctx.canvas.toDataURL()
      }
      const before = await draw()
      const idx = el._data[5].findIndex((v) => v != null)
      const saved = el._data[5][idx]
      el._data[5][idx] = 1.2e9
      const after = await draw()
      el._data[5][idx] = saved
      await draw()
      return {
        markerShows,
        maxY: u.scales.y.max,
        providerDotsChangePlot: before !== after,
      }
    })
    return result
  }

  const day = await probeDots('24h')
  expect(day.markerShows).toEqual([true, true, true, true])
  expect(day.maxY).toBe(6e9)
  expect(day.providerDotsChangePlot).toBe(true)

  for (const range of ['7d', '30d', '90d']) {
    const wide = await probeDots(range)
    expect(wide.markerShows, range).toEqual([false, false, false, false])
    expect(wide.maxY, range).toBe(4e9)
    expect(wide.providerDotsChangePlot, range).toBe(false)
  }

  // Hover tooltip still names the provider test on 90d even without dots.
  const chart = page.locator('#bandwidth-chart')
  const over = chart.locator('.u-over')
  await over.scrollIntoViewIfNeeded()
  const box = await over.boundingBox()
  await page.mouse.move(box.x + box.width - 10, box.y + box.height / 2)
  await expect(chart.locator('.vy-chart-tip')).toContainText('ookla test: 5.40 Gb/s down · 4.60 Gb/s up')
})
