import { createEventStream } from '@nrynss/chaaya/core'
import oldPolicy from '../../../../testdata/rules/old-policy.json'
import newPolicy from '../../../../testdata/rules/new-policy.json'

type Policy = {
  expression: unknown
  effective_from: string
  evidence: Record<string, { passage: string, location: string, source_sha256: string }>
}
type Candidate = {
  old_policy: Policy, new_policy: Policy, branch: string, base_commit: string, candidate_commit: string
  changes: { clause_id: string, kind: string }[]
}
export type Review = {
  candidate: Candidate, reviewer: string, latest: string, status: string
}
export type Snapshot = {
  run_id: string, revision: number, stage: string, mode: string
  status: 'running' | 'done' | 'failed' | 'interrupted'
  counts?: Record<string, number>
}

export async function review(): Promise<Review> {
  const res = await fetch('/api/review', { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10000) })
  // Vite serves the standalone, read-only example without a Go API.
  if (res.status === 404) return {
    status: 'fixture', reviewer: '', latest: '',
    candidate: {
      old_policy: oldPolicy, new_policy: newPolicy, base_commit: '', candidate_commit: '', branch: '',
      changes: [{ clause_id: 'expansion', kind: 'added' }],
    },
  }
  if (!res.ok) throw new Error('Review unavailable')
  const data = await res.json()
  if (data.status === 'none') throw new Error('No amendment')
  return data
}

export async function post(path: string, body?: unknown) {
  const res = await fetch(path, {
    method: 'POST', headers: { 'Idempotency-Key': crypto.randomUUID(), 'Content-Type': 'application/json' },
    body: JSON.stringify(body), signal: AbortSignal.timeout(15000),
  })
  if (!res.ok) throw new Error('Refresh the review')
  return res.json()
}

export function watch(id: string, update: (s: Snapshot) => void, connection: (c: string) => void) {
  let revision = 0
  const base = '/api/runs/' + encodeURIComponent(id)
  const stream = createEventStream(base + '/events', {
    events: ['progress', 'done', 'failed', 'interrupted'],
    maxEvents: 8,
    async catchUp() {
      const response = await fetch(base + '/snapshot', { signal: AbortSignal.timeout(8000) })
      if (response.ok) return [{ id: 0, name: 'progress', data: await response.text() }]
    },
    onFrame(frame) {
      const next: Snapshot = JSON.parse(frame.data)
      if (next.run_id !== id || next.mode !== 'replay' || !Number.isSafeInteger(next.revision) || next.revision <= revision) return
      revision = next.revision
      update(next)
      if (next.status !== 'running') stream.close()
    },
  })
  const unsubscribe = stream.subscribe(() => connection(stream.connection))
  const detach = stream.attach()
  return () => { unsubscribe(); detach() }
}
