<script lang="ts">
  import { ArrowRight, ArrowUpRight } from '@lucide/svelte'
  import { describe, post, sourceURL, watch, type Mode, type Review, type Snapshot } from './review'

  let { data, mode = 'replay' }: { data: Review, mode?: Mode } = $props()
  const c = $derived(data.candidate)
  const missing = $derived(!c.old_policy.evidence.baseline?.passage ||
    !c.new_policy.evidence.baseline?.passage || !c.new_policy.evidence.expansion?.passage ||
    data.status === 'blocked')
  let active = $state('')
  let snapshot = $state<Snapshot>()
  let connection = $state('')
  let pending = $state(false)
  let problem = $state('')
  let approved = $state(false)
  const resolved = $derived(approved || data.status === 'active')
  const current = $derived(active || data.latest)
  const passed = $derived(snapshot?.status === 'done' && snapshot.run_id === current && snapshot.revision === 6 && !!snapshot.counts)
  const allowed = $derived(passed && !pending && !problem && !missing && data.status === 'pending' && !resolved)

  $effect(() => {
    if (current && !resolved) return watch(current, mode, s => snapshot = s, c => connection = c)
  })
  const titles: Record<string, string> = {
    pmjay: 'AB PM-JAY · Senior coverage',
    ireland: 'Irish GP Visit Card (children)',
  }
  const source = $derived(sourceURL(mode, c.new_policy.evidence.expansion?.location ?? ''))
  const sourceLabel = $derived(source?.includes('gov.ie') ? 'Department of Health release'
    : source ? 'PIB release' + (mode === 'replay' ? ' · Background, paragraph 1' : '') : 'Official release')

  async function run() {
    pending = true
    problem = ''
    try {
      const result = await post('/api/runs')
      snapshot = undefined
      active = result.run_id
    } catch { problem = 'Could not start the preview. Reload to check the latest run.' }
    finally { pending = false }
  }
  async function approve() {
    if (!allowed) return
    pending = true
    try {
      const result = await post('/api/approve', {
        branch: c.branch, base_commit: c.base_commit, candidate_commit: c.candidate_commit, run_id: current,
      })
      if (result.status !== 'active' || result.id !== c.candidate_commit) throw new Error()
      approved = true
    } catch { problem = 'Approval could not be confirmed. Reload and check the latest amendment.' }
    finally { pending = false }
  }
</script>

<section>
  <div class="row">
    <h2>{titles[c.scheme ?? ''] ?? 'Amendment under review'}</h2>
    <span class="status">{resolved ? 'Approved' : 'Needs review'}</span>
  </div>
  <p>Effective {c.new_policy.effective_from}{mode === 'replay' ? ' in this replay' : ''}.
    {#if data.dated_by}{data.dated_by} supplied this date. Check it against the release.{/if}</p>
  <div class="pair">
    <article>
      <h3>Earlier rule</h3>
      <p>Keep the established coverage result for each household.</p>
      <small>Effective {c.old_policy.effective_from}</small>
    </article>
    <article>
      <h3>Proposed rule</h3>
      <p>{describe(c.new_policy)}</p>
      <small>{c.changes.map(change => change.clause_id + ' · ' + change.kind).join(', ')}</small>
    </article>
  </div>
  <details>
    <summary>Compare complete expressions and citations</summary>
    <div class="pair">
      {#each [c.old_policy, c.new_policy] as policy, i}
        <div>
          <h3>{i ? 'Proposed' : 'Earlier'}</h3>
          <code>{i ? c.candidate_commit : c.base_commit}</code>
          <pre>{JSON.stringify(policy, null, 2)}</pre>
        </div>
      {/each}
    </div>
  </details>
  {#if missing}
    <p role="alert">Approval blocked. A required clause or its source is unavailable.</p>
  {:else}
    <blockquote>“{c.new_policy.evidence.expansion.passage}”</blockquote>
    {#if source}
      <a href={source} target="_blank" rel="noreferrer">{sourceLabel} <ArrowUpRight size={17}/></a>
    {:else}
      <span>{sourceLabel}</span>
    {/if}
  {/if}
</section>
<section>
  <div class="row"><h2>Preview checks</h2><a href="#impact">Preview impact <ArrowRight size={18}/></a></div>
  {#if data.status === 'fixture'}
    <p>Read-only example. Open the authenticated workspace to run checks and approve.</p>
  {:else if resolved}
    <p role="status">Amendment approved. The reviewed version is active in this {mode === 'replay' ? 'replay' : 'workspace'}.</p>
  {:else if data.status !== 'pending'}
    <p role="alert">Approval unavailable. Check the current amendment and evidence.</p>
  {:else}
    <p>Signed in as <strong>{data.reviewer}</strong> · {mode === 'replay' ? 'Offline sandbox replay' : 'Live sandbox'}</p>
    {#if passed}
      <p role="status">Validation and tests passed. Results matched the independent offline run.</p>
      <p>Inputs staged · Evaluation complete · Output verified · Cleanup confirmed</p>
      <p>{snapshot?.counts?.unclear} unclear case(s) require separate review before outreach.</p>
    {:else if connection === 'failed'}
      <p role="alert">Connection lost. Reload to check the latest run.</p>
    {:else if snapshot?.status === 'failed' || snapshot?.status === 'interrupted'}
      <p role="alert">Preview {snapshot.status}. Approval requires a verified result.</p>
    {:else if current}
      <p role="status">Preview · {snapshot?.stage ?? 'connecting'} · {connection}</p>
    {:else}
      <p>Run the synthetic cases and boundary checks before approval.</p>
    {/if}
    {#if problem}<p role="alert">{problem}</p>{/if}
    {#if problem || connection === 'failed'}
      <button class="action" onclick={() => location.reload()}>Reload review</button>
    {:else}
      <button class="action" onclick={run} disabled={pending || missing || (!!current && (!snapshot || snapshot.status === 'running'))}>Run preview</button>
    {/if}
    <button class="action" onclick={approve} disabled={!allowed}>Approve amendment</button>
  {/if}
</section>

<style>
  .pair { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:18px; margin-top:22px }
  article { background:#f4f7f7; border-radius:12px; padding:18px }
  article + article { background:#e6f5f3 }
  h3 { margin:0 }
  small { display:block; margin-top:14px; color:#36615e }
  summary { cursor:pointer; font-weight:700; margin:24px 0 0; color:#00645e; scroll-margin-top:160px }
  pre,code { white-space:pre-wrap; overflow-wrap:anywhere; font-size:14px }
  button { margin-right:10px }
  button:disabled { cursor:not-allowed; background:#e5ecec; color:#57676e; box-shadow:none }
  [role=alert] { color:#9d331d; font-weight:650; margin-top:16px }
  @media(max-width:740px) { .pair { grid-template-columns:minmax(0,1fr) } }
</style>
