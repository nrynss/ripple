import { expect, test } from '@playwright/test'
import oldPMJAY from '../../testdata/rules/old-policy.json' with { type: 'json' }
import newPMJAY from '../../testdata/rules/new-policy.json' with { type: 'json' }
import oldIE from '../../schemes/ireland/old-policy.json' with { type: 'json' }
import newIE from '../../schemes/ireland/new-policy.json' with { type: 'json' }

const schemes = [
  { id: 'ireland', name: 'Ireland GP Visit Card (children)', jurisdiction: 'IE', evaluation_date: '2023-08-11' },
  { id: 'pmjay', name: 'AB PM-JAY', jurisdiction: 'IN', evaluation_date: '2024-10-29' },
]

function workspaceFor(id: string) {
  const scheme = schemes.find(s => s.id === id)!
  return {
    mode: 'replay', amendment: true, unavailable: [],
    scheme: scheme.id, name: scheme.name, jurisdiction: scheme.jurisdiction,
    evaluation_date: scheme.evaluation_date, schemes,
  }
}

function reviewFor(id: string) {
  const candidate = id === 'ireland'
    ? { scheme: 'ireland', old_policy: oldIE, new_policy: newIE }
    : { scheme: 'pmjay', old_policy: oldPMJAY, new_policy: newPMJAY }
  return {
    status: 'pending', reviewer: 'alice', latest: '', candidate: {
      ...candidate, branch: 'b', base_commit: 'before', candidate_commit: 'after',
      changes: [{ clause_id: 'expansion', kind: 'added' }],
    },
  }
}

test('scheme selector switches by keyboard, preserves the route and survives reload', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 780 })
  let active = 'pmjay'
  await page.route('**/api/workspace*', r => r.fulfill({ json: workspaceFor(active) }))
  await page.route('**/api/scheme', r => {
    active = r.request().postDataJSON().scheme
    return r.fulfill({ json: workspaceFor(active) })
  })
  await page.route('**/api/review*', r => r.fulfill({ json: reviewFor(active) }))
  await page.route('**/api/impact*', r => r.fulfill({ json: { run_id: '', active: false, cases: [], counts: { newly_eligible: 0, unchanged: 0, unclear: 0, losing_eligibility: 0 } } }))

  await page.goto('/#review')
  const selector = page.getByLabel('Scheme')
  await expect(selector).toBeVisible()
  await expect(selector).toHaveValue('pmjay')
  await expect(page.locator('.modes')).toContainText(/IN · AB PM-JAY/)
  await expect(page.locator('.modes')).toContainText('29 October 2024')
  await expect(page.getByRole('heading', { name: 'AB PM-JAY · Senior coverage' })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)

  // Keyboard-operable: focus the native select and move by keyboard.
  await selector.focus()
  await expect(selector).toBeFocused()
  await page.keyboard.press('ArrowUp')
  await expect(selector).toHaveValue('ireland', { timeout: 10000 })
  await expect(page.locator('.modes')).toContainText(/IE · Ireland GP Visit Card \(children\)/)
  await expect(page.locator('.modes')).toContainText('11 August 2023')
  await expect(page.getByRole('heading', { name: 'Irish GP Visit Card (children)' })).toBeVisible()
  expect(page.url()).toContain('scheme=ireland')
  expect(page.url()).toContain('#review')
  await expect(page.getByRole('heading', { name: 'Rule review' })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)

  // Reload: the URL names Ireland even though the server mock resets to its
  // PM-JAY default, so the page switches on load and keeps the route.
  active = 'pmjay'
  await page.reload()
  await expect(page.getByLabel('Scheme')).toHaveValue('ireland', { timeout: 10000 })
  await expect(page.locator('.modes')).toContainText(/IE · Ireland GP Visit Card \(children\)/)
  await expect(page.locator('.modes')).toContainText('11 August 2023')
  expect(page.url()).toContain('#review')
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)

  // The hero follows the active scheme as well.
  await page.goto('/#inbox')
  await expect(page.locator('.feature')).toContainText('Ireland GP Visit Card (children)')
  await expect(page.locator('.feature')).toContainText('Department of Health · gov.ie')
  await expect(page.getByText('200 synthetic households')).toBeVisible()
})

