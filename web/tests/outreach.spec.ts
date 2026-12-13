import { expect, test, type Page } from '@playwright/test'

const liveSource = 'faceabot-translate/translate_text'
const liveDraft = {
  run_id:'r1', decision_id:'d3', case_id:'SYN-003', language:'ml', source:liveSource,
  text:'കേസ് SYN-003', english:'Case {{case_id}}', digest:'verified',
}

async function openWorkspace(page: Page, mode: 'replay' | 'live') {
  await page.setViewportSize({width:320,height:780})
  await page.route('**/api/workspace', r => r.fulfill({json:{mode, amendment:true, approved:true, unavailable:[]}}))
  await page.route('**/api/review', r => r.fulfill({json:{status:'active'}}))
  await page.route('**/api/impact', r => r.fulfill({json:{
    run_id:'r1', active:true, counts:{newly_eligible:2,losing_eligibility:0,unchanged:0,unclear:0},
    cases:[{id:'SYN-003',decision_id:'d3',group:'newly_eligible',held:false},
      {id:'SYN-007',decision_id:'d7',group:'newly_eligible',held:true}],
  }}))
  await page.goto('/#outreach')
  await expect(page.getByRole('option')).toHaveCount(1)
  await page.getByRole('combobox').focus()
  await page.keyboard.press('Tab')
  await page.keyboard.press('Enter')
}

for (const mode of ['replay', 'live'] as const) test(mode + ' Malayalam draft supports keyboard review and approval history', async ({page}) => {
  let approvals = 0
  await page.route('**/cases/SYN-003/outreach**', r => {
    const approve = r.request().url().endsWith('/approve')
    expect(r.request().postDataJSON()).toEqual(approve ? {decision_id:'d3',digest:'verified'} : {decision_id:'d3'})
    if (approve) approvals++
    return r.fulfill({json:{
      ...liveDraft, source:mode === 'live' ? liveSource : 'demo/translate',
      ...(approvals ? {approved_by:'alice',approved_at:'2026-12-12T00:00:00Z'} : {}),
    }})
  })
  await openWorkspace(page, mode)
  await expect(page.locator('[lang=ml]')).toContainText('SYN-003')
  await expect(page.getByText('Case {{case_id}}')).toBeVisible()
  await expect(page.getByText('Ripple never sends messages.', {exact:false})).toBeVisible()
  const approve = page.getByRole('button',{name:'Approve draft'})
  if (mode === 'live') {
    await expect(page.getByText('Machine translation via Wellknown · ' + liveSource + ' · Case ID inserted locally')).toBeVisible()
    await expect(page.getByText(/Replay tool/)).toHaveCount(0)
    await expect(approve).toHaveAccessibleDescription(/AB PM-JAY.*aged exactly 70/)
  } else {
    await expect(page.getByText(/Replay tool · demo\/translate/)).toBeVisible()
  }
  expect(approvals).toBe(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  await page.keyboard.press('Tab')
  await expect(approve).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('status')).toContainText('Approved by alice')
  await page.reload()
  await page.getByRole('button',{name:'Open draft'}).press('Enter')
  await expect(page.getByRole('status')).toContainText('Approved by alice')
  await expect(approve).toHaveCount(0)
  expect(approvals).toBe(1)
})

test('live outreach keeps manual, failed and replay responses out of approval', async ({page}) => {
  let opens = 0
  await page.route('**/cases/SYN-003/outreach**', r => {
    expect(r.request().url()).toMatch(/\/outreach$/)
    if (++opens === 1) return r.fulfill({json:{...liveDraft, source:'manual_translation', text:''}})
    if (opens === 2) return r.fulfill({status:409})
    return r.fulfill({json:{...liveDraft, source:'demo/translate'}})
  })
  await openWorkspace(page, 'live')
  const approve = page.getByRole('button',{name:'Approve draft'})
  await expect(page.getByText(/Queued for manual Malayalam translation/)).toBeVisible()
  await expect(approve).toHaveCount(0)
  for (const count of [2,3]) {
    await page.getByRole('button',{name:'Open draft'}).press('Enter')
    await expect.poll(() => opens).toBe(count)
    await expect(page.getByRole('alert')).toContainText('Draft unavailable')
    await expect(approve).toHaveCount(0)
    await expect(page.locator('[lang=ml]')).toHaveCount(0)
  }
})
