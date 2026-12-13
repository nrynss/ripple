// Record the captioned submission walkthrough against a local packaged replay.
//
// Required environment (values are never printed):
//   DEMO_BASE_URL            e.g. http://127.0.0.1:18743
//   DEMO_REVIEWER_ID         disposable reviewer id, e.g. demo-a
//   DEMO_REVIEWER_PASSWORD   that reviewer's password
//   DEMO_MCP_TOKEN           that reviewer's MCP Bearer token
//   DEMO_OUT_RAW             output .webm path
// Optional:
//   DEMO_CHAPTERS_JSON       chapters file (default: <DEMO_OUT_RAW>.chapters.json)
//   DEMO_INCLUDE_DEPLOYED=1  append the deployed /health segment after the close card
//   CHROMIUM_PATH            browser executable (Playwright default otherwise)
//
// The instance must be fresh replay state: this script runs previews and
// approvals and asserts each one. Browser-origin MCP calls are refused by
// design, so the MCP segment is called server-side from Node and rendered.

import { chromium } from '@playwright/test'
import { constants, copyFileSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'

const required = ['DEMO_BASE_URL', 'DEMO_REVIEWER_ID', 'DEMO_REVIEWER_PASSWORD', 'DEMO_MCP_TOKEN', 'DEMO_OUT_RAW']
const missing = required.filter((k) => !process.env[k])
if (missing.length) {
  console.error(`record-demo: missing required environment: ${missing.join(', ')}`)
  process.exit(2)
}
// Use numeric loopback addresses only, never a hostname or a URL containing
// credentials, a path, query or fragment. Never include a rejected URL in logs.
const target = process.env.DEMO_BASE_URL
if (!/^http:\/\/(?:127\.0\.0\.1|\[::1\])(?::[1-9]\d{0,4})?\/?$/.test(target) || !URL.canParse(target)) {
  console.error('record-demo: DEMO_BASE_URL must be a numeric loopback HTTP origin')
  process.exit(2)
}
const baseUrl = new URL(target).origin
const reviewerId = process.env.DEMO_REVIEWER_ID
const reviewerPassword = process.env.DEMO_REVIEWER_PASSWORD
const mcpToken = process.env.DEMO_MCP_TOKEN
// Chromium and FFmpeg do not need either variable in their environment.
delete process.env.DEMO_MCP_TOKEN
delete process.env.DEMO_REVIEWER_PASSWORD
const outRaw = resolve(process.env.DEMO_OUT_RAW)
const chaptersPath = process.env.DEMO_CHAPTERS_JSON ? resolve(process.env.DEMO_CHAPTERS_JSON) : `${outRaw}.chapters.json`
const includeDeployed = process.env.DEMO_INCLUDE_DEPLOYED === '1'

const chapters = []
let page
let t0 = 0

function assert(condition, message) {
  if (!condition) throw new Error(message)
}

async function setCaption(text) {
  await page.evaluate((caption) => {
    let bar = document.getElementById('demo-caption')
    if (!bar) {
      bar = document.documentElement.ownerDocument.createElement('div')
      bar.id = 'demo-caption'
      bar.setAttribute('style', 'position:fixed;left:0;right:0;bottom:0;z-index:2147483647;background:#102f38;color:#ffffff;font:600 19px/1.4 system-ui,sans-serif;padding:12px 28px;text-align:center;pointer-events:none')
    }
    // Keep the caption visible above a modal case dialog by moving into it.
    const dialog = document.querySelector('dialog[open]')
    ;(dialog ?? document.body).appendChild(bar)
    bar.textContent = caption
  }, text).catch(() => {})
}

async function mark(name, caption) {
  chapters.push({ t: Math.round((Date.now() - t0) / 1000), name, caption })
  await setCaption(caption)
}

const dwell = (ms) => page.waitForTimeout(ms)
const bodyText = () => page.locator('body').innerText()

async function waitBodyIncludes(text, desc, timeout = 30000) {
  await page.waitForFunction((t) => document.body.innerText.includes(t), text, { timeout })
    .catch(() => { throw new Error(`timeout waiting for ${desc}`) })
}

async function waitHeaderIncludes(text, timeout = 30000) {
  await page.waitForFunction((t) => {
    const h = document.querySelector('header')
    return h && h.innerText.includes(t)
  }, text, { timeout }).catch(() => { throw new Error(`timeout waiting for header: ${text}`) })
}

async function counts() {
  const text = await page.locator('dl').first().innerText()
  return text
}

async function assertCounts(want) {
  const text = await counts()
  for (const [label, n] of want) {
    const ok = new RegExp(`${label}\\s*${n}`).test(text.replace(/\n/g, ' ')) || text.includes(`${label}\n${n}`)
    assert(ok, `expected count ${label}=${n}, saw: ${text.replace(/\n/g, ' | ')}`)
  }
}

async function ensureScheme(id) {
  const select = page.locator('select[aria-label="Scheme"]')
  await select.first().waitFor({ state: 'visible', timeout: 30000 })
  const value = await select.first().inputValue()
  if (value !== id) await select.first().selectOption(id)
}

async function waitPreviewPassed() {
  await page.getByText('Validation and tests passed').waitFor({ state: 'visible', timeout: 90000 })
}

async function openCase(id) {
  await page.locator('button.case').filter({ hasText: id }).first().click()
  const dialog = page.getByRole('dialog')
  await dialog.waitFor({ state: 'visible', timeout: 30000 })
  return dialog
}

async function closeDialog() {
  await page.keyboard.press('Escape')
  await page.waitForTimeout(600)
}

const cardShell = (inner) => `<!doctype html><html lang="en"><head><meta charset="utf-8">
<style>
body{margin:0;font-family:system-ui,-apple-system,'Segoe UI',sans-serif;background:#f2f6f6;color:#154649}
main{max-width:1020px;margin:0 auto;padding:64px 48px 140px}
.pill{display:inline-block;background:#e6f5f3;color:#00645e;border-radius:999px;padding:6px 14px;font-weight:650;margin-right:10px}
h1{font-size:44px;line-height:1.15;color:#102f38}
h2{font-size:28px;color:#102f38}
p,li{font-size:20px;line-height:1.5}
code{font-size:16px;background:#eef3f3;padding:2px 6px;border-radius:6px;overflow-wrap:anywhere}
pre{font-size:16px;line-height:1.5;background:#102f38;color:#e8f4f2;border-radius:12px;padding:22px;white-space:pre-wrap;overflow-wrap:anywhere}
.card{background:#fff;border-radius:16px;padding:30px 34px;margin:22px 0}
.small{font-size:16px;color:#4a6568}
.dark{background:#102f38;color:#ffffff;min-height:100vh}
.dark h1{color:#ffffff}
.dark p{color:#cfe3df}
</style></head><body>${inner}</body></html>`

async function mcpCall(body) {
  const res = await fetch(`${baseUrl}/mcp`, {
    method: 'POST', redirect: 'error',
    headers: { Accept: 'application/json, text/event-stream', 'Content-Type': 'application/json', Authorization: `Bearer ${mcpToken}` },
    body: JSON.stringify(body),
  })
  assert(res.ok, `MCP call failed with HTTP ${res.status}`)
  const text = await res.text()
  const dataLine = text.split('\n').filter((l) => l.startsWith('data:')).pop()
  return JSON.parse(dataLine ? dataLine.slice(5) : text)
}

async function mcpText(body) {
  const json = await mcpCall(body)
  const text = json?.result?.content?.[0]?.text
  assert(typeof text === 'string', 'MCP result has no text content')
  return JSON.parse(text)
}

async function main() {
  assert(outRaw !== chaptersPath && !existsSync(outRaw) && !existsSync(chaptersPath),
    'choose unused, distinct video and chapter paths')
  // The service mode is fixed at startup. Refuse a live workspace before
  // opening the browser, switching schemes or performing any review action.
  const workspace = await fetch(`${baseUrl}/api/workspace`, {
    headers: { Authorization: 'Basic ' + Buffer.from(`${reviewerId}:${reviewerPassword}`).toString('base64') },
    redirect: 'error', signal: AbortSignal.timeout(10000),
  })
  assert(workspace.ok && (await workspace.json()).mode === 'replay', 'requires a local replay workspace')
  process.umask(0o077)
  mkdirSync(dirname(outRaw), { recursive: true })
  const dir = mkdtempSync(resolve(dirname(outRaw), '.record-demo-'))
  let browser
  try {
    browser = await chromium.launch({
      executablePath: process.env.CHROMIUM_PATH || undefined,
      headless: true,
    })
    const context = await browser.newContext({
      httpCredentials: { origin: baseUrl, username: reviewerId, password: reviewerPassword },
      viewport: { width: 1280, height: 720 },
      recordVideo: { dir, size: { width: 1280, height: 720 } },
    })
    page = await context.newPage()
    await record(context)
  } finally {
    try {
      await browser?.close()
    } finally {
      // Remove only this run's private working files, including failed takes.
      rmSync(dir, { recursive: true, force: true })
    }
  }
}

async function record(context) {
  t0 = Date.now()

  // 0:00 Title card
  chapters.push({ t: 0, name: 'title', caption: 'Ripple — one shared engine, many welfare schemes · Packaged build replay · Synthetic data · Historical evidence where labelled' })
  await page.setContent(cardShell(`
    <main><div class="dark" style="border-radius:20px;padding:80px 70px 90px">
    <p><span class="pill">Packaged build replay</span><span class="pill">Synthetic data</span><span class="pill">Historical evidence where labelled</span></p>
    <h1>Ripple — one shared engine, many welfare schemes</h1>
    <p>A welfare help desk compares the full caseload after a rule change, explains every difference with citations, and leaves each decision with a human.</p>
    <p>Silent captioned recording · Transcript published alongside · No message is ever sent</p>
    </div></main>
    <div id="demo-caption" style="position:fixed;left:0;right:0;bottom:0;z-index:2147483647;background:#102f38;color:#ffffff;font:600 19px/1.4 system-ui,sans-serif;padding:12px 28px;text-align:center">Ripple — one shared engine, many welfare schemes · Packaged build replay · Synthetic data · Historical evidence where labelled</div>
  `))
  await dwell(8000)

  // Extensibility: India first, then switch the same replay to Ireland.
  await page.goto(`${baseUrl}/`, { waitUntil: 'networkidle' })
  assert(new URL(page.url()).origin === baseUrl, 'unexpected workspace redirect')
  await mark('extensibility', 'One engine, many schemes — starting with AB PM-JAY (India), then switching this replay to Ireland')
  await ensureScheme('pmjay')
  await waitHeaderIncludes('IN · AB PM-JAY')
  await waitBodyIncludes('Health coverage expands to seniors aged 70 and over', 'PM-JAY inbox headline')
  await dwell(4500)
  await page.locator('select[aria-label="Scheme"]').selectOption('ireland')
  await waitHeaderIncludes('IE · Ireland GP Visit Card (children)')
  await waitBodyIncludes('11 August 2023', 'Ireland evaluation date in header')
  await waitBodyIncludes('children aged 6 and 7', 'Irish inbox headline')
  await dwell(4500)

  // Ireland: historical gov.ie release, cited diff, preview, impact, approval.
  await mark('ireland-source', 'Ireland — historical gov.ie release in a pinned replay · Department of Health announcement')
  await dwell(2500)
  await page.getByRole('link', { name: 'Review amendment' }).click()
  await waitBodyIncludes('Irish GP Visit Card (children)', 'Irish rule review')
  await dwell(3500)
  await page.getByText('Compare complete expressions and citations').click()
  await page.waitForTimeout(800)
  assert((await bodyText()).includes('children aged under 8 in Ireland'), 'Irish citation passage not visible')
  await page.locator('blockquote').first().scrollIntoViewIfNeeded()
  await dwell(4500)

  await mark('ireland-preview', 'Ireland — run the preview: the cited rule is checked against all 200 synthetic cases before approval')
  await page.getByRole('button', { name: 'Run preview', exact: true }).click()
  await waitPreviewPassed()
  await dwell(3500)

  await mark('ireland-impact', 'Ireland — impact: 98 newly eligible · 100 unchanged · 2 unclear · 0 losing eligibility')
  await page.getByRole('link', { name: 'Preview impact' }).click()
  await page.locator('dl').first().waitFor({ state: 'visible', timeout: 30000 })
  await assertCounts([['Newly eligible', 98], ['Unchanged', 100], ['Unclear', 2], ['Losing eligibility', 0]])
  await dwell(3500)

  await mark('ireland-case-028', 'Ireland — SYN-IE-028 turns 8 on 11 August 2023: exact 8th birthday is outside “under 8”')
  let dialog = await openCase('SYN-IE-028')
  await dialog.getByText('Age 8 on 11 August 2023').waitFor({ state: 'visible', timeout: 30000 })
  await setCaption('Ireland — SYN-IE-028 turns 8 on 11 August 2023: exact 8th birthday is outside “under 8”')
  await dwell(6000)
  await closeDialog()

  await mark('ireland-case-034', 'Ireland — SYN-IE-034: date of birth missing, so the result stays unresolved')
  await page.locator('select[aria-label="Filter impact"]').selectOption('unclear')
  await page.waitForTimeout(800)
  dialog = await openCase('SYN-IE-034')
  await dialog.getByText('Registration guidance is unclear').waitFor({ state: 'visible', timeout: 30000 })
  assert((await dialog.innerText()).includes('Date of birth missing'), 'SYN-IE-034 should show missing date of birth')
  await setCaption('Ireland — SYN-IE-034: date of birth missing, so the result stays unresolved')
  await dwell(6000)
  await closeDialog()

  await mark('ireland-approval', 'Ireland — a human approves the exact previewed version in this replay (sign-off; nothing is sent)')
  await page.getByRole('link', { name: 'Rule review', exact: true }).click()
  await page.getByRole('button', { name: 'Approve amendment', exact: true }).waitFor({ state: 'visible', timeout: 30000 })
  const ieApprove = page.getByRole('button', { name: 'Approve amendment', exact: true })
  assert(await ieApprove.isEnabled(), 'Ireland approve button should be enabled after a passed preview')
  await ieApprove.click()
  await page.getByText('Amendment approved. The reviewed version is active').waitFor({ state: 'visible', timeout: 30000 })
  await dwell(4000)

  // India: switch back, preview, approve, SYN-003, clear hold, Malayalam draft.
  await mark('india-switch', 'India — switch the same replay back to AB PM-JAY · Evaluation date 29 October 2024')
  await ensureScheme('pmjay')
  await waitHeaderIncludes('IN · AB PM-JAY')
  await page.getByRole('link', { name: 'Rule review', exact: true }).click()
  await waitBodyIncludes('AB PM-JAY · Senior coverage', 'PM-JAY rule review')
  await dwell(3500)

  await mark('india-preview', 'India — PM-JAY senior expansion: run the preview before anyone approves')
  await page.getByRole('button', { name: 'Run preview', exact: true }).click()
  await waitPreviewPassed()
  await dwell(3000)

  await mark('india-approve', 'India — approve the reviewed amendment, then inspect the holds it creates')
  const inApprove = page.getByRole('button', { name: 'Approve amendment', exact: true })
  assert(await inApprove.isEnabled(), 'PM-JAY approve button should be enabled after a passed preview')
  await inApprove.click()
  await page.getByText('Amendment approved. The reviewed version is active').waitFor({ state: 'visible', timeout: 30000 })
  await dwell(3000)
  await page.getByRole('link', { name: 'Impact', exact: true }).click()
  await page.locator('dl').first().waitFor({ state: 'visible', timeout: 30000 })
  await assertCounts([['Newly eligible', 50], ['Unchanged', 149], ['Unclear', 1], ['Losing eligibility', 0]])
  await dwell(3500)

  await mark('india-case-003', 'India — SYN-003 turns 70 on the evaluation date: the cited expansion includes this household')
  await page.locator('select[aria-label="Filter impact"]').selectOption('newly_eligible')
  await page.waitForTimeout(800)
  dialog = await openCase('SYN-003')
  await dialog.getByText('Age 70 on 29 October 2024').waitFor({ state: 'visible', timeout: 30000 })
  await setCaption('India — SYN-003 turns 70 on the evaluation date: the cited expansion includes this household')
  await dwell(5500)
  await dialog.getByLabel('Reason for clearing the hold').fill('Verified the birthday against the cited age test')
  await dialog.getByRole('button', { name: 'Clear hold', exact: true }).click()
  await page.waitForFunction(() => document.body.innerText.includes('50 on hold'), null, { timeout: 30000 })
    .catch(() => { throw new Error('timeout waiting for 50 on hold after clearance') })
  await setCaption('India — hold cleared with a recorded reason: 51 holds become 50 in this replay')
  await dwell(4000)

  await mark('outreach', 'India — Malayalam draft (replay translator: simulated provider, case ID filled locally) · Approved, never sent')
  await page.getByRole('link', { name: 'Outreach', exact: true }).click()
  await page.getByRole('button', { name: 'Open draft', exact: true }).waitFor({ state: 'visible', timeout: 30000 })
  await page.getByRole('button', { name: 'Open draft', exact: true }).click()
  const ml = page.locator('blockquote[lang="ml"]')
  await ml.waitFor({ state: 'visible', timeout: 30000 })
  assert((await ml.innerText()).includes('SYN-003'), 'Malayalam draft should contain SYN-003')
  assert((await bodyText()).includes('demo/translate'), 'draft should identify the replay translator source')
  await ml.scrollIntoViewIfNeeded()
  await dwell(7000)
  await page.getByRole('button', { name: 'Approve draft', exact: true }).click()
  await page.getByText('Approved by').waitFor({ state: 'visible', timeout: 30000 })
  await page.getByRole('heading', { name: 'Approval history' }).scrollIntoViewIfNeeded().catch(() => {})
  await dwell(4500)

  // Evidence cards from recorded live traces (12–13 December 2026).
  await mark('evidence-wellknown', 'Evidence — Wellknown source check: SI 401/2023 and the gov.ie release matched official text (live trace, 13 Dec 2026)')
  await page.setContent(cardShell(`
    <main><p><span class="pill">Recorded live evidence</span><span class="pill">Source provenance</span></p>
    <h1>Wellknown receipt</h1>
    <div class="card"><h2>FetchRouter via Wellknown → official sources</h2>
    <p><strong>SI 401/2023, Article 2:</strong> all 37 words matched the official Irish text.</p>
    <p>Clause SHA-256 <code>4bcc843733d6…b272</code> · Official HTML <code>6aaa8e2954a0…0fdb</code></p>
    <p><strong>gov.ie Department of Health release:</strong> 32-word passage matched, no fallback.</p>
    <p>Matched passage SHA-256 <code>6478e5a6afb2…36ba</code> · Fresh page <code>642fe4e6bed4…c04d</code></p>
    <p class="small">From the 13 December 2026 live Ireland trace. Full digests and limits: docs/live-ireland.md · docs/discovery.md. This replay session itself stays offline.</p></div></main>
    <div id="demo-caption" style="position:fixed;left:0;right:0;bottom:0;z-index:2147483647;background:#102f38;color:#ffffff;font:600 19px/1.4 system-ui,sans-serif;padding:12px 28px;text-align:center">Evidence — Wellknown source check: SI 401/2023 and the gov.ie release matched official text (live trace, 13 Dec 2026)</div>
  `))
  await dwell(4500)
  await page.evaluate(() => window.scrollTo(0, 320))
  await dwell(4500)

  await mark('evidence-sandbox', 'Evidence — live extraction and sandbox traces: zero-cost model calls, sandboxes destroyed, results matched')
  await page.setContent(cardShell(`
    <main><p><span class="pill">Recorded live evidence</span><span class="pill">Extraction + sandbox</span></p>
    <h1>Extraction and sandbox receipts</h1>
    <div class="card"><h2>PM-JAY live trace · 12 December 2026</h2>
    <p>Model <code>subq-savant-1.4-free</code> via OpenCode Go, zero cost. Independent review <code>VERIFIED</code> · response hash <code>c7518269f2d3</code>.</p>
    <p>Sandcovery sandbox <code>sbx_…7e82b6</code> destroyed. Results SHA-256 <code>51ba7445c6bf…a27</code> — all 200 matched the offline evaluator (50 / 149 / 1).</p></div>
    <div class="card"><h2>Ireland live trace · 13 December 2026</h2>
    <p>Separate live run extracted the gov.ie rule and passed independent review (<code>VERIFIED</code>, hash <code>a1b2e433e2d1</code>). Sandbox <code>sbx_…7b9883</code> destroyed; results SHA-256 <code>3d4fadf16125…5f3</code> (98 / 100 / 2).</p>
    <p class="small">Shown in this video: the pinned historical replay workspace. The live traces above are separate recorded evidence — see docs/extraction.md, docs/sandbox-evidence.md and docs/live-ireland.md.</p></div></main>
    <div id="demo-caption" style="position:fixed;left:0;right:0;bottom:0;z-index:2147483647;background:#102f38;color:#ffffff;font:600 19px/1.4 system-ui,sans-serif;padding:12px 28px;text-align:center">Evidence — live extraction and sandbox traces: zero-cost model calls, sandboxes destroyed, results matched</div>
  `))
  await dwell(5500)
  await page.evaluate(() => window.scrollTo(0, 430))
  await dwell(5500)

  // MCP: live server-side calls, rendered. Token stays in the header only.
  const toolsJson = await mcpCall({ jsonrpc: '2.0', id: 1, method: 'tools/list' })
  const toolNames = (toolsJson?.result?.tools ?? []).map((t) => t.name)
  assert(toolNames.length === 9 && toolNames.includes('explain_case'), `tools/list should return 9 tools including explain_case, saw ${toolNames.length}`)
  const preview = await mcpText({ jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name: 'get_impact_preview', arguments: {} } })
  assert(preview.scheme === 'pmjay', `MCP envelope scheme should be pmjay, saw ${preview.scheme}`)
  const runId = preview.result.run_id
  assert(typeof runId === 'string' && runId.length > 8, 'get_impact_preview should return a run_id')
  const explained = await mcpText({ jsonrpc: '2.0', id: 3, method: 'tools/call', params: { name: 'explain_case', arguments: { run_id: runId, case_id: 'SYN-003' } } })
  assert(explained.scheme === 'pmjay', 'explain_case envelope scheme should be pmjay')
  assert(explained.result.case.id === 'SYN-003' && explained.result.new.verdict === 'eligible', 'explain_case SYN-003 should be eligible under the expansion')
  const renderLines = [
    `tools/list → 9 tools: ${toolNames.join(', ')}`,
    `get_impact_preview → ${JSON.stringify({ mode: preview.mode, scheme: preview.scheme, run_id: `${runId.slice(0, 12)}…`, counts: preview.result.counts })}`,
    `explain_case SYN-003 → ${JSON.stringify({
      scheme: explained.scheme,
      case: { id: explained.result.case.id, group: explained.result.case.group, held: explained.result.case.held },
      old_verdict: explained.result.old.verdict,
      new_verdict: explained.result.new.verdict,
      new_matched: explained.result.new.matched,
    })}`,
  ].join('\n\n')

  await mark('mcp', 'Independent assistant evidence — MCP tools/list and explain_case SYN-003, called live (envelope scheme=pmjay)')
  await page.setContent(cardShell(`
    <main><p><span class="pill">Independent assistant evidence</span><span class="pill">Live MCP call</span></p>
    <h1>MCP results</h1>
    <div class="card"><pre>${renderLines
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')}</pre>
    <p class="small">Called server-side by the recording script against this replay instance with a reviewer-scoped Bearer token; the token is never rendered. Browser-origin MCP calls are refused by design. The assistant can read and explain — it cannot approve, clear holds or send.</p></div></main>
    <div id="demo-caption" style="position:fixed;left:0;right:0;bottom:0;z-index:2147483647;background:#102f38;color:#ffffff;font:600 19px/1.4 system-ui,sans-serif;padding:12px 28px;text-align:center">Independent assistant evidence — MCP tools/list and explain_case SYN-003, called live (envelope scheme=pmjay)</div>
  `))
  await dwell(7000)
  await page.evaluate(() => window.scrollTo(0, 260))
  await dwell(7000)

  // Close card
  await mark('close', 'Synthetic data only · No measured public impact claim · Submission package and transcript linked in the repository')
  await page.setContent(cardShell(`
    <main><div class="dark" style="border-radius:20px;padding:80px 70px 90px">
    <h1>Ripple</h1>
    <p>One shared engine, many welfare schemes — with cited rules, compared impact and human sign-off at each step.</p>
    <p>Synthetic data only. This replay makes no measured public impact claim.</p>
    <p>Submission package: docs/submission.md · Walkthrough: docs/demo.md · Transcript: docs/demo/transcript.md</p>
    </div></main>
    <div id="demo-caption" style="position:fixed;left:0;right:0;bottom:0;z-index:2147483647;background:#102f38;color:#ffffff;font:600 19px/1.4 system-ui,sans-serif;padding:12px 28px;text-align:center">Synthetic data only · No measured public impact claim · Submission package and transcript linked in the repository</div>
  `))
  await dwell(8000)

  if (includeDeployed) {
    await mark('deployed-health', 'Deployed replay health endpoint — ripple.nryn.dev/health (separate from the local packaged replay above)')
    await page.goto('https://ripple.nryn.dev/health')
    await page.waitForFunction(() => document.body.innerText.includes('"status"'), null, { timeout: 30000 })
      .catch(() => { throw new Error('timeout waiting for deployed health response') })
    await setCaption('Deployed replay health endpoint — ripple.nryn.dev/health (separate from the local packaged replay above)')
    await dwell(5000)
  }

  const durationS = Math.round((Date.now() - t0) / 1000)
  const videoPath = await page.video().path()
  await context.close()
  const payload = { duration_s: durationS, chapters }
  assert(durationS < 180, 'submission limit is under 180s')
  copyFileSync(videoPath, outRaw, constants.COPYFILE_EXCL)
  writeFileSync(chaptersPath, `${JSON.stringify(payload, null, 2)}\n`, { flag: 'wx' })
  console.log(JSON.stringify(payload))
}

main().catch((error) => {
  let message = error.message
  for (const secret of [reviewerPassword, mcpToken]) message = message.replaceAll(secret, '[redacted]')
  console.error(`record-demo: ${message}`)
  process.exit(1)
})
