const { test, expect } = require('@playwright/test')
const AxeBuilder = require('@axe-core/playwright').default
const path = require('node:path')
const { pathToFileURL } = require('node:url')

const galleryPath = path.resolve(__dirname, '../..', process.env.ICON_GALLERY_FILE || 'dist/icon-comparison.html')
const url = pathToFileURL(galleryPath).href
test.beforeEach(async ({ page }) => {
  await page.goto(url)
  await expect(page.getByRole('status').first()).toContainText('260 of 260 semantic slots')
})

test('all semantic slots have every selected library column and authentic offline images load', async ({ page }) => {
  const requests = []
  page.on('request', (request) => { if (/^https?:/.test(request.url())) requests.push(request.url()) })
  await page.reload()
  await expect(page.locator('tr[data-slot]')).toHaveCount(260)
  const libraryCount = await page.locator('#libraries input').count()
  await expect(page.locator('tr[data-slot] td')).toHaveCount(260 * libraryCount)
  const errors = await page.evaluate(async () => {
    const failed = []
    await Promise.all([...document.images].map(async (image) => {
      try { await image.decode() } catch { failed.push(image.closest('tr').dataset.slot) }
    }))
    return failed
  })
  expect(errors).toEqual([])
  expect(requests).toEqual([])
  await expect(page.locator('#pro-notice')).toContainText(
    process.env.ICON_GALLERY_FILE ? 'community page intentionally excludes' : 'Font Awesome Pro is pending',
  )
  if (process.env.ICON_GALLERY_FILE) {
    await expect(page.locator('[data-library="fontawesome"]')).toHaveCount(0)
  } else {
    await expect(page.locator('[data-library="fontawesome"] img')).toHaveCount(0)
  }
  await page.screenshot({ path: 'dist/icon-comparison-desktop.png' })
})

test('search, category, coverage, library visibility and display controls work', async ({ page }) => {
  await page.getByRole('searchbox').fill('port-sfp')
  await expect(page.locator('tr[data-slot]:visible')).toHaveCount(1)
  await page.getByRole('searchbox').fill('no-such-slot-xyz')
  await expect(page.getByRole('heading', { name: 'No matching slots' })).toBeVisible()
  await page.getByRole('button', { name: 'Reset filters' }).click()
  await page.getByLabel('Category', { exact: true }).selectOption({ label: 'J. Configuration, Events & Diagnostics' })
  await expect(page.locator('tr[data-slot]:visible')).toHaveCount(22)
  await page.getByRole('group', { name: 'Libraries to compare' }).getByLabel('Radix Icons', { exact: true }).uncheck()
  const libraries = await page.locator('#libraries input').count()
  await expect(page.locator('tr[data-slot="icon-diff"] td:visible')).toHaveCount(libraries - 1)
  await page.getByLabel('Display size').selectOption('16')
  expect(await page.locator('.sample img').first().evaluate((image) => getComputedStyle(image).width)).toBe('16px')
  await page.getByLabel('Surface').selectOption('light')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
  await page.getByLabel('Show', { exact: true }).selectOption('unmapped')
  await expect(page.locator('tr[data-slot]:visible')).not.toHaveCount(0)
  await page.getByRole('button', { name: 'Reset filters' }).click()
  for (const checkbox of await page.getByRole('group', { name: 'Libraries to compare' }).getByRole('checkbox').all()) await checkbox.uncheck()
  await expect(page.getByRole('heading', { name: 'No matching slots' })).toBeVisible()
  await page.getByRole('button', { name: 'Reset filters' }).click()
  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Download candidate mappings (JSON)' }).click()
  const item = await download
  expect(item.suggestedFilename()).toBe('vyview-icon-candidates.json')
})

test('mobile keeps overflow inside the matrix and all controls remain labelled', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByRole('searchbox').fill('icon-router')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  const matrix = page.getByRole('region', { name: 'Scrollable icon comparison' })
  expect(await matrix.evaluate((node) => node.scrollWidth > node.clientWidth)).toBe(true)
  await page.screenshot({ path: 'dist/icon-comparison-mobile.png', fullPage: true })
  if (process.env.ICON_GALLERY_FILE) {
    await expect(page.locator('#pro-notice')).toContainText('community page intentionally excludes')
  } else {
    await page.getByRole('link', { name: 'Access instructions' }).click()
    await expect(page.locator('#access')).toHaveAttribute('open', '')
  }
})

test('dark and light comparisons have no serious accessibility violations', async ({ page }) => {
  await page.getByLabel('Category', { exact: true }).selectOption({ label: 'A. Navigation & Page Identity' })
  for (const theme of ['dark', 'light']) {
    await page.getByLabel('Surface').selectOption(theme)
    const { violations } = await new AxeBuilder({ page }).analyze()
    expect(violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
  }
})
