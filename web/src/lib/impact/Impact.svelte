<script lang="ts">
  import { ChevronRight, X } from '@lucide/svelte'
  import { groups, type Group, type Answer } from '../../fixtures'
  import { age, caseURL, detail, keys, summary, type Detail, type Row } from './impact'
  import { post, sourceURL, type Mode } from '../review/review'
  import { formatDate } from '../workspace'

  let { answers, mode = 'replay', schemeId, evaluationDate = '2024-10-29' }: { answers: Answer[], mode?: Mode, schemeId?: string, evaluationDate?: string } = $props()
  const title = $derived(schemeId === 'ireland' ? 'Irish GP Visit Card (children)' : 'AB PM-JAY')
  const load = () => summary(answers)
  let request = $state(load())
  let filter = $state<Group | ''>('')
  let modal: HTMLDialogElement
  let selected = $state<Row>()
  let pending = $state<Promise<Detail>>()
  let reason = $state('')
  let error = $state(false)
  let saving = $state(false)

  function open(run: string, row: Row) {
    selected = row
    pending = detail(run, row, answers)
    reason = ''
    error = false
    modal.showModal()
    modal.scrollTop = 0
  }
  function reset() {
    selected = undefined
    pending = undefined
    reason = ''
    error = false
    if (modal.open) modal.close()
  }
  async function clear(d: Detail) {
    if (saving || !reason.trim()) return
    saving = true
    error = false
    const current = pending
    try {
      await post(caseURL(d.run_id, d.id) + '/clear', { reason: reason.trim() })
      if (pending === current) reset()
      request = load()
    } catch {
      if (pending === current) error = true
    } finally {
      saving = false
    }
  }
</script>

