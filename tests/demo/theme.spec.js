const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

test('default dark and selected light themes render the design-system colors', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await expect(page.locator('body')).toHaveCSS('background-color', 'rgb(11, 18, 32)')
  await expect(page.locator('.rail')).toHaveCSS('background-color', 'rgb(13, 21, 38)')
  await expect(page.locator('.ov-card').first()).toHaveCSS('background-color', 'rgb(17, 26, 46)')

  await page.getByRole('link', { name: 'settings', exact: true }).click()
  await expect(page.getByRole('combobox', { name: 'Theme', exact: true })).toHaveValue('dark')
  await page.getByRole('combobox', { name: 'Theme', exact: true }).selectOption('light')
  await expect(page).toHaveURL(/scoutTheme=light/)
  await page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'overview' }).click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
  await expect(page.locator('body')).toHaveCSS('background-color', 'rgb(247, 249, 252)')
  await expect(page.locator('.rail')).toHaveCSS('background-color', 'rgb(238, 242, 247)')
  await expect(page.locator('.ov-card').first()).toHaveCSS('background-color', 'rgb(255, 255, 255)')
  const { violations } = await new AxeBuilder({ page }).analyze()
  expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
})

test('system theme is selectable and honors the browser preference', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/settings')
  await page.getByRole('combobox', { name: 'Theme', exact: true }).selectOption('system')
  await expect(page).toHaveURL(/scoutTheme=system/)
  await expect(page.getByRole('combobox', { name: 'Theme', exact: true })).toHaveValue('system')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
})

test('theme dropdown preserves view state and works without JavaScript', async ({ browser }) => {
  const context = await browser.newContext({ javaScriptEnabled: false })
  const page = await context.newPage()
  await page.goto('/settings?range=7d&scenario=warning&scoutTheme=light')
  await expect(page.getByRole('combobox', { name: 'Theme', exact: true })).toHaveValue('light')
  await page.getByRole('combobox', { name: 'Theme', exact: true }).selectOption('dark')
  await page.getByRole('button', { name: 'Apply theme' }).click()
  await expect(page).toHaveURL(/range=7d&scenario=warning&scoutTheme=dark/)
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await context.close()
})

test('Settings shows the history file and a copyable reset command without any clear control', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await page.goto('/settings')
  const card = page.getByRole('region', { name: 'History data' })
  await expect(card).toContainText('/usr/lib/live/mount/persistence/vyview/vyview.ring')
  await expect(card).toContainText('hourly for 2 y')
  await expect(card.getByRole('heading', { name: 'Clear history' })).toBeVisible()
  const command = "sudo bash /config/user-data/vyview/install.sh --reset-data --data-dir '/usr/lib/live/mount/persistence/vyview'"
  await expect(card.locator('code', { hasText: '--reset-data' })).toHaveText(`$ ${command}`)
  await card.getByRole('button', { name: 'Copy command' }).click()
  await expect(card.getByRole('status').last()).toHaveText('Copied.')
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(command)
  await expect(card.locator('form, input, [method="post"]')).toHaveCount(0)
})

test('Settings theme dropdown fits desktop and mobile in both themes', async ({ page }, testInfo) => {
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    for (const theme of ['dark', 'light']) {
      await page.goto(`/settings?scoutTheme=${theme}`)
      await expect(page.getByRole('combobox', { name: 'Theme', exact: true })).toHaveValue(theme)
      const { violations } = await new AxeBuilder({ page }).analyze()
      expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
      await page.screenshot({ path: testInfo.outputPath(`settings-${width}-${theme}.png`), fullPage: true })
    }
  }
})

