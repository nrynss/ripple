import { expect, test } from '@playwright/test'

const routes = ['inbox', 'review', 'impact', 'outreach']

test('live shows its gaps and no replay content on every screen', async ({ page }) => {
  await page.setViewportSize({ width:320, height:780 })
  await page.route('**/api/workspace', r => r.fulfill({ json: { mode:'live', amendment:false, unavailable:[
    { capability:'sandbox', reason:'SANDCOVERY_API_KEY is not configured' },
  ] } }))
  for (const route of routes) {
    await page.goto('/#' + route)
    await page.reload()
    await expect(page.locator('.modes')).toContainText('Live')
    await expect(page.getByText('No reviewed amendment yet')).toBeVisible()
    await expect(page.getByText('SANDCOVERY_API_KEY is not configured')).toBeVisible()
    await expect(page.locator('body')).not.toContainText(/SYN-|PM-JAY|Historical replay|29 October/)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  }
})

for (const status of [404, 503]) test('a ' + status + ' shows neither workspace until the mode is confirmed', async ({ page }) => {
  await page.route('**/api/workspace', r => r.fulfill({ status }))
  await page.goto('/')
  await expect(page.getByRole('alert')).toContainText('Could not confirm')
  await expect(page.locator('.modes')).toContainText('Mode unavailable')
  await expect(page.locator('.feature')).toHaveCount(0)
  await page.route('**/api/workspace', r => r.fulfill({ json: { mode:'replay', amendment:true, unavailable:[] } }))
  await page.getByRole('button', { name:'Check again' }).click()
  await expect(page.locator('.modes')).toContainText('Historical replay')
  await expect(page.locator('.feature')).toBeVisible()
})

test('an open replay tab switches when the service restarts in live', async ({ page }) => {
  let live = false
  await page.route('**/api/workspace', r => r.fulfill({ json: { mode: live ? 'live' : 'replay', amendment:!live, unavailable:[] } }))
  await page.goto('/')
  await expect(page.locator('.feature')).toBeVisible()
  live = true
  await page.route('**/api/review', r => r.fulfill({ json: { status:'none', candidate:{ old_policy:null, new_policy:null } } }))
  await page.locator('nav a').nth(1).click()
  await expect(page.locator('.modes')).toContainText('Live')
  await expect(page.getByText('No reviewed amendment yet')).toBeVisible()
  await expect(page.locator('body')).not.toContainText(/Historical replay|29 October/)
  live = false
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(page.locator('.modes')).toContainText('Historical replay')
})

test('a late answer cannot undo a newer mode check', async ({ page }) => {
  const replay = { mode:'replay', amendment:true, unavailable:[] }
  await page.route('**/api/workspace', r => r.fulfill({ json: replay }))
  await page.goto('/')
  await expect(page.locator('.feature')).toBeVisible()
  let release!: () => void
  const held = new Promise<void>(resolve => { release = resolve })
  let calls = 0
  await page.route('**/api/workspace', async r => {
    if (++calls > 1) return r.fulfill({ json: { ...replay, mode:'live', amendment:false } })
    await held
    await r.fulfill({ json: replay })
  })
  const focus = () => page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await focus()
  await focus()
  await expect(page.locator('.modes')).toContainText('Live')
  const late = page.waitForResponse('**/api/workspace')
  release()
  await (await late).finished()
  await page.waitForTimeout(200)
  await expect(page.locator('.modes')).toContainText('Live')
})