{#await request}
  <section role="status">Loading impact…</section>
{:then view}
  {#if !view}
    <section><h2>No verified preview available</h2>
      <p>Run a preview from rule review to inspect your cases.</p>
      <a class="action" href="#review">Review amendment</a>
    </section>
  {:else}
    <section>
      <div class="row"><h2>{title}</h2><span class="status">{view.active ? 'Approved' : view.run_id ? 'Verified preview' : 'Expected outcomes'}</span></div>
      <p>{view.cases.length} synthetic households{view.active ? ' · ' + view.cases.filter(c => c.held).length + ' on hold' : ''}</p>
      <div class="bar" aria-hidden="true">
        {#each keys as key}<span class={key} style:flex-grow={view.counts[key]}></span>{/each}
      </div>
      <dl>
        {#each keys as key}
          <div><dt><i class={key}></i>{groups[key]}</dt><dd>{view.counts[key]}</dd></div>
        {/each}
      </dl>
    </section>
    <section>
      <div class="row">
        <h2>Households</h2>
        <select aria-label="Filter impact" bind:value={filter} onchange={reset}>
          <option value="">All groups</option>
          {#each keys as key}<option value={key}>{groups[key]}</option>{/each}
        </select>
      </div>
      <ul>
        {#each view.cases.filter(r => !filter || r.group === filter) as row (row.id)}
          <li><button class="case" onclick={() => open(view.run_id, row)}>
            <strong>{row.id}</strong><span><i class={row.group}></i>{groups[row.group]}</span>
            {#if row.held}<span class="status">On hold</span>{/if}
            <ChevronRight size={18}/>
          </button></li>
        {:else}
          <li>No households in this group.</li>
        {/each}
      </ul>
    </section>
  {/if}
{:catch}
  <section><p role="alert">Impact unavailable.</p><button class="action" onclick={() => request = load()}>Try again</button></section>
{/await}

<dialog bind:this={modal} oncancel={reset} aria-labelledby="case-heading">
  <div class="drawer">
    <div class="head">
      <div><div class="label">Synthetic household · {mode === 'replay' ? 'Replay' : 'Live'}</div><h2 id="case-heading">{selected?.id}</h2></div>
      <button class="close" aria-label="Close case" onclick={reset}><X/></button>
    </div>
    {#if selected && pending}
      {#await pending}
        <p role="status">Loading case…</p>
      {:then d}
        <p>{groups[d.group]} · {d.date_of_birth ? 'Age ' + age(d.date_of_birth, evaluationDate) + ' on ' + formatDate(evaluationDate) : 'Date of birth missing'}</p>
        {#if d.guidance}
          {@const followUp = ({ register: 'Registration needed', extended: 'Card extended automatically', none: 'No follow-up needed', unclear: 'Follow-up unclear' } as Record<string, string>)[d.guidance.follow_up] ?? d.guidance.follow_up}
          <section class="guidance" aria-labelledby="case-guidance-heading">
            <h3 id="case-guidance-heading">{d.guidance.title}</h3>
            <p>{d.guidance.body}</p>
            <p>Follow-up: {followUp}</p>
            {#if d.guidance.link}
              <p><a href={d.guidance.link} target="_blank" rel="noreferrer">{d.guidance.link_label ?? d.guidance.link} ↗</a></p>
            {/if}
          </section>
        {/if}
        {#if d.previous_verdict}<p>Previous decision · {d.previous_verdict}</p>{/if}
        {#each [{ name: 'Earlier rule', result: d.old, refs: d.old_evidence }, { name: 'Expansion', result: d.new, refs: d.new_evidence }] as phase}
          <h3>{phase.name} · {phase.result.verdict}</h3>
          {#if phase.result.missing.length}<p>Missing facts · {phase.result.missing.map(f => f.replaceAll('_',' ')).join(', ')}</p>{/if}
          {#each Object.entries(phase.refs) as [id, citation]}
            <div class="citation">
              <strong>{id === 'baseline' ? 'Prior coverage' : 'Age threshold'}</strong> · {phase.result.matched.includes(id) ? 'Matched' : phase.result.failed.includes(id) ? 'Not matched' : 'Unknown'}
              <p>{citation.passage}</p>
              {#if id === 'expansion'}
                {@const href = sourceURL(mode, citation.location)}
                {#if href}
                  <a {href} rel="noreferrer" target="_blank">{href.includes('gov.ie') ? 'Department of Health release' : 'PIB' + (mode === 'replay' ? ' · Background, paragraph 1' : ' release')} ↗</a>
                {:else}
                  <span>{'PIB' + (mode === 'replay' ? ' · Background, paragraph 1' : ' release')} ↗</span>
                {/if}
              {:else}
                <small>Synthetic assumption</small>
              {/if}
            </div>
          {/each}
        {/each}
        {#if d.held}
          <h3>On hold</h3><p>{d.hold_reason}</p>
          <label>Reason for clearing the hold
            <textarea rows="3" maxlength="512" bind:value={reason}></textarea>
          </label>
          {#if error}<p role="alert">Could not confirm clearance. Reload to check this decision.</p>{/if}
          <button class="action" onclick={() => clear(d)} disabled={!reason.trim() || saving}>{saving ? 'Saving…' : 'Clear hold'}</button>
        {:else if d.cleared_by}
          <h3>Hold cleared by {d.cleared_by}</h3><p>{d.clearance_reason}</p>
        {/if}
      {:catch}
        <p role="alert">Could not load this case. Close and try again.</p>
      {/await}
    {/if}
  </div>
</dialog>

<style>
  li { display:block; padding:0 }
  .case,.close { border:0; background:none; font:inherit; color:#154649; cursor:pointer }
  .case { display:grid; align-items:center; grid-template-columns:1fr 2fr 1fr auto; width:100%; padding:16px 8px; text-align:left; gap:10px }
  .case span { display:flex; gap:8px; align-items:center; justify-self:start }
  .case :global(svg) { grid-column:4 }
  .case:hover,.close:hover { background:#eef8f7 }
  dialog { margin:0 0 0 auto; padding:0; width:min(100%,520px); max-width:100%; height:100%; max-height:100%; border:0; color:inherit; overflow-wrap:anywhere; overscroll-behavior:contain }
  dialog::backdrop { background:#102f38aa }
  .drawer { padding:0 clamp(20px,5vw,34px) 40px }
  .head { position:sticky; top:0; display:flex; align-items:center; justify-content:space-between; padding:24px 0 16px; background:white; border-bottom:1px solid #dde5e6; margin-bottom:16px }
  .label { color:#00645e; margin-bottom:4px }
  .close { padding:10px; display:flex; border-radius:8px }
  .citation,.guidance { padding:14px 16px; background:#eef8f7; margin-top:12px; border-radius:10px }
  .guidance p { color:#324d52; margin:6px 0 }
  .guidance a { font-size:14px }
  .citation p { color:#324d52; margin:6px 0 }
  .citation a,small { font-size:14px }
  label { display:block; margin-top:18px; font-weight:700 }
  textarea { display:block; width:100%; resize:vertical; border-radius:8px; border:1px solid #72878a; padding:10px; font:inherit; font-weight:400; margin-top:8px }
  button:disabled { opacity:.55; cursor:not-allowed }
  @media(max-width:600px){
    .case { grid-template-columns:1fr auto; gap:4px }
    .case span { grid-column:1 }
    .case :global(svg) { grid-column:2; grid-row:1/3 }
  }
</style>
