import { expect, test, type Page } from '@playwright/test'
import oldPMJAY from '../../testdata/rules/old-policy.json' with { type: 'json' }
import newPMJAY from '../../testdata/rules/new-policy.json' with { type: 'json' }
import oldIE from '../../schemes/ireland/old-policy.json' with { type: 'json' }
import newIE from '../../schemes/ireland/new-policy.json' with { type: 'json' }

const schemes = [
  { id: 'ireland', name: 'Ireland GP Visit Card (children)', jurisdiction: 'IE', evaluation_date: '2023-08-11' },
  { id: 'pmjay', name: 'AB PM-JAY', jurisdiction: 'IN', evaluation_date: '2024-10-29' },
]
const hseLink = 'https://www2.hse.ie/services/schemes-allowances/gp-visit-cards/under-8s/'
const hseLabel = 'HSE: GP visit cards for children under 8 (opens in new tab)'

function workspaceFor(id: string) {
  const scheme = schemes.find(s => s.id === id)!
  return {
    mode: 'replay', amendment: true, approved: true, unavailable: [],
    scheme: scheme.id, name: scheme.name, jurisdiction: scheme.jurisdiction,
    evaluation_date: scheme.evaluation_date, schemes,
  }
}

function reviewFor(id: string) {
  const candidate = id === 'ireland'
    ? { scheme: 'ireland', old_policy: oldIE, new_policy: newIE }
    : { scheme: 'pmjay', old_policy: oldPMJAY, new_policy: newPMJAY }
  return {
    status: 'active', reviewer: 'alice', latest: '', candidate: {
      ...candidate, branch: 'b', base_commit: 'before', candidate_commit: 'after',
      changes: [{ clause_id: 'expansion', kind: 'added' }],
    },
  }
}

const result = (verdict: string) => ({ verdict, matched: ['baseline'], failed: [], missing: [] })
const evidence = {
  baseline: { passage: 'Prior coverage passage.', location: '' },
  expansion: { passage: 'Expansion passage.', location: 'https://www.gov.ie release' },
}

function detailFor(id: string, guidance?: unknown) {
  return {
    id, run_id: 'r1', group: 'newly_eligible', held: false,
    date_of_birth: id === 'SYN-003' ? '1954-10-29' : '2017-08-11',
    old: result('ineligible'), new: result('eligible'),
    old_evidence: evidence, new_evidence: evidence,
    ...(guidance ? { guidance } : {}),
  }
}

const extendedGuidance = {
  follow_up: 'extended', title: 'Existing GP visit card extended automatically',
  body: 'This child turned 6 on or after 1 July 2023 and already has an under-six GP visit card, so the HSE will have the existing card extended automatically until the child\'s 8th birthday. The family does not need to register for this change.',
  link: hseLink, link_label: hseLabel,
}
const registerGuidance = {
  follow_up: 'register', title: 'Family needs to register for a GP visit card',
  body: 'This child is 6 or 7 and has no GP visit card. The family needs to be registered for an under-8s GP visit card. Registration needs the parent\'s PPS number, the child\'s PPS number and the GP\'s name.',
  link: hseLink, link_label: hseLabel,
}

function caseEndpoint(scheme: string, id: string, suffix = '') {
  return (url: URL) => url.pathname === '/api/runs/r1/cases/' + id + suffix &&
    url.searchParams.getAll('scheme').length === 1 && url.searchParams.get('scheme') === scheme
}

async function mockWorkspace(page: Page, active: string, mode = 'replay') {
  await page.route('**/api/workspace*', r => r.fulfill({ json: { ...workspaceFor(active), mode } }))
  await page.route('**/api/review*', r => r.fulfill({ json: reviewFor(active) }))
}

