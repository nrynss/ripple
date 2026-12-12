<script lang="ts">
  import '@fontsource/noto-sans-malayalam/malayalam-400.css'
  import type { Answer } from '../../fixtures'
  import { caseURL, summary, type Row } from '../impact/impact'
  import { post } from '../review/review'

  type Draft = {
    run_id: string, case_id: string, decision_id: string, source: string, language: string,
    english: string, text: string, digest: string, approved_by?: string, approved_at?: string
  }
  const { answers }: { answers: Answer[] } = $props()
  let request = $derived(summary(answers))
  let selected = $state('')
  let draft = $state<Draft>()
  let busy = $state(false)
  let error = $state(false)

  async function prepare(run: string, row: Row, approve?: Draft) {
    if (busy || !row.decision_id || row.held) return
    busy = true
    error = false
    draft = undefined
    try {
      const path = caseURL(run, row.id) + '/outreach' + (approve ? '/approve' : '')
      const next: Draft = await post(path, { decision_id: row.decision_id, digest: approve?.digest })
      if (next.run_id !== run || next.case_id !== row.id || next.decision_id !== row.decision_id ||
          !next.digest || next.language !== 'ml' || (approve && next.digest !== approve.digest)) {
        throw new Error('Invalid draft')
      }
      draft = next
    } catch {
      error = true
    } finally {
      busy = false
    }
  }
</script>

<section>
  <div class="label"><span class="status">Draft only</span>AB PM-JAY</div>
  <h2>Senior coverage notice</h2>
  <p>Review a draft for a newly eligible household after clearing its hold. Ripple never sends messages.</p>
  {#await request}
    <p role="status">Loading decisions…</p>
  {:then data}
    {#if data && !data.run_id}
      <h3>Read-only example · Malayalam</h3>
      <blockquote lang="ml">കേസ് SYN-003. എബി പിഎം-ജെഎവൈ ആരോഗ്യ പരിരക്ഷ 70 വയസ്സ് തികഞ്ഞ എല്ലാവർക്കും ലഭ്യമാക്കിയിട്ടുണ്ട്. ഈ മാറ്റം നിങ്ങൾക്ക് ബാധകമാണോ എന്ന് അറിയാൻ നിങ്ങളുടെ കേസ് വർക്കറെ ബന്ധപ്പെടുക.</blockquote>
      <p>Source · English replay template</p>
      <p>AB PM-JAY coverage has expanded to people aged 70 and over. Please contact your caseworker to check whether the change applies to you.</p>
    {:else if !data?.active}
      <p>Approve the amendment in <a href="#review">Rule review</a> to unlock drafts.</p>
    {:else}
      {@const ready = data.cases.filter(c => c.group === 'newly_eligible' && !c.held && c.decision_id)}
      {@const row = ready.find(c => c.id === selected) ?? ready[0]}
      {#if !row}
        <p>No newly eligible cases have been cleared. <a href="#impact">Review holds</a></p>
      {:else}
        <div class="choose">
          <label for="outreach-case">Cleared household</label>
          <select id="outreach-case" disabled={busy} value={row.id}
            onchange={e => { selected = e.currentTarget.value; draft = undefined; error = false }}>
            {#each ready as item}<option value={item.id}>{item.id}</option>{/each}
          </select>
          <button class="action" disabled={busy} onclick={() => prepare(data.run_id, row)}>Open draft</button>
        </div>
        {#if busy}
          <p role="status">Checking the current decision…</p>
        {:else if error}
          <p role="alert">Draft unavailable. Check the decision in <a href="#impact">Impact</a> and reopen the draft.</p>
        {:else if draft}
          <h3>English source template</h3>
          <p>{draft.english}</p>
          {#if !draft.text}
            <p role="status">Queued for manual Malayalam translation. Approval is unavailable.</p>
          {:else}
            <h3>Malayalam · {draft.case_id}</h3>
            <p>Replay tool · {draft.source} · Case ID inserted locally</p>
            <blockquote lang="ml">{draft.text}</blockquote>
            {#if !draft.approved_at}
              <button class="action" onclick={() => prepare(data.run_id, row, draft)}>Approve draft</button>
            {/if}
          {/if}
          <h3>Approval history</h3>
          <p role="status">{#if draft.approved_at}Approved by {draft.approved_by} · {new Date(draft.approved_at).toLocaleString()}{:else}No approval recorded.{/if}</p>
        {/if}
      {/if}
    {/if}
  {:catch}
    <p role="alert">Could not load decisions.</p>
    <button class="action" onclick={() => request = summary(answers)}>Try again</button>
  {/await}
</section>

<style>
  .choose { display:flex; flex-wrap:wrap; align-items:center; gap:14px; margin-top:24px }
  .choose button { margin:0 }
  label { font-weight:700 }
  blockquote { font-family:'Noto Sans Malayalam',sans-serif; line-height:1.9; overflow-wrap:anywhere }
  button:disabled { opacity:.65; cursor:wait }
</style>
