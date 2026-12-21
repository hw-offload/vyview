const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default

const viewBox = map => map.evaluate(svg => svg.getAttribute('viewBox'))

test('top talkers shows the live Sankey and biggest flows above the records', async ({ page }) => {
  await page.goto('/clients')
  const sankey = page.getByRole('img', { name: 'Top talkers → top destinations' })
  await expect(sankey).toBeVisible()
  await expect(sankey.locator('.sankey-link')).not.toHaveCount(0)
  await expect(sankey.getByText('laptop-01', { exact: true })).toBeVisible()
  await expect(sankey.getByText('203.0.113.80:443', { exact: true })).toBeVisible()
  await expect(sankey.getByText('198.51.100.77 (inbound)', { exact: true })).toBeVisible()
  // Live only: no time-window switch on the Sankey.
  await expect(page.locator('.traffic-band').getByRole('link', { name: /^(10m|1h|24h)$/ })).toHaveCount(0)

  const flows = page.getByRole('region', { name: 'Biggest active flows' })
  await expect(flows.locator('tbody tr')).toHaveCount(9)
  await expect(flows.locator('tbody tr').first()).toContainText('203.0.113.80')
  await expect(page.getByText(/Built from 9 of 4.210 active flows/)).toBeVisible()

  // Placement: summary cards, then the traffic band, then the records. No map on this tab.
  const order = await page.evaluate(() => {
    const at = el => el ? el.getBoundingClientRect().top : NaN
    return [at(document.querySelector('.kpi-grid')), at(document.querySelector('.traffic-band')), at(document.querySelector('[aria-label="Record list"]'))]
  })
  expect(order[0]).toBeLessThan(order[1])
  expect(order[1]).toBeLessThan(order[2])
  await expect(page.locator('[data-netmap]')).toHaveCount(0)

  const { violations } = await new AxeBuilder({ page }).include('.traffic-band').analyze()
  expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
})

test('host map tab draws hosts by segment with flow arrows instead of records', async ({ page }) => {
  await page.goto('/clients?tab=map')
  const map = page.getByRole('group', { name: 'Host map' })
  await expect(map).toBeVisible()
  await expect(page.locator('#firewall-rules')).toHaveCount(0)
  await expect(page.locator('.traffic-band')).toHaveCount(0)

  await expect(map.locator('.netmap-ring')).toHaveCount(0)
  await expect(map.locator('.netmap-seg-label', { hasText: /^eth1$/ })).toHaveCount(1)
  await expect(map.locator('.netmap-seg-label', { hasText: /^via wg-branch$/ })).toHaveCount(1)
  await expect(map.locator('.netmap-self')).toHaveCount(1)
  await expect(map.locator('.netmap-multicast')).toHaveCount(1)
  await expect(map.locator('.netmap-flow')).not.toHaveCount(0)
  await expect(map.getByRole('button', { name: 'laptop-01 10.10.0.21' })).toBeVisible()
  await expect(map.getByRole('button', { name: /^vyos-self/ })).toHaveCount(0)

  // Hosts sit between the router on the left and the gateway on the right.
  const x = async name => (await map.getByRole('button', { name }).boundingBox()).x
  const self = await x(/^vyos /)
  const laptop = await x('laptop-01 10.10.0.21')
  const gateway = await x(/^isp-modem /)
  expect(self).toBeLessThan(laptop)
  expect(laptop).toBeLessThan(gateway)
})

