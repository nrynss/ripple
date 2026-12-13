import policy from '../../../../testdata/rules/new-policy.json'
import { groups, type Answer, type Group } from '../../fixtures'
import { review } from '../review/review'
import { withScheme } from '../workspace'

export type Row = { id: string, decision_id?: string, group: Group, held: boolean }
export type Summary = { run_id: string, active: boolean, cases: Row[], counts: Record<Group, number> }
type Evidence = Record<string, { passage: string, location: string }>
type Result = { verdict: string, matched: string[], failed: string[], missing: string[] }
export type Guidance = {
  follow_up: string, title: string, body: string, link?: string, link_label?: string
}
export type Detail = Row & {
  run_id: string, date_of_birth: string | null, old: Result, new: Result,
  old_evidence: Evidence, new_evidence: Evidence, hold_reason?: string,
  previous_verdict?: string, cleared_by?: string, clearance_reason?: string,
  guidance?: Guidance
}

async function get<T>(path: string): Promise<T> {
  const response = await fetch(withScheme(path), { signal: AbortSignal.timeout(10000), cache: 'no-store' })
  if (!response.ok) throw new Error('Unavailable')
  return response.json()
}

export const keys = Object.keys(groups) as Group[]
export async function summary(answers: Answer[]): Promise<Summary | null> {
  const state = await review()
  if (state.status === 'fixture') {
    return {
      run_id: '', active: false, cases: answers.map(({ id, group }) => ({ id, group, held: false })),
      counts: Object.fromEntries(keys.map(k => [k, answers.filter(a => a.group === k).length])) as Record<Group, number>,
    }
  }
  const data = await get<Summary>('/api/impact')
  if (!data.run_id) return null
  if (keys.some(k => data.cases.filter(r => r.group === k).length !== data.counts[k]) ||
      data.cases.some(r => !Object.hasOwn(groups, r.group)) ||
      new Set(data.cases.map(r => r.id)).size !== data.cases.length) throw new Error('Invalid groups')
  return data
}

export function caseURL(run: string, id: string) {
  // get and post add the scheme after any action suffix.
  return '/api/runs/' + encodeURIComponent(run) + '/cases/' + encodeURIComponent(id)
}

export function age(dob: string, evaluationDate = '2024-10-29') {
  // Each replay fixes its own civil evaluation date, independent of timezone.
  return Number(evaluationDate.slice(0, 4)) - Number(dob.slice(0, 4)) - Number(dob.slice(5) > evaluationDate.slice(5))
}

export async function detail(run: string, row: Row, answers: Answer[]): Promise<Detail> {
  if (run) {
    const d = await get<Detail>(caseURL(run, row.id))
    if (d.id !== row.id || d.run_id !== run || d.group !== row.group) throw new Error('Mismatched case')
    return d
  }
  // Standalone Vite fixture (PM-JAY only) shows the hand-labelled key and
  // public passages. A server run above always takes the server detail path.
  const { default: cases } = await import('../../../../testdata/cases/cases.json')
  const answer = answers.find(a => a.id === row.id)
  const data = cases.find(a => a.id === row.id)
  if (!answer || !data) throw new Error('Missing fixture')
  const birth = data.date_of_birth
  const old = { verdict: answer.old, matched: data.previously_eligible ? ['baseline'] : [],
    failed: data.previously_eligible ? [] : ['baseline'], missing: [] }
  const next = { ...old, verdict: answer.new, matched: [...old.matched], failed: [...old.failed], missing: birth ? [] : ['date_of_birth'] }
  if (birth) (age(birth) >= 70 ? next.matched : next.failed).push('expansion')
  return { ...row, run_id: '', date_of_birth: birth, old, new: next,
    old_evidence: { baseline: policy.evidence.baseline }, new_evidence: policy.evidence }
}