test('a failed scheme switch alerts and resets the selector to the active scheme', async ({ page }) => {
  let active = 'pmjay'
  let fail = true
  await page.route('**/api/workspace*', r => r.fulfill({ json: workspaceFor(active) }))
  await page.route('**/api/scheme', r => {
    if (fail) return r.fulfill({ status: 503, body: 'scheme switch unavailable' })
    active = r.request().postDataJSON().scheme
    return r.fulfill({ json: workspaceFor(active) })
  })
  await page.route('**/api/review*', r => r.fulfill({ json: reviewFor(active) }))

  await page.goto('/#review')
  const selector = page.getByLabel('Scheme')
  await expect(selector).toHaveValue('pmjay')

  await selector.selectOption('ireland')
  await expect(page.getByRole('alert')).toContainText(/Scheme switch failed/)
  await expect(selector).toHaveValue('pmjay')

  // The next successful switch clears the alert.
  fail = false
  await selector.selectOption('ireland')
  await expect(selector).toHaveValue('ireland', { timeout: 10000 })
  await expect(page.getByRole('alert')).toHaveCount(0)
})

test('a slow earlier switch response does not re-pin the current scheme', async ({ page }) => {
  let active = 'pmjay'
  let releaseIreland!: () => void
  let markIrelandEntered!: () => void
  const irelandHeld = new Promise<void>(resolve => { releaseIreland = resolve })
  const irelandEntered = new Promise<void>(resolve => { markIrelandEntered = resolve })
  const reviewSchemes: string[] = []
  await page.route('**/api/workspace*', r => r.fulfill({ json: workspaceFor(active) }))
  await page.route('**/api/scheme', async r => {
    const id = r.request().postDataJSON().scheme
    if (id === 'ireland') {
      markIrelandEntered()
      await irelandHeld
      return r.fulfill({ json: workspaceFor('ireland') })
    }
    active = id
    return r.fulfill({ json: workspaceFor(active) })
  })
  await page.route('**/api/review*', r => {
    reviewSchemes.push(new URL(r.request().url()).searchParams.get('scheme') ?? '')
    return r.fulfill({ json: reviewFor(active) })
  })

  await page.goto('/#review')
  await expect(page.getByLabel('Scheme')).toHaveValue('pmjay')

  // Start a switch to Ireland that the server answers only late, then a
  // newer switch back to PM-JAY that answers at once (URL gains ?scheme=
  // only when the newer response is applied).
  await page.getByLabel('Scheme').selectOption('ireland')
  await irelandEntered
  await page.getByLabel('Scheme').selectOption('pmjay')
  await expect(page).toHaveURL(/scheme=pmjay/)

  // The stale Ireland response now lands; it must not re-pin the scheme
  // stamped onto later requests.
  releaseIreland()
  await page.waitForTimeout(300)
  await page.getByRole('link', { name: 'Inbox' }).click()
  await expect.poll(() => reviewSchemes.at(-1)).toBe('pmjay')
  await expect(page.getByLabel('Scheme')).toHaveValue('pmjay')
})

test('the selector stays hidden without a schemes list', async ({ page }) => {
  await page.route('**/api/workspace*', r => r.fulfill({ json: { mode: 'replay', amendment: true, unavailable: [] } }))
  await page.route('**/api/review*', r => r.fulfill({ json: reviewFor('pmjay') }))
  await page.goto('/')
  await expect(page.locator('.feature')).toBeVisible()
  await expect(page.getByLabel('Scheme')).toHaveCount(0)
})

