import { createEventStream } from '@nrynss/chaaya/core'
import { currentScheme, formatDate, withScheme } from '../workspace'
import oldPolicy from '../../../../testdata/rules/old-policy.json'
import newPolicy from '../../../../testdata/rules/new-policy.json'

export type Mode = 'replay' | 'live'
type Expression = { op: string, field?: string, value?: unknown, children?: Expression[] }
type Policy = {
  expression: Expression
  effective_from: string
  evidence: Record<string, { passage: string, location: string, source_sha256: string }>
}
type Candidate = {
  scheme?: string
  old_policy: Policy, new_policy: Policy, branch: string, base_commit: string, candidate_commit: string
  changes: { clause_id: string, kind: string }[]
}
export type Revision = {
  revised: boolean, release_id: string, url: string
  cited_sha256: string, cited_text_sha256: string
  cited_published_at: string, cited_discovered_at: string
  latest_sha256: string, latest_text_sha256: string
  latest_published_at: string, latest_discovered_at: string
}
export type Review = {
  candidate: Candidate, reviewer: string, latest: string, status: string, dated_by?: string
  revision?: Revision
}

// Monitor timestamps are instants (the source's stated publication time and
// this service's discovery times, in differing zones). Render them in UTC so
// the cited and latest times stay comparable in any browser timezone.
export function formatTimestamp(iso?: string) {
  if (!iso) return ''
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const pad = (n: number) => String(n).padStart(2, '0')
  const civil = `${date.getUTCFullYear()}-${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())}`
  return `${formatDate(civil)}, ${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())} UTC`
}
export type Snapshot = {
  run_id: string, scheme?: string, revision: number, stage: string, mode: string
  status: 'running' | 'done' | 'failed' | 'interrupted'
  counts?: Record<string, number>
}

// Say what the proposed expression does, and nothing it does not.
export function describe(policy: Policy) {
  const [prior, added, ...rest] = policy.expression.children ?? []
  if (policy.expression.op === 'any' && !rest.length && prior?.field === 'previously_eligible' && prior.value === true &&
      added?.field === 'age_on_date' && added.op === 'gte') {
    return `Keep earlier coverage and include everyone aged ${added.value} or older.`
  }
  return 'Compare the complete expressions below.'
}

// A citation's location leads with the publisher's canonical URL for either
// recorded source; anything after the first space is a human locator, not
// part of the address. Only HTTPS URLs are linked.
export function sourceURL(mode: Mode, location: string) {
  void mode
  if (typeof location !== 'string') return undefined
  const url = location.trim().split(/\s+/)[0]
  try {
    return new URL(url).protocol === 'https:' ? url : undefined
  } catch {
    return undefined
  }
}

export async function review(scheme = currentScheme()): Promise<Review> {
  const url = scheme ? '/api/review?scheme=' + encodeURIComponent(scheme) : '/api/review'
  const res = await fetch(url, { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10000) })
  // Vite serves the standalone, read-only example without a Go API.
  if (!scheme && res.status === 404) return {
    status: 'fixture', reviewer: '', latest: '',
    candidate: {
      old_policy: oldPolicy, new_policy: newPolicy, base_commit: '', candidate_commit: '', branch: '',
      changes: [{ clause_id: 'expansion', kind: 'added' }],
    },
  }
  if (!res.ok) throw new Error('Review unavailable')
  const data = await res.json()
  if (scheme && data.candidate?.scheme !== scheme) throw new Error('Mismatched review')
  if (data.status === 'none') throw new Error('No amendment')
  return data
}

// The server's own explanation, which is fixed text safe to show.
export class Refused extends Error {}

export async function post(path: string, body?: unknown, timeoutMs = 15000) {
  const res = await fetch(withScheme(path), {
    method: 'POST', headers: { 'Idempotency-Key': crypto.randomUUID(), 'Content-Type': 'application/json' },
    body: JSON.stringify(body), signal: AbortSignal.timeout(timeoutMs),
  })
  if (res.status >= 400 && res.status < 500) throw new Refused((await res.text()).trim().slice(0, 300))
  // A proxy can fail after the service accepted the request.
  if (!res.ok) throw new Error('Unconfirmed')
  return res.json()
}

export function watch(id: string, mode: Mode, update: (s: Snapshot) => void, connection: (c: string) => void) {
  let revision = 0
  const base = '/api/runs/' + encodeURIComponent(id)
  const stream = createEventStream(withScheme(base + '/events'), {
    events: ['progress', 'done', 'failed', 'interrupted'],
    maxEvents: 8,
    async catchUp() {
      const response = await fetch(withScheme(base + '/snapshot'), { signal: AbortSignal.timeout(8000) })
      if (response.ok) return [{ id: 0, name: 'progress', data: await response.text() }]
    },
    onFrame(frame) {
      const next: Snapshot = JSON.parse(frame.data)
      if (next.run_id !== id || next.mode !== mode || !Number.isSafeInteger(next.revision) || next.revision <= revision) return
      revision = next.revision
      update(next)
      if (next.status !== 'running') stream.close()
    },
  })
  const unsubscribe = stream.subscribe(() => connection(stream.connection))
  const detach = stream.attach()
  return () => { unsubscribe(); detach() }
}
