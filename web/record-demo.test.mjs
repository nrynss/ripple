// node --test record-demo.test.mjs — loopback only, no browser or provider.
import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { promisify } from 'node:util'

test('recording fails closed before any switch, approval or browser navigation', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'ripple-recorder-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const calls = []
  let response = 'live'
  const server = createServer((req, res) => {
    calls.push([req.method, req.url, req.headers.authorization])
    if (response === 'redirect') res.writeHead(302, { Location: '/other' })
    res.end(JSON.stringify({ mode: response }))
  })
  await new Promise((resolve, reject) => server.once('error', reject).listen(0, '127.0.0.1', resolve))
  t.after(() => server.close())
  const base = 'http://127.0.0.1:' + server.address().port
  const out = join(dir, 'capture.webm')
  const password = 'demo-test-password'
  const token = 'demo-test-token'
  async function refused(url, reason) {
    await assert.rejects(promisify(execFile)(process.execPath, ['record-demo.mjs'], {
      cwd: import.meta.dirname, timeout: 10000,
      env: {
        DEMO_BASE_URL: url, DEMO_OUT_RAW: out, DEMO_REVIEWER_ID: 'fixture',
        DEMO_REVIEWER_PASSWORD: password, DEMO_MCP_TOKEN: token,
        CHROMIUM_PATH: join(dir, 'missing-browser'),
      },
    }), (e) => {
      assert.match(e.stderr, reason)
      for (const secret of [password, token]) assert(!e.stderr.includes(secret))
      return true
    })
  }
  for (const url of ['https://example.invalid', base + '/path', base + '?' + token,
    base.replace('127.', 'user@127.'), base.replace('127.0.0.1', '127.0.0.1.invalid')]) {
    await refused(url, /loopback HTTP origin/)
  }
  assert.deepEqual(calls, [])
  await refused(base, /requires a local replay workspace/)
  response = 'redirect'
  await refused(base, /fetch failed/)
  response = 'replay'
  await refused(base + '/', /missing-browser/)
  assert.deepEqual(readdirSync(dir), [])
  writeFileSync(out, 'existing')
  await refused(base, /unused, distinct/)
  const expected = ['GET', '/api/workspace', 'Basic ' + Buffer.from('fixture:' + password).toString('base64')]
  assert.deepEqual(calls, [expected, expected, expected])
})