test('Irish case detail shows extended and register guidance with a keyboard-reachable HSE link', async ({ page }) => {
  await mockWorkspace(page, 'ireland')
  await page.route('**/api/impact*', r => r.fulfill({ json: {
    run_id: 'r1', active: true,
    cases: [
      { id: 'SYN-IE-008', group: 'newly_eligible', held: false },
      { id: 'SYN-IE-007', group: 'newly_eligible', held: false },
    ],
    counts: { newly_eligible: 2, unchanged: 0, unclear: 0, losing_eligibility: 0 },
  }}))
  await page.route(caseEndpoint('ireland', 'SYN-IE-008'), r => r.fulfill({ json: detailFor('SYN-IE-008', extendedGuidance) }))
  await page.route(caseEndpoint('ireland', 'SYN-IE-007'), r => r.fulfill({ json: detailFor('SYN-IE-007', registerGuidance) }))

  await page.goto('/#impact')
  const dialog = page.getByRole('dialog')
  await page.getByRole('button', { name: /SYN-IE-008/ }).click()
  await expect(dialog.getByRole('heading', { name: 'Existing GP visit card extended automatically' })).toBeVisible()
  await expect(dialog).toContainText('does not need to register for this change')
  await expect(dialog).toContainText('Follow-up: Card extended automatically')
  const link = dialog.getByRole('link', { name: /HSE: GP visit cards for children under 8/ })
  await expect(link).toHaveAttribute('href', hseLink)
  await expect(link).toHaveAttribute('target', '_blank')
  await expect(link).toHaveAttribute('rel', /noreferrer/)
  // Tab from the close button reaches the guidance link natively.
  await dialog.getByRole('button', { name: 'Close case' }).focus()
  await page.keyboard.press('Tab')
  await expect(link).toBeFocused()
  await page.keyboard.press('Escape')

  await page.getByRole('button', { name: /SYN-IE-007/ }).click()
  await expect(dialog.getByRole('heading', { name: 'Family needs to register for a GP visit card' })).toBeVisible()
  await expect(dialog).toContainText('needs to be registered for an under-8s GP visit card')
  await expect(dialog).toContainText('Follow-up: Registration needed')
  await expect(dialog).not.toContainText('does not need to register for this change')
  await expect(dialog.getByRole('link', { name: /HSE: GP visit cards/ })).toHaveAttribute('href', hseLink)
})

test('PM-JAY case detail without guidance shows no guidance panel', async ({ page }) => {
  await mockWorkspace(page, 'pmjay')
  await page.route('**/api/impact*', r => r.fulfill({ json: {
    run_id: 'r1', active: true,
    cases: [{ id: 'SYN-003', group: 'newly_eligible', held: false }],
    counts: { newly_eligible: 1, unchanged: 0, unclear: 0, losing_eligibility: 0 },
  }}))
  await page.route(caseEndpoint('pmjay', 'SYN-003'), r => r.fulfill({ json: detailFor('SYN-003') }))

  await page.goto('/#impact')
  const dialog = page.getByRole('dialog')
  await page.getByRole('button', { name: /SYN-003/ }).click()
  await expect(dialog).toContainText('Earlier rule')
  await expect(dialog.locator('.guidance')).toHaveCount(0)
  await expect(dialog.getByRole('link', { name: /HSE: GP visit cards/ })).toHaveCount(0)
})

test('Irish outreach shows the guidance above the reviewed English draft', async ({ page }) => {
  await mockWorkspace(page, 'ireland')
  await page.route('**/api/impact*', r => r.fulfill({ json: {
    run_id: 'r1', active: true, counts: { newly_eligible: 1, losing_eligibility: 0, unchanged: 0, unclear: 0 },
    cases: [{ id: 'SYN-IE-008', decision_id: 'd8', group: 'newly_eligible', held: false }],
  }}))
  const english = 'Case {{case_id}}. Free GP care in Ireland has expanded to children under 8. Please contact your caseworker to check whether your child needs to be registered for a GP visit card or will have an existing card extended automatically.'
  const draft = {
    run_id: 'r1', decision_id: 'd8', case_id: 'SYN-IE-008', language: 'en', source: 'reviewed template',
    text: english.replace('{{case_id}}', 'SYN-IE-008'), english, digest: 'verified',
  }
  await page.route(caseEndpoint('ireland', draft.case_id), r => r.fulfill({ json: detailFor(draft.case_id, extendedGuidance) }))
  await page.route(caseEndpoint('ireland', draft.case_id, '/outreach'), r => r.fulfill({ json: draft }))
  await page.route(caseEndpoint('ireland', draft.case_id, '/outreach/approve'), r => r.fulfill({ json: {
    ...draft, approved_by: 'alice', approved_at: '2026-12-13T00:00:00Z',
  }}))

  await page.goto('/#outreach')
  await expect(page.locator('#outreach-case option')).toHaveCount(1)
  await page.locator('#outreach-case').focus()
  await page.keyboard.press('Tab')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { name: 'Existing GP visit card extended automatically' })).toBeVisible()
  await expect(page.getByRole('link', { name: /HSE: GP visit cards for children under 8/ })).toHaveAttribute('href', hseLink)
  await expect(page.locator('blockquote[lang=en]')).toContainText('Case SYN-IE-008.')
  await expect(page.getByText('reviewed template · Case ID inserted locally')).toBeVisible()
  await page.getByRole('button', { name: 'Approve draft' }).focus()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('status')).toContainText('Approved by alice')
})

