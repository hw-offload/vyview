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
    const grid = page.locator('[data-ov-grid]')
    await expect(grid.locator('.ov-card').first()).toContainText('WAN link')
    await expect(grid.locator('.ov-card')).toHaveCount(25)
    await expect(page.locator('.attention-card')).toHaveText([/DHCP pools\s+91\s%/, /WireGuard\s+5\s\/\s6/])
    await expect(page.locator('.overview-health .kpi h3')).toHaveText(['CPU', 'Temperature', 'Fans', 'Power'])
    await expect(page.locator('.overview-health').getByRole('link', { name: 'CPU', exact: true })).toHaveAttribute('href', '/system')
    await expect(page.locator('.overview .port-strip .port-tile')).toHaveCount(5)
    await expect(page.locator('.overview .port-idle').first()).toContainText('No carrier')
    await expect(page.locator('.overview .port-fault')).toContainText('2 rx err')
    await expect(grid.getByRole('link', { name: 'Conntrack', exact: true })).toHaveAttribute('href', '/conntrack')
    await expect(grid.getByRole('link', { name: 'WAN identity', exact: true })).toHaveAttribute('href', '/internet')
    await expect(grid.getByRole('link', { name: 'DHCP lease', exact: true })).toHaveAttribute('href', '/interfaces/eth0')
    await expect(grid.locator('.vital', { hasText: 'DHCP lease' })).toContainText('Renews in 9h')
    await expect(grid.locator('.vital-warning')).toHaveCount(2)
    await expect(page.locator('.overview > :last-child')).toHaveAttribute('id', 'vitals')
    await expect(grid.locator('.ov-card').last()).toContainText('Disk')
    await expect(page.locator('[data-ov-stack]')).toBeHidden()
    if (viewport.width < 900) {
      await expect(page.getByRole('button', { name: 'Edit layout' })).toBeHidden()
      const [a, b] = await grid.locator('.ov-card').evaluateAll(els => els.slice(0, 2).map(e => e.getBoundingClientRect().left))
      expect(a).toBe(b) // one column, in grid order
    }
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
  await expect(page.locator('[data-ov-grid] .ov-card')).toHaveCount(1)
  await expect(page.locator('[data-ov-grid] .vital-unknown')).toHaveCount(1)
  await expect(page.locator('[data-ov-stack] .is-locked', { hasText: 'Memory' })).toHaveCount(1)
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

const gridCard = (page, name) => page.locator('[data-ov-grid] .ov-card', { has: page.getByRole('heading', { name, exact: true }) })
const stackCard = (page, name) => page.locator('[data-ov-stack] .ov-card', { has: page.getByRole('heading', { name, exact: true }) })
const slot = (page, col, row) => page.locator(`.ov-slot[data-col="${col}"][data-row="${row}"]`)
const position = loc => loc.evaluate(el => Array.from(el.classList).filter(c => /^ovc-[cr]\d+$/.test(c)).join(' '))

