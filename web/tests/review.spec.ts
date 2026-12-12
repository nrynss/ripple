import { test, expect } from '@playwright/test'
import oldPolicy from '../../testdata/rules/old-policy.json' with { type: 'json' }
import newPolicy from '../../testdata/rules/new-policy.json' with { type: 'json' }

const candidate = {
  old_policy: oldPolicy, new_policy: newPolicy, changes: [{ clause_id: 'expansion', kind: 'added' }],
  branch: 'branch', base_commit: 'before', candidate_commit: 'after',
}
const review = { candidate, reviewer: 'alice', latest: 'one', status: 'pending' }
const snapshot = { run_id: 'one', status: 'running', mode: 'replay', revision: 4, stage: 'collected' }

test('keyboard diff, bounded reconnect and stale tab refusal', async ({ page }) => {
  await page.setViewportSize({width:320,height:780})
  let opens = 0, snapshots = 0
  await page.route('**/api/review', r => r.fulfill({ json: review }))
  await page.route('**/snapshot', r => {
    snapshots++
    return r.fulfill({ json: opens === 1 ? snapshot : { ...snapshot, status: 'done', stage:'done', revision:6, counts: { unclear:1 } } })
  })
  await page.route('**/events', r => {
    opens++
    return r.fulfill({ contentType:'text/event-stream', body:'event: reset\nid:\ndata: {}\n\nevent: progress\ndata: ' +
      JSON.stringify({...snapshot,revision:2,stage:'staging'})+'\n\n' })
  })
  await page.route('**/api/approve', r => {
    expect(r.request().postDataJSON()).toEqual({ branch:'branch',run_id:'one',base_commit:'before',candidate_commit:'after' })
    return r.fulfill({ status:409 })
  })
  await page.goto('/#review')
  await page.locator('summary').press('Enter')
  await expect(page.locator('pre').last()).toContainText('age_on_date')
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  await expect(page.getByText(/Validation and tests passed/)).toBeVisible({timeout:10000})
  expect(snapshots).toBe(2)
  expect(opens).toBe(2)
  const approve = page.getByRole('button',{name:'Approve amendment'})
  await approve.press('Enter')
  await expect(page.getByRole('alert')).toContainText('could not be confirmed')
  await expect(approve).toBeDisabled()
})

test('missing source and interrupted preview cannot authorize approval', async ({ page }) => {
  await page.route('**/api/review', r=>r.fulfill({json:review}))
  await page.route('**/snapshot', r=>r.fulfill({json:{...snapshot,status:'interrupted',revision:6}}))
  await page.route('**/events', r=>r.fulfill({contentType:'text/event-stream',body:': hello\n\n'}))
  await page.goto('/#review')
  await expect(page.getByRole('alert')).toContainText('interrupted')
  await expect(page.getByRole('button',{name:'Approve amendment'})).toBeDisabled()
  await page.route('**/api/review', r=>r.fulfill({json:{...review,status:'blocked'}}))
  await page.reload()
  await expect(page.getByText(/required clause/)).toBeVisible()
  await expect(page.getByRole('button',{name:'Approve amendment'})).toHaveCount(0)
})
