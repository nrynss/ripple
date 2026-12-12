import { expect, test } from '@playwright/test'

test('inspect boundary and missing data by keyboard on narrow screens', async ({ page }) => {
  await page.setViewportSize({ width:320, height:780 })
  await page.goto('/#impact')
  const filter = page.getByRole('combobox')
  await filter.selectOption('newly_eligible')
  await expect(page.getByRole('listitem')).toHaveCount(50)
  await page.getByRole('button', {name:/SYN-003/}).press('Enter')
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('Age 70')
  await expect(dialog).toContainText('Age threshold · Matched')
  await expect(dialog.getByRole('link')).toHaveAttribute('href', /PRID=2069177/)
  expect(await dialog.evaluate(el => el.scrollWidth === el.clientWidth)).toBe(true)
  await page.keyboard.press('Escape')
  await filter.selectOption('unclear')
  await page.getByRole('button', {name:/SYN-005/}).press('Enter')
  await expect(dialog).toContainText('Expansion · unknown')
  await expect(dialog).toContainText('Missing facts · date of birth')
  await expect(dialog).not.toContainText('SYN-003')
  await page.reload()
  await expect(page.getByRole('listitem')).toHaveCount(200)
  await expect(dialog).not.toBeVisible()
  await filter.selectOption('losing_eligibility')
  await expect(page.getByText('No households in this group.')).toBeVisible()
})

test('a mismatched detail cannot be displayed', async ({ page }) => {
  await page.route('**/api/review', r => r.fulfill({ json:{ status:'active' } }))
  await page.route('**/api/impact', r => r.fulfill({ json: {
    run_id:'r1', active:true, cases:[{ id:'SYN-005', group:'unclear', held:true }],
    counts:{ newly_eligible:0, losing_eligibility:0, unchanged:0, unclear:1 },
  }}))
  let release!: () => void
  const ready = new Promise<void>(resolve => { release = resolve })
  await page.route('**/cases/SYN-005', async r => {
    await ready
    await r.fulfill({json:{ id:'SYN-003', run_id:'r1', group:'unclear', hold_reason:'private' }})
  })
  await page.goto('/#impact')
  await page.getByRole('button',{name:/SYN-005/}).click()
  await expect(page.getByRole('status')).toContainText('Loading case')
  release()
  await expect(page.getByRole('alert')).toContainText('Could not load')
  await expect(page.getByRole('dialog')).not.toContainText('private')
})
