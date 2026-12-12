export type Workspace = {
  mode: 'replay' | 'live'
  amendment: boolean
  unavailable: { capability: string, reason: string }[]
}

export async function workspace(): Promise<Workspace> {
  const res = await fetch('/api/workspace', { headers: { Accept: 'application/json' }, signal: AbortSignal.timeout(10000), cache: 'no-store' })
  if (!res.ok) throw new Error('Workspace unavailable')
  const data = await res.json()
  if ((data.mode !== 'replay' && data.mode !== 'live') || !Array.isArray(data.unavailable)) throw new Error('Unknown mode')
  return data
}
