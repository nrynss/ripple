import { expect, test } from '@playwright/test'

const routes = ['inbox', 'review', 'impact', 'outreach']

// The live inbox also shows the source status. monitor.spec.ts tests it.
test.beforeEach(({ page }) => page.route('**/api/monitor', r => r.fulfill({ json: { mode:'live', every_seconds:0, last_check:null, documents:[] } })))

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

const live = (amendment: boolean) => ({ mode:'live', amendment, unavailable:[] })
const draft = (status: string, reason = '') => ({ id:'e1', release_id:'2069177', effective_from:'2024-10-29', reviewer:'alice', status, stage:'extraction', reason, started_at:'2026-12-13T00:00:00Z' })

test('a reviewer reads a release and reviews its own evidence', async ({ page }) => {
  await page.setViewportSize({ width:320, height:780 })
  let rows: unknown[] = []
  let amendment = false
  await page.route('**/api/workspace', r => r.fulfill({ json: live(amendment) }))
  await page.route('**/api/review', r => r.fulfill({ json: { status:'none', candidate:{} } }))
  await page.route('**/api/amendments', r => {
    if (r.request().method() === 'GET') return r.fulfill({ json: rows })
    expect(r.request().postDataJSON()).toEqual({ release_id:'2069177', effective_from:'2024-10-29' })
    rows = [draft('running')]
    return r.fulfill({ status:202, json:{ id:'e1' } })
  })
  await page.goto('/')
  await page.getByLabel('Release number').fill('2069177')
  await page.getByLabel(/Effective date/).fill('2024-10-29')
  await page.getByRole('button', { name:'Read release' }).click()
  await expect(page.getByRole('button', { name:/Reading/ })).toBeDisabled()
  await expect(page.getByText('confirmed by alice')).toBeVisible()
  const location = 'https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3'
  const baseline = { passage:'Earlier result.', location:'synthetic', source_sha256:'a' }
  await page.route('**/api/review', r => r.fulfill({ json: { status:'pending', reviewer:'alice', latest:'', dated_by:'alice', candidate:{
    branch:'b', base_commit:'before', candidate_commit:'after', changes:[{ clause_id:'expansion', kind:'added' }],
    old_policy:{ effective_from:'2024-10-29', evidence:{ baseline }, expression:{ op:'eq' } },
    new_policy:{ effective_from:'2024-10-28', evidence:{ baseline, expansion:{ passage:'Seniors aged 75 and above.', location, source_sha256:'b' } },
      expression:{ op:'any', children:[{ op:'eq', field:'previously_eligible', value:true }, { op:'gte', field:'age_on_date', value:75 }] } },
  } } }))
  amendment = true
  rows = [draft('reviewed')]
  await expect(page.getByText('Amendment ready')).toBeVisible({ timeout:10000 })
  await page.getByRole('link', { name:'Review amendment' }).click()
  await expect(page.getByText('include everyone aged 75 or older')).toBeVisible()
  await expect(page.getByText('Effective 2024-10-28')).toContainText('alice supplied this date')
  await expect(page.getByRole('link', { name:/PIB release/ })).toHaveAttribute('href', location)
  await expect(page.locator('main')).not.toContainText(/replay|Background/i)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
})

test('a failed extraction gives its reason and allows another try', async ({ page }) => {
  await page.route('**/api/workspace', r => r.fulfill({ json: live(false) }))
  await page.route('**/api/amendments', r => r.fulfill({ json: [draft('needs_review', 'effective date requires manual confirmation')] }))
  await page.goto('/')
  await expect(page.getByText('effective date requires manual confirmation')).toBeVisible()
  await expect(page.getByRole('button', { name:'Read release' })).toBeEnabled()
  await expect(page.locator('body')).not.toContainText(/SYN-|Historical replay/)
})

test('a refusal shows its reason and an approved workspace offers no new draft', async ({ page }) => {
  let approved = false
  await page.route('**/api/workspace', r => r.fulfill({ json: { ...live(true), approved } }))
  await page.route('**/api/amendments', r => r.request().method() === 'GET'
    ? r.fulfill({ json: [draft('reviewed'), { ...draft('replaced'), id:'e0' }] })
    : r.fulfill({ status:409, body:'another release is being read\n' }))
  await page.goto('/')
  await expect(page.getByText('Replaced by a newer draft')).toBeVisible()
  await page.getByLabel('Release number').fill('1')
  await page.getByRole('button', { name:'Read release' }).click()
  await expect(page.getByRole('alert')).toHaveText('Not started: another release is being read.')
  await page.route('**/api/amendments', r => r.request().method() === 'GET'
    ? r.fulfill({ json: [draft('reviewed')] }) : r.fulfill({ status:502, body:'Bad Gateway' }))
  await page.getByRole('button', { name:'Read release' }).click()
  await expect(page.getByRole('alert')).toContainText('could not be confirmed')
  approved = true
  await page.reload()
  await expect(page.getByText('Amendment approved')).toBeVisible()
  await expect(page.getByRole('button', { name:'Read release' })).toHaveCount(0)
  await expect(page.locator('main')).not.toContainText('must run a preview')
})
