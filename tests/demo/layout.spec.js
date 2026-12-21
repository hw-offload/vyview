const { test, expect } = require('@playwright/test')

test('flat square surfaces and active indicators are consistent across views', async ({ page }) => {
  await page.goto('/')
  for (const selector of ['.vital', '.demo-badge', '.rail nav a', '.ov-verdict']) {
    await expect(page.locator(selector).first()).toHaveCSS('border-radius', '0px')
  }
  await expect(page.locator('.ov-card').first()).toHaveCSS('box-shadow', 'none')
  // The fixed verdict card is the one sunken surface: it cannot be moved.
  await expect(page.locator('.ov-verdict')).toHaveCSS('box-shadow', /inset/)
  await expect(page.locator('.rail nav .nav-active')).toHaveCSS('border-left-color', 'rgb(34, 211, 238)')
  await page.evaluate(() => document.fonts.ready)
  const expanded = await page.locator('.rail').evaluate(rail => getComputedStyle(rail).width)
  await expect(page.locator('.rail nav .nav-icon').first()).toHaveCSS('width', '32px')
  await expect(page.locator('.rail nav .nav-label').first()).toBeVisible()
  await page.getByRole('button', { name: 'Toggle sidebar' }).click()
  await expect(page.locator('html')).toHaveAttribute('data-rail', 'collapsed')
  await expect(page.locator('.rail')).toHaveCSS('width', '65px')
  await expect(page.locator('.rail nav .nav-icon').first()).toBeVisible()
  await expect(page.locator('.rail nav .nav-label').first()).toBeHidden()
  await page.keyboard.press('[')
  await expect(page.locator('html')).not.toHaveAttribute('data-rail', 'collapsed')
  await expect(page.locator('.rail')).toHaveCSS('width', expanded)
  await expect(page.locator('.rail nav .nav-label').first()).toBeVisible()

  await page.goto('/interfaces/eth0')
  for (const selector of ['.card', '.source', '.range', '.range a']) {
    await expect(page.locator(selector).first()).toHaveCSS('border-radius', '0px')
  }
  await expect(page.locator('.range a[aria-current]').first()).toHaveCSS('border-bottom-color', 'rgb(34, 211, 238)')

  await page.goto('/system?scoutTheme=light')
  for (const selector of ['.rail .nav-open > a', '.system-component']) {
    await expect(page.locator(selector).first()).toHaveCSS('border-radius', '0px')
  }
  await expect(page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'system', exact: true })).toHaveCSS('border-left-color', 'rgb(12, 107, 134)')
  await page.goto('/system/cpu?scoutTheme=light')
  await expect(page.locator('.heatmap a').first()).toHaveCSS('border-radius', '0px')
  for (const selector of ['input[type="search"]', 'select', 'button']) {
    await expect(page.getByRole('region', { name: 'CPU readings' }).locator(selector).first()).toHaveCSS('border-radius', '0px')
  }
  await page.goto('/system/memory?scoutTheme=light')
  await expect(page.locator('.meter-grid li').first()).toHaveCSS('border-radius', '0px')
  await page.goto('/topology')
  await expect(page.locator('.map-root')).toHaveCSS('border-radius', '0px')
  await expect(page.locator('.network-map a').first()).toHaveCSS('border-radius', '0px')
  await page.goto('/clients?tab=paths')
  await expect(page.locator('.visual-grid a').first()).toHaveCSS('border-radius', '0px')
})

test('Storage packs uneven evidence cards and puts Largest files last', async ({ page }) => {
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/system/storage')
    const main = page.getByRole('main')
    await expect(main.getByRole('heading', { name: 'Storage', level: 1, exact: true })).toBeVisible()
    const readings = main.getByRole('region', { name: 'Storage readings' })
    const files = main.getByRole('heading', { name: 'Largest files found' })
    await expect(files).toBeVisible()
    const [readingsBox, filesBox] = await Promise.all([
      readings.boundingBox(), main.locator('section.storage-files').boundingBox(),
    ])
    expect(filesBox.y).toBeGreaterThanOrEqual(readingsBox.y + readingsBox.height)
    expect(filesBox.width).toBeCloseTo(readingsBox.width, 0)
    const table = main.getByRole('table', { name: 'Largest files found' })
    const tableFits = await table.evaluate(element => {
      const card = element.closest('.storage-files')
      return element.getBoundingClientRect().right <= card.getBoundingClientRect().right &&
        Array.from(element.rows).every(row => Array.from(row.cells).every(cell => cell.scrollWidth <= cell.clientWidth))
    })
    expect(tableFits, `all Largest files columns fit at ${width}px`).toBe(true)

    const cards = readings.getByRole('region')
    await expect(cards).toHaveCount(5)
    const columns = await cards.evaluateAll(elements => {
      const byColumn = new Map()
      for (const card of elements) {
        const { x, y, bottom } = card.getBoundingClientRect()
        if (!byColumn.has(x)) byColumn.set(x, [])
        byColumn.get(x).push({ y, bottom })
      }
      return [...byColumn.values()]
    })
    expect(columns).toHaveLength(width === 1440 ? 2 : 1)
    for (const column of columns) {
      for (let i = 1; i < column.length; i++) {
        expect(column[i].y - column[i - 1].bottom).toBeCloseTo(8, 0)
      }
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
  }
})
