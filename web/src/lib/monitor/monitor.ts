import { withScheme } from '../workspace'

export type Source = {
  mode: string
  every_seconds: number
  last_check: null | {
    started_at: string, finished_at?: string, succeeded_at?: string
    outcome: string, listed: number, found: number, failed: number, remaining: number
  }
  documents: { id: string, url: string, sha256: string, status: string, excerpt: string, published_at?: string, discovered_at: string }[]
}

async function read(res: Response): Promise<Source> {
  if (!res.ok) throw new Error('Source status unavailable')
  const data = await res.json()
  // Never show another mode's documents as live.
  if (data.mode !== 'live' || !Array.isArray(data.documents)) throw new Error('Unexpected source status')
  return data
}

export async function source() {
  return read(await fetch(withScheme('/api/monitor'), { signal: AbortSignal.timeout(10000), cache: 'no-store' }))
}

// Returns null if it is too soon for another check. The server stops a
// check after a minute, so wait slightly longer for its answer.
export async function check() {
  const res = await fetch(withScheme('/api/monitor'), { method: 'POST', headers: { 'Idempotency-Key': crypto.randomUUID() }, signal: AbortSignal.timeout(75000) })
  return res.status === 429 ? null : read(res)
}

const format = new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short', timeZone: 'Asia/Kolkata' })
export const when = (time: string) => format.format(new Date(time)) + ' IST'

const plural = (n: number, word: string) => n + ' ' + word + (n === 1 ? '' : 's')

export function outcome(s: Source) {
  const c = s.last_check
  if (!c) return 'Not checked yet'
  switch (c.outcome) {
    case 'running': return 'Checking now'
    case 'unavailable': return 'The official listing could not be read'
    case 'needs_review': return 'The official listing could not be understood and needs a manual check'
    case 'failed': return 'The check failed inside Ripple. Ask the operator to read the service log.'
    case 'interrupted': return 'The last check was interrupted'
  }
  const parts = [c.listed ? plural(c.listed, 'release') + ' listed' : 'No releases listed', c.found + ' new']
  if (c.failed) parts.push(c.failed + ' could not be read')
  if (c.remaining) parts.push(c.remaining + ' left for the next check')
  return parts.join(' · ')
}

export type Release = Source['documents'][number]

export async function verify(d: Release) {
  if (!d.id || !/^[0-9a-f]{64}$/.test(d.sha256)) throw new Error('Invalid release')
  const res = await fetch(withScheme('/api/monitor/' + encodeURIComponent(d.id) + '/' + d.sha256 + '/verify'), {
    method: 'POST', headers: { 'Idempotency-Key': crypto.randomUUID() }, signal: AbortSignal.timeout(55000),
  })
  if (res.status === 429) return 'One verification per minute. Please try later.'
  if (res.status === 409) return 'The official archive could not be verified. Check the source before review.'
  if (!res.ok) throw new Error('Verification failed')
  const v = await res.json()
  if (v.id !== d.id || v.sha256 !== d.sha256) throw new Error('Unexpected release')
  if (v.fallback === 'direct_official_retrieval') {
    const detail = v.reason ? ' (' + v.reason + ')' : ''
    return 'Direct official retrieval. ' + (v.provider || 'Wellknown') + ' could not confirm the passage' + detail + '.'
  }
  if (v.fallback || !v.provider || !Number.isInteger(v.matched_words) || v.matched_words <= 0) throw new Error('Unexpected verification')
  return v.provider + ' matched a passage of ' + v.matched_words + ' words in this archived release.'
}