test('navigation, interface and action icons resolve to the shared SVG sprite', async ({ page }) => {
  for (const route of ['/', '/interfaces']) {
    await page.goto(route)
    const icons = await page.locator('svg use').evaluateAll((uses) => uses.map((use) => {
      const href = use.getAttribute('href')
      const symbol = document.querySelector(href)
      return { href, viewBox: symbol?.getAttribute('viewBox'), shapes: symbol?.querySelectorAll('path, circle, ellipse, rect, line, polygon, polyline').length }
    }))
    expect(icons.length).toBeGreaterThan(10)
    for (const icon of icons) {
      expect(icon.href).toMatch(/^#icon-/)
      expect(icon.viewBox).toBe('0 0 32 32')
      expect(icon.shapes).toBeGreaterThan(0)
    }
    await expect(page.locator('symbol[id^="fa-"]')).toHaveCount(0)
  }
  await expect(page.locator('.copy-icon-btn use').first()).toHaveAttribute('href', '#icon-copy')
  await expect(page.locator('.port-up use').first()).toHaveAttribute('href', '#icon-status-ok')
  await expect(page.locator('.port-down use').first()).toHaveAttribute('href', '#icon-status-critical')
})

test('every copy control is an icon-only copy button that animates on hover unless motion is reduced', async ({ page }) => {
  for (const route of ['/', '/settings', '/config?tab=set', '/interfaces']) {
    await page.goto(route)
    const buttons = await page.locator('button[data-copy], button[data-copy-target]').evaluateAll((nodes) => nodes.map((node) => ({
      cls: node.className,
      text: node.textContent.trim(),
      name: node.getAttribute('aria-label'),
      title: node.title,
      icon: node.querySelector('use')?.getAttribute('href'),
    })))
    expect(buttons.length, route).toBeGreaterThan(0)
    for (const button of buttons) expect(button, route).toMatchObject({ cls: 'copy-icon-btn', text: '', name: expect.stringMatching(/^Copy /), title: expect.stringMatching(/^Copy /), icon: '#icon-copy' })
  }

  const frames = async () => {
    await page.goto('/settings')
    const button = page.getByRole('region', { name: 'History data' }).getByRole('button', { name: 'Copy command' })
    const icon = button.locator('svg')
    await expect(icon).toHaveCSS('width', '20px')
    await button.hover()
    await page.waitForTimeout(170)
    const peak = await icon.screenshot()
    await page.waitForTimeout(800)
    return [peak, await icon.screenshot()]
  }
  const [moving, settled] = await frames()
  expect(moving.equals(settled)).toBe(false)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const [still, rest] = await frames()
  expect(still.equals(rest)).toBe(true)
})

test('semantic text and chart lines retain contrast with protanopia in both themes', async ({ page }) => {
  for (const theme of ['dark', 'light']) {
    await page.goto(`/?scoutTheme=${theme}`)
    const pairs = await page.evaluate(() => {
      const style = getComputedStyle(document.documentElement)
      const rgb = (token) => style.getPropertyValue(token).trim().slice(1).match(/../g).map((value) => {
        const c = parseInt(value, 16) / 255
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
      })
      // Machado et al. (2009), full protanopia, applied in linear RGB.
      const protanopia = (rgb) => [
        [0.152286, 1.052583, -0.204868],
        [0.114503, 0.786281, 0.099216],
        [-0.003882, -0.048116, 1.051998],
      ].map((row) => Math.max(0, Math.min(1, row.reduce((sum, value, i) => sum + value * rgb[i], 0))))
      const luminance = ([r, g, b]) => 0.2126 * r + 0.7152 * g + 0.0722 * b
      const results = []
      for (const simulate of [false, true]) {
        for (const surface of ['--bg', '--surface', '--surface-2']) {
          for (const token of ['--text', '--text-muted', '--accent', '--ok', '--warn', '--crit', '--unknown',
            ...Array.from({ length: 16 }, (_, i) => `--chart-${i + 1}`)]) {
            const colors = [rgb(token), rgb(surface)].map((c) => luminance(simulate ? protanopia(c) : c))
            results.push({
              token, surface, simulate,
              contrast: (Math.max(...colors) + 0.05) / (Math.min(...colors) + 0.05),
              minimum: token.startsWith('--chart-') ? 3 : 4.5,
            })
          }
        }
      }
      return results
    })
    for (const pair of pairs) {
      expect(pair.contrast, `${theme}: ${JSON.stringify(pair)}`).toBeGreaterThanOrEqual(pair.minimum)
    }
    await page.goto(`/interfaces/eth0?scoutTheme=${theme}`)
    await expect(page.locator('.chart-tx').first()).toHaveCSS('stroke-dasharray', 'none')
  }
})

test('status colors and TX/RX stay distinguishable under protanopia in both themes', async ({ page }) => {
  for (const theme of ['dark', 'light']) {
    await page.goto(`/?scoutTheme=${theme}`)
    const distances = await page.evaluate(() => {
      const style = getComputedStyle(document.documentElement)
      const linear = (token) => style.getPropertyValue(token).trim().slice(1).match(/../g).map((value) => {
        const c = parseInt(value, 16) / 255
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
      })
      // Machado et al. (2009), full protanopia, applied in linear RGB.
      const protanopia = (rgb) => [
        [0.152286, 1.052583, -0.204868],
        [0.114503, 0.786281, 0.099216],
        [-0.003882, -0.048116, 1.051998],
      ].map((row) => Math.max(0, Math.min(1, row.reduce((sum, value, i) => sum + value * rgb[i], 0))))
      const lab = ([r, g, b]) => {
        const xyz = [
          (0.4124564 * r + 0.3575761 * g + 0.1804375 * b) / 0.95047,
          0.2126729 * r + 0.7151522 * g + 0.072175 * b,
          (0.0193339 * r + 0.119192 * g + 0.9503041 * b) / 1.08883,
        ].map((v) => (v > 216 / 24389 ? Math.cbrt(v) : (24389 / 27 * v + 16) / 116))
        return [116 * xyz[1] - 16, 500 * (xyz[0] - xyz[1]), 200 * (xyz[1] - xyz[2])]
      }
      const rad = (deg) => deg * Math.PI / 180
      const hueAngle = (b, a) => {
        const h = Math.atan2(b, a) * 180 / Math.PI
        return h < 0 ? h + 360 : h
      }
      // CIEDE2000 (Sharma, Wu, Dalal 2005).
      const deltaE = (l1, l2) => {
        const [L1, a1, b1] = l1
        const [L2, a2, b2] = l2
        const C1 = Math.hypot(a1, b1)
        const C2 = Math.hypot(a2, b2)
        const G = 0.5 * (1 - Math.sqrt(((C1 + C2) / 2) ** 7 / (((C1 + C2) / 2) ** 7 + 25 ** 7)))
        const a1p = (1 + G) * a1
        const a2p = (1 + G) * a2
        const C1p = Math.hypot(a1p, b1)
        const C2p = Math.hypot(a2p, b2)
        const h1p = C1p === 0 ? 0 : hueAngle(b1, a1p)
        const h2p = C2p === 0 ? 0 : hueAngle(b2, a2p)
        const dL = L2 - L1
        const dC = C2p - C1p
        let dh = h2p - h1p
        if (C1p * C2p === 0) dh = 0
        else if (dh > 180) dh -= 360
        else if (dh < -180) dh += 360
        const dH = 2 * Math.sqrt(C1p * C2p) * Math.sin(rad(dh / 2))
        const Lp = (L1 + L2) / 2
        const Cp = (C1p + C2p) / 2
        let hp = h1p + h2p
        if (C1p * C2p === 0) hp = h1p + h2p
        else if (Math.abs(h1p - h2p) <= 180) hp /= 2
        else hp = (hp + (hp < 360 ? 360 : -360)) / 2
        const T = 1 - 0.17 * Math.cos(rad(hp - 30)) + 0.24 * Math.cos(rad(2 * hp)) +
          0.32 * Math.cos(rad(3 * hp + 6)) - 0.2 * Math.cos(rad(4 * hp - 63))
        const dTheta = 30 * Math.exp(-(((hp - 275) / 25) ** 2))
        const Rc = 2 * Math.sqrt(Cp ** 7 / (Cp ** 7 + 25 ** 7))
        const Sl = 1 + 0.015 * (Lp - 50) ** 2 / Math.sqrt(20 + (Lp - 50) ** 2)
        const Sc = 1 + 0.045 * Cp
        const Sh = 1 + 0.015 * Cp * T
        const Rt = -Math.sin(rad(2 * dTheta)) * Rc
        return Math.sqrt((dL / Sl) ** 2 + (dC / Sc) ** 2 + (dH / Sh) ** 2 + Rt * (dC / Sc) * (dH / Sh))
      }
      const seen = (token) => lab(protanopia(linear(token)))
      const pair = (a, b) => deltaE(seen(a), seen(b))
      return {
        'ok/warn': pair('--ok', '--warn'),
        'ok/crit': pair('--ok', '--crit'),
        'warn/crit': pair('--warn', '--crit'),
        'tx/rx': pair('--chart-4', '--chart-6'),
      }
    })
    for (const [name, value] of Object.entries(distances)) {
      expect(value, `${theme}: ${name}`).toBeGreaterThanOrEqual(name === 'tx/rx' ? 25 : 12)
    }
  }
})

test('all shared chart modes use solid lines and subtle zero-baseline fills', async ({ page }) => {
  await page.goto('/')
  await page.addScriptTag({ url: '/assets/vy-chart.js' })
  const styles = await page.evaluate(async () => {
    await customElements.whenDefined('vy-chart')
    return Promise.all(['line', 'dual', 'btop', 'mirrored', 'speed'].map(async (mode) => {
      const el = document.createElement('vy-chart')
      el.dataset.unit = 'bps'
      document.querySelector('main').append(el)
      el._initChart({
        mode, unit: 'bps', timestamps: [1700000000, 1700000001, 1700000002],
        values: [[1000, null, 3000], [2000, null, 4000], [500, null, 800]],
        series: [
          { label: 'Download average', unit: 'bps', color: '--chart-15', dash: [6, 4] },
          { label: 'Upload average', unit: 'bps', color: '--chart-6', dash: [2, 3] },
          { label: 'Other', unit: 'bps', dash: [8, 3] },
        ],
      })
      await new Promise(requestAnimationFrame)
      const u = el._uplot
      return {
        mode, dash: u.series.slice(1).map((s) => s.dash),
        filled: u.series.slice(1).map((s, i) => s.fill(u, i + 1) instanceof CanvasGradient),
        baseline: u.series.slice(1).map((s, i) => s.fillTo(u, i + 1, 0, 1)),
        colors: el._colors.slice(0, 2),
        expectedColors: ['--chart-6', '--chart-4'].map((t) => getComputedStyle(document.documentElement).getPropertyValue(t).trim()),
        values: el._data.slice(1),
        gaps: u.series.slice(1).map((s) => s.spanGaps),
      }
    }))
  })
  for (const style of styles) {
    expect(style.dash, style.mode).toEqual([[], [], []])
    expect(style.filled, style.mode).toEqual([true, true, true])
    expect(style.baseline, style.mode).toEqual([0, 0, 0])
    expect(style.colors, style.mode).toEqual(style.expectedColors)
    expect(style.gaps, style.mode).toEqual([false, false, false])
    expect(style.values[0], style.mode).toEqual([1000, null, 3000])
    expect(style.values[1], style.mode).toEqual(style.mode === 'speed' ? [2000, null, 4000] : [-2000, null, -4000])
  }
})

test('live chart legends match solid directional lines', async ({ page }) => {
  await page.route('**/api/series?*', (route) => route.fulfill({
    json: {
      unit: 'bps', mode: 'dual', timestamps: [1700000000, 1700000001],
      values: [[1000, 2000], [2000, 3000]],
      series: [{ label: 'Receive' }, { label: 'Transmit' }],
    },
  }))
  await page.goto('/')
  await page.addScriptTag({ url: '/assets/vy-chart.js' })
  await page.evaluate(() => {
    const chart = document.createElement('vy-chart')
    chart.id = 'test-live-chart'
    chart.dataset.metric = 'iface:all'
    document.querySelector('main').append(chart)
  })

  const chart = page.locator('#test-live-chart')
  await expect(chart.locator('.vy-ro-item')).toHaveCount(2)
  await expect(chart.locator('.vy-ro-item').nth(0)).toContainText('Receive')
  await expect(chart.locator('.vy-ro-item').nth(1)).toContainText('Transmit')
  await expect(chart.locator('.vy-ro-dot path').nth(0)).toHaveAttribute('stroke-dasharray', 'none')
  await expect(chart.locator('.vy-ro-dot path').nth(1)).toHaveAttribute('stroke-dasharray', 'none')
  expect(await chart.evaluate((element) => element._uplot.series.slice(1).map((series) => series.dash)))
    .toEqual([[], []])
})

test('live chart shows latest value, peak, threshold and a crosshair tooltip', async ({ page }) => {
  await page.route('**/api/series?*', (route) => route.fulfill({
    json: {
      unit: '°C', mode: 'line', timestamps: [1700000000, 1700000060, 1700000120],
      values: [[61, 83.4, 72.5]],
      series: [{ label: 'Peak thermal', color: '--chart-5' }],
      thresholds: [{ value: 85, label: 'warning' }],
    },
  }))
  await page.goto('/')
  await page.addScriptTag({ url: '/assets/vy-chart.js' })
  await page.evaluate(() => {
    const chart = document.createElement('vy-chart')
    chart.id = 'test-stat-chart'
    chart.dataset.metric = 'sys:temp'
    document.querySelector('main').append(chart)
  })

  const chart = page.locator('#test-stat-chart')
  await expect(chart.locator('.vy-stat-value')).toHaveText('72.5°C')
  await expect(chart.locator('.vy-stat-note')).toContainText('peak 83.4 °C at')
  await expect(chart.locator('.vy-stat-note')).toContainText('warning 85.0 °C')
  // The threshold stays inside the y range even though every sample is below it.
  expect(await chart.evaluate((el) => el._uplot.scales.y.max)).toBeGreaterThan(85)

  const tip = chart.locator('.vy-chart-tip')
  await expect(tip).toBeHidden()
  const over = chart.locator('.u-over')
  await over.scrollIntoViewIfNeeded()
  const box = await over.boundingBox()
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
  await expect(tip).toBeVisible()
  await expect(tip).toContainText('Peak thermal: 83.4 °C')
  await page.mouse.move(box.x - 40, box.y - 40)
  await expect(tip).toBeHidden()
})

test('range charts span the whole selected range and draw nothing before the first sample', async ({ page }) => {
  const now = Math.floor(Date.now() / 1000)
  await page.route('**/api/series?*', (route) => route.fulfill({
    json: {
      unit: '%', mode: 'line', windowSec: 86400, timestamps: [now - 3600, now - 1800, now - 60],
      values: [[20, 40, 30]], series: [{ label: 'CPU', color: '--chart-1' }],
    },
  }))
  await page.goto('/')
  await page.addScriptTag({ url: '/assets/vy-chart.js' })
  await page.evaluate(() => {
    const chart = document.createElement('vy-chart')
    chart.id = 'test-range-chart'
    chart.dataset.metric = 'sys:cpu'
    chart.dataset.range = '24h'
    document.querySelector('main').append(chart)
  })
  const chart = page.locator('#test-range-chart')
  await expect(chart.locator('.vy-stat-value')).toHaveText('30.0%')
  const frame = () => chart.evaluate((el) => ({ min: el._uplot.scales.x.min, max: el._uplot.scales.x.max, ts: el._data[0].slice(), cpu: el._data[1].slice() }))

  let view = await frame()
  expect(view.max - view.min).toBeCloseTo(86400, -1)
  expect(view.max).toBeGreaterThanOrEqual(now - 60)
  // Empty padding at both ends, never an invented zero.
  expect(view.cpu).toEqual([null, 20, 40, 30, null])

  const tip = chart.locator('.vy-chart-tip')
  const over = chart.locator('.u-over')
  await over.scrollIntoViewIfNeeded()
  const box = await over.boundingBox()
  await page.mouse.move(box.x + box.width * 0.1, box.y + box.height / 2)
  await expect(tip).toBeHidden()

  // A live sample moves the window's end and keeps the full range.
  await chart.evaluate((el, ts) => el._handleTick({ ts, metrics: { 'sys:cpu': [55] } }), now + 600)
  view = await frame()
  expect(view.max).toBe(now + 600)
  expect(view.max - view.min).toBe(86400)
  expect(view.cpu).toEqual([null, 20, 40, 30, 55])
  expect(view.ts).toEqual([...view.ts].sort((a, b) => a - b))
})

test('static charts and sparklines preserve directional geometry and subtle fills', async ({ page }, testInfo) => {
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    for (const theme of ['dark', 'light']) {
      for (const route of ['/interfaces', '/interfaces/eth0']) {
        await page.goto(`${route}?scoutTheme=${theme}`)
        const traces = await page.locator('.chart-rx, .chart-tx, .btop-rx-line, .btop-tx-line, .error-chart').evaluateAll((paths) =>
          paths.map((path) => {
            const style = getComputedStyle(path)
            const mirrored = path.closest('.btop-spark') || path.closest('svg').querySelector('.chart-tx')
            const tx = path.matches('.chart-tx, .btop-tx-line')
            const center = path.closest('.btop-spark') ? 20 : 110
            const box = path.getBBox()
            return { dash: style.strokeDasharray, mirrored: Boolean(mirrored), tx, min: box.y, max: box.y + box.height, center }
          }))
        expect(traces.length, route).toBeGreaterThan(0)
        for (const trace of traces) {
          expect(trace.dash).toBe('none')
          if (trace.mirrored) {
            if (trace.tx) expect(trace.min).toBeGreaterThanOrEqual(trace.center)
            else expect(trace.max).toBeLessThanOrEqual(trace.center)
          }
        }
        const areas = await page.locator('.chart-rx-area, .chart-tx-area, .btop-rx-area, .btop-tx-area, .error-chart-area').evaluateAll((paths) =>
          paths.map((path) => ({ fill: getComputedStyle(path).fill, opacity: Number(getComputedStyle(path).fillOpacity) })))
        expect(areas.length, route).toBeGreaterThan(0)
        for (const area of areas) {
          expect(area.fill).not.toBe('none')
          expect(area.opacity).toBeGreaterThan(0)
          expect(area.opacity).toBeLessThanOrEqual(0.12)
        }
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
        await page.screenshot({ path: testInfo.outputPath(`${route.replaceAll('/', '_') || 'overview'}-${width}-${theme}.png`), fullPage: true })
      }
    }
  }
})

