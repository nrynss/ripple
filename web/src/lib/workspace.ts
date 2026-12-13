export type SchemeInfo = {
  id: string, name: string, jurisdiction: string, evaluation_date: string
}

export type Workspace = {
  mode: 'replay' | 'live'
  amendment: boolean
  approved?: boolean
  unavailable: { capability: string, reason: string }[]
  scheme?: string
  name?: string
  jurisdiction?: string
  evaluation_date?: string
  schemes?: SchemeInfo[]
}

// The scheme the browser currently believes is active. Responses without a
// scheme (older servers, standalone example) leave it unset, and every
// request stays unparameterised exactly as before.
let current = ''
// Latest-call-wins sequence for switchScheme: a slow earlier switch response
// landing after a newer one must not re-pin `current` to its stale scheme,
// or every later request would be stamped with the wrong ?scheme= and
// refused as stale. Only the most recent switch may set the pin.
let switchSeq = 0

export function currentScheme() {
  return current
}

export function setCurrentScheme(id: string) {
  switchSeq++
  current = id
}

export function withScheme(path: string) {
  if (!current || /[?&]scheme=/.test(path)) return path
  return path + (path.includes('?') ? '&' : '?') + 'scheme=' + encodeURIComponent(current)
}

// Civil date formatting from YYYY-MM-DD parts: no Date parsing, so no
// timezone can shift the day.
const months = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']

export function formatDate(iso?: string) {
  if (!iso) return ''
  const [year, month, day] = iso.split('-').map(Number)
  if (!year || !month || !day || month < 1 || month > 12) return iso
  return `${day} ${months[month - 1]} ${year}`
}

export async function workspace(scheme?: string): Promise<Workspace> {
  const seq = switchSeq
  const path = scheme ? '/api/workspace?scheme=' + encodeURIComponent(scheme) : withScheme('/api/workspace')
  const res = await fetch(path, { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10000), cache: 'no-store' })
  if (!res.ok) throw new Error('Workspace unavailable')
  const data = await res.json()
  if ((data.mode !== 'replay' && data.mode !== 'live') || !Array.isArray(data.unavailable)) throw new Error('Unknown mode')
  // A switch landing while this read was in flight wins the pin; a stale
  // workspace response must not re-pin the previous scheme.
  if (seq === switchSeq && typeof data.scheme === 'string' && data.scheme) current = data.scheme
  return data
}

export async function switchScheme(id: string): Promise<Workspace> {
  const seq = ++switchSeq
  const res = await fetch('/api/scheme', {
    method: 'POST', headers: { 'Idempotency-Key': crypto.randomUUID(), 'Content-Type': 'application/json' },
    body: JSON.stringify({ scheme: id }), signal: AbortSignal.timeout(15000),
  })
  if (!res.ok) throw new Error('Scheme switch unavailable')
  const data = await res.json()
  if (seq === switchSeq && typeof data.scheme === 'string' && data.scheme) current = data.scheme
  return data
}

export type Extraction = {
  id: string, release_id: string, url?: string, effective_from?: string, reviewer: string
  status: string, stage: string, reason?: string, started_at: string
}

export async function extractions(): Promise<Extraction[]> {
  const res = await fetch(withScheme('/api/amendments'), { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10000), cache: 'no-store' })
  if (!res.ok) throw new Error('Extractions unavailable')
  return res.json()
}