test.describe('editing the vital card grid', () => {
  test.beforeEach(async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/')
    await page.evaluate(() => localStorage.clear())
    await page.goto('/')
    await page.getByRole('button', { name: 'Edit layout' }).click()
    await expect(page.locator('[data-ov-stack]')).toBeVisible()
  })

  test('opens controls and the stack, and cards stop being links', async ({ page }) => {
    for (const name of ['Fewer columns', 'More rows', 'Side', 'Bottom', 'Clear', 'Reset to default', 'Done']) {
      await expect(page.getByRole('button', { name, exact: true })).toBeVisible()
    }
    await expect(stackCard(page, 'Optics')).toContainText('Not configured')
    await gridCard(page, 'Memory').click()
    await expect(page).toHaveURL(/\/$/)
    await expect(gridCard(page, 'Memory')).toHaveClass(/is-selected/)
    const results = await new AxeBuilder({ page }).analyze()
    expect(results.violations.filter(({ impact }) => impact === 'serious' || impact === 'critical')).toEqual([])
  })

  test('moves a card without dragging: remove, select, then a free box', async ({ page }) => {
    await page.getByRole('button', { name: 'Remove Disk' }).click()
    await expect(stackCard(page, 'Disk')).toBeVisible()
    await stackCard(page, 'Disk').click()
    await slot(page, 5, 7).click()
    await expect(gridCard(page, 'Disk')).toBeVisible()
    expect(await position(gridCard(page, 'Disk'))).toBe('ovc-c6 ovc-r8')
    await gridCard(page, 'Firewall logs').click()
    await slot(page, 5, 6).click() // a 2 × 2 card at the right edge
    await expect(page.locator('[data-ov-hint]')).toContainText('does not fit')
    expect(await position(gridCard(page, 'Firewall logs'))).toBe('ovc-c5 ovc-r5')
  })

  test('moves a card with the keyboard', async ({ page }) => {
    const disk = gridCard(page, 'Disk')
    await disk.focus()
    await page.keyboard.press('Enter')
    await page.keyboard.press('ArrowRight')
    expect(await position(gridCard(page, 'Disk'))).toBe('ovc-c3 ovc-r8')
    await page.keyboard.press('ArrowUp') // taken by QoS: refused
    expect(await position(gridCard(page, 'Disk'))).toBe('ovc-c3 ovc-r8')
    await page.keyboard.press('Delete')
    await expect(stackCard(page, 'Disk')).toBeVisible()
  })

  test('drags a card to a free box and back to the stack', async ({ page }) => {
    const from = await gridCard(page, 'Memory').boundingBox()
    const to = await slot(page, 4, 6).boundingBox()
    await page.mouse.move(from.x + 20, from.y + 20)
    await page.mouse.down()
    await page.mouse.move(to.x + 20, to.y + 20, { steps: 8 })
    await page.mouse.up()
    expect(await position(gridCard(page, 'Memory'))).toBe('ovc-c5 ovc-r7')
    const card = await gridCard(page, 'Memory').boundingBox()
    const stack = await page.locator('[data-ov-stack]').boundingBox()
    await page.mouse.move(card.x + 20, card.y + 20)
    await page.mouse.down()
    await page.mouse.move(stack.x + 60, stack.y + 200, { steps: 8 })
    await page.mouse.up()
    await expect(stackCard(page, 'Memory')).toBeVisible()
  })

  test('shrinking moves what no longer fits, Clear and Reset, and the layout survives a reload', async ({ page }) => {
    for (let i = 0; i < 3; i++) await page.getByRole('button', { name: 'Fewer rows' }).click()
    await expect(page.locator('[data-ov-out="rows"]')).toHaveText('5')
    await expect(page.getByRole('button', { name: 'Fewer rows' })).toBeDisabled()
    await expect(page.locator('[data-ov-hint]')).toContainText('moved to the card stack')
    await expect(page.locator('[data-ov-grid]')).toHaveClass(/ov-rows-5/)
    await page.getByRole('button', { name: 'Bottom' }).click()
    await expect(page.locator('body')).toHaveAttribute('data-ov-dock', 'bottom')
    await page.getByRole('button', { name: 'Done' }).click()
    await page.reload()
    await expect(page.locator('[data-ov-grid]')).toHaveClass(/ov-rows-5/)
    await page.getByRole('button', { name: 'Edit layout' }).click()
    await expect(page.locator('body')).toHaveAttribute('data-ov-dock', 'bottom')
    await page.getByRole('button', { name: 'Clear' }).click()
    await expect(page.locator('[data-ov-grid] .ov-card')).toHaveCount(0)
    await page.getByRole('button', { name: 'Reset to default' }).click()
    await expect(page.locator('[data-ov-grid] .ov-card')).toHaveCount(25)
    await expect(page.locator('[data-ov-grid]')).toHaveClass(/ov-cols-6 ov-rows-8/)
    expect(await position(gridCard(page, 'Errors & drops'))).toBe('ovc-c1 ovc-r3')
  })
})
