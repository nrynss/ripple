import { api } from '@nrynss/chaaya/keel'
import { isRecord } from '@nrynss/chaaya/core'
import fixtureURL from '../../testdata/cases/answers.json?url&no-inline'

export const groups = {
  newly_eligible: 'Newly eligible',
  unchanged: 'Unchanged',
  unclear: 'Unclear',
  losing_eligibility: 'Losing eligibility',
}
type Verdict = 'eligible' | 'ineligible' | 'unknown'
export type Group = keyof typeof groups
export type Answer = {
  id: string
  synthetic: true
  old: Verdict
  new: Verdict
  group: Group
}

function isAnswer(row: unknown): row is Answer {
  const verdict = (v: unknown) => v === 'eligible' || v === 'ineligible' || v === 'unknown'
  return isRecord(row) && row.synthetic === true &&
    typeof row.id === 'string' && /^SYN-\d+$/.test(row.id) &&
    verdict(row.old) && verdict(row.new) &&
    typeof row.group === 'string' && Object.hasOwn(groups, row.group)
}

export async function loadAnswers(): Promise<Answer[]> {
  const data = await api<unknown>(fixtureURL, { timeoutMs: 10000 })
  if (!Array.isArray(data) || !data.every(isAnswer)) {
    throw new Error('Invalid synthetic dataset')
  }
  return data
}