test('host map zooms, pans, fits, pins node details and highlights its flows', async ({ page }) => {
  await page.goto('/clients?tab=map')
  const card = page.locator('[data-netmap]')
  const map = card.locator('svg.netmap')
  await expect(card.getByRole('button', { name: 'Zoom in' })).toBeVisible()
  const fitted = await viewBox(map)

  await card.getByRole('button', { name: 'Zoom in' }).click()
  const zoomed = await viewBox(map)
  expect(zoomed).not.toBe(fitted)
  expect(Number(zoomed.split(' ')[2])).toBeLessThan(Number(fitted.split(' ')[2]))

  const box = await card.locator('.netmap-box').boundingBox()
  await page.mouse.move(box.x + 40, box.y + 40)
  await page.mouse.down()
  await page.mouse.move(box.x + 140, box.y + 90, { steps: 6 })
  await page.mouse.up()
  expect(await viewBox(map)).not.toBe(zoomed)

  await card.getByRole('button', { name: 'Fit' }).click()
  expect(await viewBox(map)).toBe(fitted)

  const node = map.getByRole('button', { name: /^10\.255\.0\.4 / })
  await node.focus()
  await page.keyboard.press('Enter')
  const detail = card.locator('[data-netmap-detail]')
  await expect(detail).toContainText('10.255.0.4')
  await expect(detail).toContainText('OSPF hops')
  await expect(detail).toContainText('AS64500')
  await expect(node).toHaveClass(/selected/)
  await page.keyboard.press('Escape')
  await expect(node).not.toHaveClass(/selected/)

  const laptop = map.getByRole('button', { name: 'laptop-01 10.10.0.21' })
  await laptop.focus()
  await page.keyboard.press('Enter')
  await expect(map).toHaveClass(/focus/)
  const lit = map.locator('.netmap-flow.hi')
  await expect(lit).toHaveCount(await map.locator('.netmap-flow[data-from="host:0:10.10.0.21"], .netmap-flow[data-to="host:0:10.10.0.21"]').count())
  await expect(map.getByRole('button', { name: /^nas-01 / })).toHaveClass(/near/)
  await page.keyboard.press('Escape')
  await expect(map).not.toHaveClass(/focus/)
  await expect(lit).toHaveCount(0)

  const { violations } = await new AxeBuilder({ page }).include('[data-netmap]').analyze()
  expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
})

test('host map and traffic band stay inside the phone viewport', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  for (const tab of ['talkers', 'map']) {
    await page.goto(`/clients?tab=${tab}&scoutTheme=light`)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  }
  await expect(page.getByRole('group', { name: 'Host map' })).toBeVisible()

  await page.goto('/clients?tab=map&scenario=unavailable')
  await expect(page.locator('[data-netmap]')).toHaveCount(0)
  await expect(page.getByText('No hosts to draw')).toBeVisible()
  await page.goto('/clients?scenario=unavailable')
  await expect(page.locator('.traffic-band')).toHaveCount(0)
})

test('live updates morph the host map in place, keeping zoom, focus and the toolbar', async ({ page }) => {
  await page.addInitScript(() => {
    window.EventSource = class {
      constructor() { this.listeners = {}; window.testStream = this }
      addEventListener(name, callback) { this.listeners[name] = callback }
      close() {}
    }
  })
  await page.route('**/assets/app.js?*', async (route) => {
    const response = await route.fetch()
    await route.fulfill({ response, body: `document.body.dataset.live = 'true';\n${await response.text()}` })
  })
  await page.goto('/clients?tab=map')
  const map = page.getByRole('group', { name: 'Host map' })
  await expect(map).toBeVisible()
  await page.getByRole('button', { name: 'Zoom in' }).click()
  const zoomed = await map.evaluate(svg => svg.getAttribute('viewBox'))
  const node = map.locator('[data-node]').nth(1)
  await node.focus()
  const id = await node.getAttribute('data-node')
  // The server sends the same map with one flow grown, as a live refresh does.
  await page.evaluate(async () => {
    window.testMap = document.querySelector('svg.netmap')
    const html = await (await fetch(location.href)).text()
    const next = new DOMParser().parseFromString(html, 'text/html').getElementById('main')
    const flow = next.querySelector('.netmap-flow')
    flow.setAttribute('stroke-width', '7.5')
    window.testFlow = flow.dataset.from + '>' + flow.dataset.to
    window.testStream.listeners.patch({ data: JSON.stringify({ html: next.innerHTML }) })
  })
  expect(await page.evaluate(() => window.testMap === document.querySelector('svg.netmap'))).toBe(true)
  expect(await map.evaluate(svg => svg.getAttribute('viewBox'))).toBe(zoomed)
  await expect(map.locator(`[data-node="${id}"]`)).toBeFocused()
  await expect(page.locator('.netmap-tools')).toBeVisible()
  expect(await page.evaluate(() => {
    const [from, to] = window.testFlow.split('>')
    return document.querySelector(`.netmap-flow[data-from="${from}"][data-to="${to}"]`).getAttribute('stroke-width')
  })).toBe('7.5')
})
