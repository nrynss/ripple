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
    return r.fulfill({ status:409, contentType:'text/plain', body:'the cited release has been revised since this draft; review the newer text before approval' })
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
  await expect(page.getByRole('alert')).toContainText('Not approved: the cited release has been revised since this draft; review the newer text before approval')
  await expect(approve).toBeDisabled()
})

const revision = {
  revised: true, release_id: '2069177',
  url: 'https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3',
  cited_sha256: 'a'.repeat(64), cited_text_sha256: 'b'.repeat(64),
  cited_published_at: '2024-10-29T09:39:00Z', cited_discovered_at: '2026-12-13T01:00:00Z',
  latest_sha256: 'c'.repeat(64), latest_text_sha256: 'd'.repeat(64),
  latest_published_at: '2024-10-29T09:39:00Z', latest_discovered_at: '2026-12-13T05:00:00Z',
}
const done = { ...snapshot, status:'done', stage:'done', revision:6, counts:{ unclear:1 } }

test('a revised release warns before approval and blocks the button', async ({ page }) => {
  await page.route('**/api/review', r => r.fulfill({ json: { ...review, revision } }))
  await page.route('**/snapshot', r => r.fulfill({ json: done }))
  await page.route('**/events', r => r.fulfill({ contentType:'text/event-stream', body:': hello\n\n' }))
  await page.goto('/#review')
  await expect(page.getByText(/Validation and tests passed/)).toBeVisible({timeout:10000})
  const alert = page.locator('#revision-warning')
  await expect(alert).toBeVisible()
  await expect(alert).toContainText('Release 2069177 has been revised since the draft was prepared')
  await expect(alert).toContainText('13 December 2026, 01:00 UTC')
  await expect(alert).toContainText('29 October 2024, 09:39 UTC')
  await expect(alert).toContainText('13 December 2026, 05:00 UTC')
  await expect(alert).toContainText('policy text has changed, not only the page layout')
  await expect(alert).toContainText(revision.cited_text_sha256)
  await expect(alert).toContainText(revision.latest_text_sha256)
  await expect(page.getByRole('link', { name: /Inspect the cited release page \(now revised\)/ }))
    .toHaveAttribute('href', revision.url)
  await expect(page.getByRole('link', { name: /Inspect the revised release/ }))
    .toHaveAttribute('href', revision.url)
  await expect(page.getByRole('link', { name: 'Inspect in inbox', exact: true })).toHaveAttribute('href', '#inbox')
  await expect(page.getByRole('link', { name: 'Redraft from the latest release', exact: true })).toHaveAttribute('href', '#inbox')
  const approve = page.getByRole('button', { name: 'Approve amendment' })
  await expect(approve).toBeDisabled()
  await expect(approve).toHaveAttribute('aria-describedby', 'revision-warning')
  // Keyboard traversal reaches the inbox actions, and Enter navigates there.
  const focused = () => page.evaluate(() => {
    const a = document.activeElement
    return a?.tagName === 'A' ? (a.textContent ?? '') : ''
  })
  for (let i = 0; i < 60 && !(await focused()).includes('Inspect in inbox'); i++) {
    await page.keyboard.press('Tab')
  }
  expect(await focused()).toContain('Inspect in inbox')
  await page.keyboard.press('Tab')
  expect(await focused()).toContain('Redraft from the latest release')
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/#inbox$/)
  await expect(page.getByRole('heading', { name: 'Amendment inbox' })).toBeVisible()
})

test('a later revision remains visible beside an active approval', async ({ page }) => {
  await page.route('**/api/review', r => r.fulfill({ json: { ...review, status: 'active', revision } }))
  await page.goto('/#review')
  const alert = page.locator('#revision-warning')
  await expect(alert).toContainText('Monitor found a revision to release 2069177 after approval')
  await expect(alert).toContainText('approved amendment remains active')
  await expect(alert).toContainText('13 December 2026, 01:00 UTC')
  await expect(alert).toContainText('13 December 2026, 05:00 UTC')
  await expect(alert).toContainText(revision.cited_text_sha256)
  await expect(alert).toContainText(revision.latest_text_sha256)
  await expect(alert.getByRole('link', { name: /Inspect the revised release/ })).toHaveAttribute('href', revision.url)
  await expect(alert.getByRole('link', { name: 'Inspect in inbox' })).toHaveAttribute('href', '#inbox')
  await expect(alert.getByRole('link', { name: /Redraft/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Approve amendment' })).toHaveCount(0)
  await expect(page.getByText(/Amendment approved/)).toBeVisible()
})

test('an unrevised release shows no warning and approval stays available', async ({ page }) => {
  await page.route('**/api/review', r => r.fulfill({ json: review }))
  await page.route('**/snapshot', r => r.fulfill({ json: done }))
  await page.route('**/events', r => r.fulfill({ contentType:'text/event-stream', body:': hello\n\n' }))
  await page.goto('/#review')
  await expect(page.getByText(/Validation and tests passed/)).toBeVisible({timeout:10000})
  await expect(page.locator('#revision-warning')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Approve amendment' })).toBeEnabled()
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