test('a persisted Irish workspace pins the first review and retries its own cases without a URL hint', async ({ page }) => {
  const pins: (string | null)[] = []
  await page.route('**/api/workspace*', r => r.fulfill({ json: workspaceFor('ireland') }))
  await page.route('**/api/review*', r => {
    pins.push(new URL(r.request().url()).searchParams.get('scheme'))
    return r.fulfill({ json: reviewFor('ireland') })
  })
  await page.goto('/#inbox')
  await expect(page.locator('dl dd')).toHaveText(['98', '100', '2', '0'])
  await expect.poll(() => pins[0]).toBe('ireland')
  await page.route(/answers.*json/, r => r.fulfill({ status: 503 }), { times: 1 })
  await page.reload()
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.locator('dl dd')).toHaveText(['98', '100', '2', '0'])
})

test('a pending or failed deep link keeps the confirmed workspace counts', async ({ page }) => {
  let release!: () => void
  const pending = new Promise<void>(resolve => { release = resolve })
  await page.route('**/api/workspace*', r => r.fulfill({ json: workspaceFor('pmjay') }))
  await page.route('**/api/review*', r => r.fulfill({ json: reviewFor('pmjay') }))
  await page.route('**/api/scheme', async r => {
    await pending
    await r.fulfill({ status: 503 })
  })
  await page.goto('/?scheme=ireland#inbox')
  await expect(page.locator('dl dd')).toHaveText(['50', '149', '1', '0'])
  release()
  await expect(page.getByRole('alert')).toContainText('Scheme switch failed')
  await expect(page.getByLabel('Scheme')).toHaveValue('pmjay')
  await expect(page.locator('dl dd')).toHaveText(['50', '149', '1', '0'])
})

test('a historical provider receipt belongs to the Irish inbox and stays separate from current availability', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 780 })
  let active = 'ireland'
  let live = false
  const workspace = () => live
    ? { ...workspaceFor(active), mode: 'live', amendment: false, unavailable: [{ capability: 'sandbox', reason: 'Sandbox key unavailable' }] }
    : workspaceFor(active)
  await page.route('**/api/workspace*', r => r.fulfill({ json: workspace() }))
  await page.route('**/api/scheme', r => {
    active = r.request().postDataJSON().scheme
    return r.fulfill({ json: workspace() })
  })
  await page.route('**/api/review*', r => r.fulfill({ json: reviewFor(active) }))
  await page.route('**/api/monitor*', r => r.fulfill({ json: { mode: 'live', every_seconds: 0, last_check: null, documents: [] } }))
  await page.route('**/api/amendments*', r => r.fulfill({ json: [] }))

  await page.goto('/#inbox')
  const summary = page.locator('summary').filter({ hasText: 'Past provider verification' })
  const report = page.getByRole('link', { name: 'Read the verification report' })
  await expect(summary).toBeVisible()
  await expect(report).toBeHidden()
  await summary.press('Enter')
  await expect(report).toHaveAttribute('href', 'https://github.com/nrynss/ripple/blob/main/docs/live-ireland.md')
  const receipt = page.locator('details').filter({ has: summary })
  await expect(receipt).toContainText('separate run')
  await expect(receipt).toContainText(/FetchRouter.*Wellknown.*SubQ Savant.*VERIFIED.*Sandcovery.*live-ireland-20261213T152136.*sandbox destruction/s)
  await expect(receipt).toContainText('3d4fadf1612531b2673ad00ced101aa149bb4763a98d550f0e358e75985b35f3')
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)

  await page.getByLabel('Scheme').selectOption('pmjay')
  await expect(page.getByLabel('Scheme')).toHaveValue('pmjay')
  await expect(summary).toHaveCount(0)

  live = true
  await page.getByLabel('Scheme').selectOption('ireland')
  await expect(page.getByText('Sandbox key unavailable')).toBeVisible()
  await summary.press('Enter')
  await expect(report).toBeVisible()
  await expect(page.getByText('Sandbox key unavailable')).toBeVisible()
})
