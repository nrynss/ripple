import { expect, test, type Page } from '@playwright/test'

const check = { started_at:'2026-12-13T04:30:00Z', finished_at:'2026-12-13T04:30:20Z', succeeded_at:'2026-12-13T04:30:01Z', outcome:'ok', listed:2, found:1, failed:0, remaining:0 }
const release = { id:'123', url:'https://www.pib.gov.in/PressReleasePage.aspx?PRID=123&lang=1&reg=3', sha256:'a', status:'pending', excerpt:'A new policy', published_at:'2026-12-13T04:00:00Z', discovered_at:'2026-12-13T04:30:02Z' }
const source = { mode:'live', every_seconds:1800, last_check:check, documents:[release] }

async function live(page: Page) {
  await page.route('**/api/workspace', r => r.fulfill({ json: { mode:'live', amendment:false, unavailable:[] } }))
  await page.route('**/api/amendments', r => r.fulfill({ json: [] }))
}

test('the live inbox shows the last check, its releases and a manual check', async ({ page }) => {
  await page.setViewportSize({ width:320, height:780 })
  await live(page)
  let posts = 0
  await page.route('**/api/monitor', r => {
    if (r.request().method() === 'GET') return r.fulfill({ json: source })
    expect(r.request().headers()['idempotency-key']).toBeTruthy()
    return posts++ ? r.fulfill({ status:429 }) : r.fulfill({ json: source })
  })
  await page.goto('/')
  const status = page.getByRole('status')
  await expect(status).toContainText('2 releases listed · 1 new')
  await expect(status).toContainText('Last check 13 Dec 2026, 10:00 IST')
  await expect(status).toContainText('every 30 minutes')
  await expect(page.getByRole('link', { name:'Release 123' })).toHaveAttribute('href', release.url)
  await expect(page.locator('body')).not.toContainText(/Historical replay|PM-JAY/)
  await expect(page.getByText('A new policy', { exact:true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  const button = page.getByRole('button', { name:'Check now' })
  await button.click()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(button).toBeEnabled()
  await button.click()
  await expect(page.getByRole('alert')).toContainText('cannot be checked again yet')
  await page.locator('nav a').nth(1).click()
  await expect(page.getByText('Official releases')).toHaveCount(0)
})

for (const [outcome, text] of [['unavailable', 'could not be read'], ['needs_review', 'manual check'], ['interrupted', 'interrupted'], ['failed', 'Ask the operator']])
  test('the live inbox explains a check that was ' + outcome, async ({ page }) => {
    await live(page)
    await page.route('**/api/monitor', r => r.fulfill({ json: { ...source, documents:[], last_check:{ ...check, outcome } } }))
    await page.goto('/')
    await expect(page.getByRole('status')).toContainText(text)
    await expect(page.getByRole('status')).toContainText('Listing last read 13 Dec 2026')
  })

test('the live inbox counts unread releases', async ({ page }) => {
  await live(page)
  await page.route('**/api/monitor', r => r.fulfill({ json: { ...source, last_check:{ ...check, outcome:'partial', failed:1, remaining:3 } } }))
  await page.goto('/')
  await expect(page.getByRole('status')).toContainText('1 could not be read · 3 left for the next check')
})

test('the live inbox refuses a replay document', async ({ page }) => {
  await live(page)
  await page.route('**/api/monitor', r => r.fulfill({ json: { ...source, mode:'replay' } }))
  await page.goto('/')
  await expect(page.getByRole('alert')).toContainText('Could not load the source status')
  await expect(page.getByText('Release 123')).toHaveCount(0)
})
