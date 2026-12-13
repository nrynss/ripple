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

test('the selector stays hidden without a schemes list', async ({ page }) => {
  await page.route('**/api/workspace*', r => r.fulfill({ json: { mode: 'replay', amendment: true, unavailable: [] } }))
  await page.route('**/api/review*', r => r.fulfill({ json: reviewFor('pmjay') }))
  await page.goto('/')
  await expect(page.locator('.feature')).toBeVisible()
  await expect(page.getByLabel('Scheme')).toHaveCount(0)
})
