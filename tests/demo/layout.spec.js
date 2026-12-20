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
  for (const selector of ['.rail .nav-open .section-views a', 'input[type="search"]', 'select', 'button', '.heatmap a', '.meter-grid li']) {
    await expect(page.locator(selector).first()).toHaveCSS('border-radius', '0px')
  }
  await expect(page.locator('.rail .section-views a[aria-current]')).toHaveCSS('border-left-color', 'rgb(12, 107, 134)')
  await page.goto('/topology')
  await expect(page.locator('.map-root')).toHaveCSS('border-radius', '0px')
  await expect(page.locator('.network-map a').first()).toHaveCSS('border-radius', '0px')
  await page.goto('/clients?tab=paths')
  await expect(page.locator('.visual-grid a').first()).toHaveCSS('border-radius', '0px')
})
