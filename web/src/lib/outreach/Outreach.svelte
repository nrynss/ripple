<script lang="ts">
  import '@fontsource/noto-sans-malayalam/malayalam-400.css'
  import type { Answer } from '../../fixtures'
  import { caseURL, detail, summary, type Detail, type Row } from '../impact/impact'
  import { post, type Mode } from '../review/review'

  type Draft = {
    run_id: string, case_id: string, decision_id: string, source: string, language: string,
    english: string, text: string, digest: string, approved_by?: string, approved_at?: string
  }
  const { answers, mode = 'replay', schemeId }: { answers: Answer[], mode?: Mode, schemeId?: string } = $props()
  const title = $derived(schemeId === 'ireland' ? 'Irish GP Visit Card (children)' : 'AB PM-JAY')
  let request = $derived(summary(answers))
  let selected = $state('')
  let draft = $state<Draft>()
  let guidanceDetail = $state<Detail>()
  let busy = $state(false)
  let error = $state(false)

  async function prepare(run: string, row: Row, approve?: Draft) {
    if (busy || !row.decision_id || row.held) return
    busy = true
    error = false
    draft = undefined
    if (!approve) {
      // Reviewer guidance comes from the case detail; the draft text itself
      // stays the reviewed template either way. Guidance is an aid, so a
      // detail that cannot load never blocks the draft.
      guidanceDetail = undefined
      try { guidanceDetail = await detail(run, row, answers) } catch {}
    }
    try {
      const path = caseURL(run, row.id) + '/outreach' + (approve ? '/approve' : '')
      // A live draft may need both a directory lookup and a provider call.
      const next: Draft = await post(path, { decision_id: row.decision_id, digest: approve?.digest },
        mode === 'live' && !approve ? 55000 : undefined)
      const replayTool = next.source === 'demo/translate'
      const reviewed = next.source === 'reviewed template'
      if (next.run_id !== run || next.case_id !== row.id || next.decision_id !== row.decision_id ||
          !next.digest || (next.language !== 'ml' && next.language !== 'en') || !next.source ||
          (next.text && (next.source === 'manual_translation' || (!reviewed && replayTool !== (mode === 'replay')))) ||
          (approve && (next.digest !== approve.digest || !next.approved_by || !next.approved_at))) {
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
  <div class="label"><span class="status">Draft only</span>{title}</div>
  <h2>{schemeId === 'ireland' ? 'GP visit card notice' : 'Senior coverage notice'}</h2>
  <p>Review a draft for a newly eligible household after clearing its hold. Ripple never sends messages.</p>
  {#await request}
    <p role="status">Loading decisions…</p>
  {:then data}
    {#if mode === 'replay' && data && !data.run_id && schemeId === 'ireland'}
      <h3>Read-only example · English</h3>
      <blockquote lang="en">Case SYN-IE-008. Free GP care in Ireland has expanded to children under 8. Please contact your caseworker to check whether your child needs to be registered for a GP visit card or will have an existing card extended automatically.</blockquote>
      <p>Source · English reviewed template</p>
    {:else if mode === 'replay' && data && !data.run_id}
      <h3>Read-only example · Malayalam</h3>
      <blockquote lang="ml">കേസ് SYN-003. എബി പിഎം-ജെഎവൈ ആരോഗ്യ പരിരക്ഷ 70 വയസ്സ് തികഞ്ഞ എല്ലാവർക്കും ലഭ്യമാക്കിയിട്ടുണ്ട്. ഈ മാറ്റം നിങ്ങൾക്ക് ബാധകമാണോ എന്ന് അറിയാൻ നിങ്ങളുടെ കേസ് വർക്കറെ ബന്ധപ്പെടുക.</blockquote>
      <p>Source · English replay template</p>
      <p>AB PM-JAY now covers people who have reached their 70th birthday, including those who are exactly 70 years old. Please contact your caseworker to check whether this change applies to you.</p>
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
            onchange={e => { selected = e.currentTarget.value; draft = undefined; guidanceDetail = undefined; error = false }}>
            {#each ready as item}<option value={item.id}>{item.id}</option>{/each}
          </select>
          <button class="action" disabled={busy} onclick={() => prepare(data.run_id, row)}>Open draft</button>
        </div>
        {#if busy}
          <p role="status">Checking the current decision…</p>
        {:else if error}
          <p role="alert">Draft unavailable. Check the decision in <a href="#impact">Impact</a> and reopen the draft.</p>
        {:else if draft}
          {#if guidanceDetail?.guidance}
            <section class="guidance" aria-labelledby="outreach-guidance-heading">
              <h3 id="outreach-guidance-heading">{guidanceDetail.guidance.title}</h3>
              <p>{guidanceDetail.guidance.body}</p>
              {#if guidanceDetail.guidance.link}
                <p><a href={guidanceDetail.guidance.link} target="_blank" rel="noreferrer">{guidanceDetail.guidance.link_label ?? guidanceDetail.guidance.link} ↗</a></p>
              {/if}
            </section>
          {/if}
          <h3>English source template</h3>
          <p>{draft.english}</p>
          {#if !draft.text}
            <p role="status">{draft.language === 'ml' ? 'Queued for manual Malayalam translation. Approval is unavailable.' : 'Queued for manual translation. Approval is unavailable.'}</p>
          {:else}
            <h3>{draft.language === 'ml' ? 'Malayalam' : 'English'} · {draft.case_id}</h3>
            {#if draft.language === 'ml'}
              <p>{mode === 'live' ? 'Machine translation via Wellknown' : 'Replay tool'} · {draft.source} · Case ID inserted locally</p>
            {:else}
              <p>{draft.source} · Case ID inserted locally</p>
            {/if}
            <blockquote lang={draft.language}>{draft.text}</blockquote>
            {#if !draft.approved_at}
              {@const checkTranslation = mode === 'live' && draft.language === 'ml'}
              {#if checkTranslation}
                <p id="translation-check" class="check"><strong>Check the Malayalam before approval.</strong>
                  Confirm the AB PM-JAY name and the meaning of the English notice. Coverage includes people
                  aged exactly 70. Leave the draft unapproved if the wording excludes them or promises eligibility.</p>
              {/if}
              <button class="action" aria-describedby={checkTranslation ? 'translation-check' : undefined}
                onclick={() => prepare(data.run_id, row, draft)}>Approve draft</button>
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
  p { overflow-wrap:anywhere }
  .check { color:#7c4900; background:#fff5df; border-radius:9px; padding:14px 18px }
  .guidance { padding:14px 16px; background:#eef8f7; margin-top:12px; border-radius:10px }
  .guidance p { color:#324d52; margin:6px 0 }
  .guidance a { font-size:14px }
  blockquote { font-family:'Noto Sans Malayalam',sans-serif; line-height:1.9; overflow-wrap:anywhere }
  button:disabled { opacity:.65; cursor:wait }
</style>