for (const theme of ['light', 'dark']) {
for (const width of [1440, 390]) {
test(`speed charts overlay throughput and show a jitter band at ${width}px in ${theme}`, async ({ page }, testInfo) => {
  await page.setViewportSize({ width, height: 900 })
  const t0 = 1700000000
  await page.route('**/api/series?*', (route) => route.fulfill({
    json: {
      unit: 'bps', mode: 'speed', timestamps: [t0, t0 + 3600, t0 + 7200],
      values: [
        [4e9, 4.2e9, 4.4e9], [3e9, 3.1e9, 3.2e9], [5, 5.5, 6], [2, 8, 4],
        [4e9, null, 4.6e9], [3e9, null, 3.3e9], [5, null, 7], [2, null, 4],
        [null, 4.5e9, null], [null, 3.8e9, null], [null, 6, null], [null, 8, null],
      ],
      series: [
        { label: 'Download average', color: '--chart-15', unit: 'bps', headline: true },
        { label: 'Upload average', color: '--chart-6', unit: 'bps', headline: true, dash: [6, 4] },
        { label: 'Ping average', color: '--chart-10', unit: 'ms', scale: 'ms', headline: true },
        { label: 'Jitter average', color: '--chart-11', unit: 'ms', scale: 'ms', headline: true, dash: [2, 3] },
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
  }))
  await page.goto(`/test/wan-bandwidth?tab=bandwidth&scoutTheme=${theme}`)

  const chart = page.locator('#bandwidth-chart')
  const latency = page.locator('#latency-chart')
  await expect(page.locator('vy-chart')).toHaveCount(2)
  await expect(page.getByText('Higher is better')).toBeVisible()
  await expect(page.getByText('Lower & more consistent is better')).toBeVisible()
  await expect(chart.locator('.vy-ro-item')).toHaveText(['Download average', 'Upload average'])
  await expect(latency.locator('.vy-ro-item')).toHaveText(['Ping average', 'Jitter band'])
  await expect(chart.locator('.vy-chart-readout canvas.vy-ro-mark')).toHaveCount(0)
  await expect(chart.locator('.vy-stat-value')).toHaveText(['4.40Gb/s', '3.20Gb/s'])
  await expect(latency.locator('.vy-stat-value')).toHaveText(['6.00ms', '4.00ms'])
  await expect(chart.locator('.vy-stat-note').nth(0)).toContainText('best 4.60 Gb/s · ookla')
  await expect(latency.locator('.vy-stat-note').nth(0)).toContainText('best 5.00 ms · ookla')

  const mirrored = await chart.evaluate((el) => {
    const u = el._uplot
    const styles = getComputedStyle(document.documentElement)
    return {
      zero: u.valToPos(0, 'y', true), bottom: u.bbox.top + u.bbox.height,
      dl: u.valToPos(el._data[1][2], 'y', true), ul: u.valToPos(el._data[2][2], 'y', true),
      download: el._data[3], upload: el._data[4],
      dots: u.series.filter((s) => s.width === 0).length,
      colors: el._colors.slice(0, 2),
      expectedColors: ['--chart-rx', '--chart-tx'].map((token) => styles.getPropertyValue(token).trim()),
    }
  })
  expect(mirrored.zero).toBeCloseTo(mirrored.bottom, 0)
  expect(mirrored.dl).toBeLessThan(mirrored.zero)
  expect(mirrored.ul).toBeLessThan(mirrored.zero)
  expect(mirrored.download).toEqual([4e9, null, 4.6e9])
  expect(mirrored.upload).toEqual([3e9, null, 3.3e9])
  expect(mirrored.colors).toEqual(mirrored.expectedColors)
  expect(mirrored.dots).toBe(4)
  const latencyScale = await latency.evaluate((el) => {
    const u = el._uplot
    return {
      min: u.scales.y.min, max: u.scales.y.max, units: el._units, points: el._data[3],
      zero: u.valToPos(0, 'y', true), bottom: u.bbox.top + u.bbox.height,
    }
  })
  expect(latencyScale.min).toBe(0)
  expect(latencyScale.zero).toBeCloseTo(latencyScale.bottom, 0)
  expect(latencyScale.max).toBe(60)
  expect(latencyScale.units.every((unit) => unit === 'ms')).toBe(true)
  expect(latencyScale.points).toEqual([5, null, 7])
  // Individual provider readings still appear on hover but must not affect the plot.
  const providerReadingsChangePlot = await latency.evaluate(async (el) => {
    const u = el._uplot
    const [ping, jitter] = el._data.slice(5, 7)
    const savedPing = ping[1]
    const savedJitter = jitter[1]
    const draw = async () => {
      u.setData(el._data)
      await new Promise(requestAnimationFrame)
      return u.ctx.canvas.toDataURL()
    }
    const before = await draw()
    ping[1] = 100
    jitter[1] = 12
    const after = await draw()
    ping[1] = savedPing
    jitter[1] = savedJitter
    await draw()
    return before !== after
  })
  expect(providerReadingsChangePlot).toBe(false)
  const layout = await chart.evaluate((el) => ({
    stats: el.querySelector('.vy-chart-stats').getBoundingClientRect().toJSON(),
    plot: el.querySelector('.vy-chart-canvas').getBoundingClientRect().toJSON(),
    label: el._uplot.axes[1].label,
    max: el._uplot.scales.y.max,
  }))
  if (width > 560) expect(layout.stats.right).toBeLessThan(layout.plot.left)
  else expect(layout.stats.bottom).toBeLessThan(layout.plot.top)
  expect(layout.label).toBe('Throughput')
  expect(layout.max).toBe(5e9)
  const bandwidthBox = await chart.boundingBox()
  const latencyChartBox = await latency.boundingBox()
  const tableBox = await page.getByRole('region', { name: 'Provider results' }).boundingBox()
  expect(bandwidthBox.y + bandwidthBox.height).toBeLessThan(latencyChartBox.y)
  expect(latencyChartBox.y + latencyChartBox.height).toBeLessThan(tableBox.y)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)

  const over = chart.locator('.u-over')
  await over.scrollIntoViewIfNeeded()
  const box = await over.boundingBox()
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
  const tip = chart.locator('.vy-chart-tip')
  await expect(tip).toContainText('fast test: 4.50 Gb/s down · 3.80 Gb/s up')
  await expect(tip).not.toContainText('ping')
  const latencyOver = latency.locator('.u-over')
  await latencyOver.scrollIntoViewIfNeeded()
  const latencyBox = await latencyOver.boundingBox()
  await page.mouse.move(latencyBox.x + latencyBox.width / 2, latencyBox.y + latencyBox.height / 2)
  await expect(latency.locator('.u-cursor-x')).toHaveCSS('border-right-style', 'dashed')
  await expect(latency.locator('.vy-chart-tip')).toContainText('Jitter band: ±8.00 ms')
  await expect(latency.locator('.vy-chart-tip')).toContainText('fast: 6.00 ms ping · 8.00 ms jitter')
  await page.screenshot({ path: testInfo.outputPath('bandwidth-hover.png'), fullPage: true })
  await expect(latency.locator('.vy-chart-tip')).not.toContainText('download')
  await page.mouse.move(0, 0)
  await page.screenshot({ path: testInfo.outputPath('bandwidth.png'), fullPage: true })
  const accessibility = await new AxeBuilder({ page }).include('section[aria-labelledby="speed-charts-title"]').analyze()
  expect(accessibility.violations).toEqual([])

  await page.evaluate((ts) => window.dispatchEvent(new CustomEvent('vyview:tick', {
    detail: { ts, metrics: { 'wan:speedtest': [4.5e9, 3.5e9, 0, 0] } },
  })), t0 + 10800)
  await expect(chart.locator('.vy-stat-value')).toHaveText(['4.50Gb/s', '3.50Gb/s'])
  await expect(latency.locator('.vy-stat-value')).toHaveText(['0.00ms', '0.00ms'])
  expect(await chart.evaluate((el) => el._data[1].at(-1))).toBe(4.5e9)
  expect(await chart.evaluate((el) => el._data[2].at(-1))).toBe(3.5e9)
  expect(await chart.evaluate((el) => el._meta.values[0][2])).toBe(4.4e9)

  // The upper edge of the envelope, not just the ping line, must fit.
  await page.evaluate((ts) => window.dispatchEvent(new CustomEvent('vyview:tick', {
    detail: { ts, metrics: { 'wan:speedtest': [4.5e9, 3.5e9, 55, 14] } },
  })), t0 + 10860)
  await expect.poll(() => latency.evaluate((el) => el._uplot.scales.y.max)).toBe(70)

  // Empty histories still provide separate, finite scales and no invented readings.
  await page.evaluate(() => {
    for (const chart of document.querySelectorAll('#bandwidth-chart, #latency-chart')) {
      const empty = document.createElement('vy-chart')
      empty.id = chart.id
      empty.dataset.unit = chart.dataset.unit
      chart.replaceWith(empty)
      empty._initChart({ ...chart._meta, timestamps: [], values: chart._meta.values.map(() => []) })
    }
  })
  await expect(chart.locator('.vy-stat-value')).toHaveText(['—', '—'])
  await expect(latency.locator('.vy-stat-value')).toHaveText(['—', '—'])
  for (const target of [chart, latency]) {
    expect(await target.evaluate((el) => Number.isFinite(el._uplot.scales.y.min) && Number.isFinite(el._uplot.scales.y.max))).toBe(true)
  }
})
}
}

test('live patches hide lost readings while preserving input and sidebar state', async ({ page }) => {
  await page.addInitScript(() => {
    window.EventSource = class {
      constructor() {
        this.listeners = {}
        window.testStream = this
      }
      addEventListener(name, callback) { this.listeners[name] = callback }
      close() {}
    }
  })
  await page.route('**/assets/app.js?*', async (route) => {
    const response = await route.fetch()
    await route.fulfill({ response, body: `document.body.dataset.live = 'true';\n${await response.text()}` })
  })
  await page.goto('/system/offload')
  await page.getByRole('button', { name: 'Toggle sidebar' }).click()
  const wan = page.getByRole('button', { name: 'wan', exact: true })
  await wan.click()
  await page.evaluate(() => {
    const main = document.getElementById('main')
    const sensor = document.createElement('section')
    sensor.id = 'test-power-sensor'
    sensor.textContent = 'Input power: 0 W'
    const input = document.createElement('input')
    input.id = 'test-active-filter'
    input.value = 'typing'
    main.append(input, sensor)
    window.testRestore = { html: main.innerHTML, rail: document.querySelector('.rail').outerHTML }
    input.focus()
    const next = main.cloneNode(true)
    next.querySelector('#test-power-sensor').remove()
    const rail = document.querySelector('.rail').cloneNode(true)
    rail.querySelector('[data-rail-branch="wan"]').setAttribute('aria-expanded', 'false')
    rail.querySelectorAll('a[href^="/system/offload"]').forEach(link => link.remove())
    window.testStream.listeners.patch({ data: JSON.stringify({ html: next.innerHTML, rail: rail.outerHTML }) })
  })
  await expect(page.locator('#test-power-sensor')).toHaveCount(0)
  await expect(wan).toHaveAttribute('aria-expanded', 'true')
  await expect(page.locator('.rail a[href^="/system/offload"]')).toHaveCount(0)
  await expect(page.locator('#test-active-filter')).toBeFocused()
  await expect(page.locator('#test-active-filter')).toHaveValue('typing')
  await expect(page.getByRole('button', { name: 'Toggle sidebar' })).toHaveAttribute('aria-expanded', 'false')
  await page.evaluate(() => window.testStream.listeners.patch({ data: JSON.stringify(window.testRestore) }))
  await expect(page.locator('#test-power-sensor')).toHaveText('Input power: 0 W')
  await expect(page.locator('.rail a[href="/system/offload"]')).toHaveCount(1)
})
