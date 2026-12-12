export type Workspace = {
  mode: 'replay' | 'live'
  amendment: boolean
  approved?: boolean
  unavailable: { capability: string, reason: string }[]
}

export async function workspace(): Promise<Workspace> {
  const res = await fetch('/api/workspace', { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10000), cache: 'no-store' })
  if (!res.ok) throw new Error('Workspace unavailable')
  const data = await res.json()
  if ((data.mode !== 'replay' && data.mode !== 'live') || !Array.isArray(data.unavailable)) throw new Error('Unknown mode')
  return data
}

export type Extraction = {
  id: string, release_id: string, effective_from?: string, reviewer: string
  status: string, stage: string, reason?: string, started_at: string
}

export async function extractions(): Promise<Extraction[]> {
  const res = await fetch('/api/amendments', { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10000), cache: 'no-store' })
  if (!res.ok) throw new Error('Extractions unavailable')
  return res.json()
}

export const releaseURL = (id: string) =>
  'https://www.pib.gov.in/PressReleasePage.aspx?PRID=' + encodeURIComponent(id) + '&lang=1&reg=3'
