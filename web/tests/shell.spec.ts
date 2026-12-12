import { test, expect } from '@playwright/test'

for (const width of [1280, 320]) {
  test('keyboard routes and reload at ' + width, async ({ page }) => {
    await page.setViewportSize({ width, height: 780 })
    const views = ['Amendment inbox', 'Rule review', 'Impact preview', 'Outreach']
    for (const [index, title] of views.entries()) {
      await page.goto('/')
      await expect(page.locator('.feature')).toBeVisible()
      const link = page.locator('nav a').nth(index)
      for (let i = 0; i <= index; i++) await page.keyboard.press('Tab')
      await expect(link).toBeFocused()
      await page.keyboard.press('Enter')
      await expect(page.locator('h1')).toHaveText(title)
      await page.reload()
      await expect(page.locator('h1')).toHaveText(title)
      await expect(link).toHaveAttribute('aria-current', 'page')
      await expect(page.getByText('Synthetic data')).toBeVisible()
      await expect(page.getByText('Historical replay')).toBeVisible()
      await expect(page.locator('main section').first()).toBeVisible()
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    }
  })
}

test('loading, invalid data, retry and empty state', async ({ page }) => {
  let release!: () => void
  const pending = new Promise<void>(resolve => { release = resolve })
  await page.route(/answers.*json/, async route => {
    await pending
    await route.fulfill({ json: [{ synthetic: false }] })
  }, { times: 1 })
  await page.goto('/')
  await expect(page.getByRole('status')).toContainText('Loading')
  release()
  await expect(page.getByRole('alert')).toBeVisible()
  await page.route(/answers.*json/, route => route.fulfill({ json: [] }))
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('status')).toContainText('No synthetic cases')
})

test('group filter', async ({ page }) => {
  await page.goto('/#impact')
  await expect(page.getByRole('listitem')).toHaveCount(200)
  await page.getByRole('combobox').selectOption('unclear')
  await expect(page.getByRole('listitem')).toHaveCount(1)
  await expect(page.getByRole('listitem')).toContainText('SYN-005')
})