for (const scheme of ['ireland', 'pmjay']) test(scheme + ' live clearance and draft actions keep the scheme on the complete URL', async ({ page }) => {
  await mockWorkspace(page, scheme, 'live')
  const irish = scheme === 'ireland'
  const id = irish ? 'SYN-IE-008' : 'SYN-003'
  let held = true
  await page.route('**/api/impact*', r => r.fulfill({ json: {
    run_id: 'r1', active: true, counts: { newly_eligible: 1, losing_eligibility: 0, unchanged: 0, unclear: 0 },
    cases: [{ id, decision_id: 'd1', group: 'newly_eligible', held }],
  }}))
  await page.route(caseEndpoint(scheme, id), r => r.fulfill({ json: {
    ...detailFor(id, irish ? extendedGuidance : undefined), held, decision_id: 'd1',
  }}))
  await page.route(caseEndpoint(scheme, id, '/clear'), r => {
    expect(r.request().method()).toBe('POST')
    expect(r.request().postDataJSON()).toEqual({ reason: 'Verified decision' })
    held = false
    return r.fulfill({ json: {} })
  })
  const draft = {
    run_id: 'r1', decision_id: 'd1', case_id: id, digest: 'verified',
    language: irish ? 'en' : 'ml', source: irish ? 'reviewed template' : 'faceabot-translate/translate_text',
    text: (irish ? 'Case ' : 'കേസ് ') + id, english: 'Case {{case_id}}',
  }
  await page.route(caseEndpoint(scheme, id, '/outreach'), r => {
    expect(r.request().method()).toBe('POST')
    expect(r.request().postDataJSON()).toEqual({ decision_id: 'd1' })
    return r.fulfill({ json: draft })
  })
  await page.route(caseEndpoint(scheme, id, '/outreach/approve'), r => {
    expect(r.request().method()).toBe('POST')
    expect(r.request().postDataJSON()).toEqual({ decision_id: 'd1', digest: 'verified' })
    return r.fulfill({ json: { ...draft, approved_by: 'alice', approved_at: '2026-12-13T00:00:00Z' } })
  })
  await page.goto('/#impact')
  await page.getByRole('button', { name: new RegExp(id) }).click()
  await page.getByLabel('Reason for clearing the hold').fill('Verified decision')
  await page.getByRole('button', { name: 'Clear hold' }).click()
  await expect(page.getByText(/0 on hold/)).toBeVisible()
  await page.getByRole('link', { name: 'Outreach' }).click()
  await page.getByRole('button', { name: 'Open draft' }).click()
  const approve = page.getByRole('button', { name: 'Approve draft' })
  await expect(approve).toBeVisible()
  if (irish) {
    await expect(page.locator('#translation-check')).toHaveCount(0)
    await expect(approve).not.toHaveAttribute('aria-describedby')
    await expect(page.locator('blockquote[lang=en]')).toContainText(id)
  } else {
    await expect(approve).toHaveAccessibleDescription(/AB PM-JAY.*aged exactly 70/)
  }
  await approve.click()
  await expect(page.getByRole('status')).toContainText('Approved by alice')
})
