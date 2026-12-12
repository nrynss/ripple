import { expect, test } from '@playwright/test'

test('review a cleared Malayalam draft by keyboard and reopen the approval', async ({page}) => {
  await page.setViewportSize({width:320,height:780})
  await page.route('**/api/review', r => r.fulfill({json:{status:'active'}}))
  await page.route('**/api/impact', r => r.fulfill({json:{
    run_id:'r1', active:true, counts:{newly_eligible:2,losing_eligibility:0,unchanged:0,unclear:0},
    cases:[{id:'SYN-003',decision_id:'d3',group:'newly_eligible',held:false},
      {id:'SYN-007',decision_id:'d7',group:'newly_eligible',held:true}],
  }}))
  let approved = false
  await page.route('**/cases/SYN-003/outreach**', r => {
    const approve = r.request().url().endsWith('/approve')
    expect(r.request().postDataJSON()).toEqual(approve ? {decision_id:'d3',digest:'verified'} : {decision_id:'d3'})
    if (approve) approved = true
    return r.fulfill({json:{
      run_id:'r1', decision_id:'d3', case_id:'SYN-003', language:'ml', source:'demo/translate',
      text:'കേസ് SYN-003', english:'Case {{case_id}}', digest:'verified',
      ...(approved ? {approved_by:'alice',approved_at:'2026-12-12T00:00:00Z'} : {}),
    }})
  })
  await page.goto('/#outreach')
  await expect(page.getByRole('option')).toHaveCount(1)
  await page.getByRole('combobox').focus()
  await page.keyboard.press('Tab')
  await page.keyboard.press('Enter')
  await expect(page.locator('[lang=ml]')).toContainText('SYN-003')
  await expect(page.getByText('Case {{case_id}}')).toBeVisible()
  await page.getByRole('button',{name:'Approve draft'}).press('Enter')
  await expect(page.getByRole('status')).toContainText('Approved by alice')
  await page.reload()
  await page.getByRole('button',{name:'Open draft'}).press('Enter')
  await expect(page.getByRole('status')).toContainText('Approved by alice')
  await expect(page.getByRole('button',{name:'Approve draft'})).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
})
