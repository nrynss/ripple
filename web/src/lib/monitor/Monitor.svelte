<script lang="ts">
  import { onMount } from 'svelte'
  import { check, outcome, source, verify, when, type Source, type Release } from './monitor'

  let data = $state<Source | null>(null)
  let busy = $state(false)
  let note = $state('')
  let failed = $state(false)

  let verifying = $state('')
  let results = $state<Record<string, string>>({})

  async function verifyRelease(d: Release) {
    if (verifying) return
    const key = d.id + '/' + d.sha256
    verifying = key
    results[key] = ''
    try {
      results[key] = await verify(d)
    } catch {
      results[key] = 'Verification did not finish. Review the official release directly.'
    } finally {
      verifying = ''
    }
  }

  async function load() {
    if (busy) return
    try {
      data = await source()
      failed = false
    } catch { failed = true }
  }
  async function refresh() {
    busy = true
    note = ''
    try {
      const next = await check()
      if (next) data = next
      else note = 'The source cannot be checked again yet. Try later.'
    } catch { note = 'The check did not finish.' }
    busy = false
    await load()
  }
  // Scheduled checks finish while this page is open.
  onMount(() => {
    void load()
    const timer = setInterval(load, 60000)
    return () => clearInterval(timer)
  })
</script>

<section aria-labelledby="source">
  <div class="row">
    <h2 id="source">Official releases</h2>
    <button class="action" disabled={busy} onclick={refresh}>{busy ? 'Checking…' : 'Check now'}</button>
  </div>
  <p>Press Information Bureau · Live</p>
  {#if failed}<p role="alert">Could not load the source status.</p>{/if}
  {#if data}
    <p role="status">
      <strong>{outcome(data)}</strong><br/>
      {#if data.last_check}Last check {when(data.last_check.started_at)}.{/if}
      {#if data.last_check?.succeeded_at && data.last_check.outcome !== 'ok'}Listing last read {when(data.last_check.succeeded_at)}.{/if}
      {data.every_seconds ? `Checked every ${data.every_seconds / 60} minutes.` : 'Scheduled checks are off.'}
    </p>
  {:else if !failed}
    <p role="status">Loading source status…</p>
  {/if}
  {#if note}<p role="alert">{note}</p>{/if}
  {#if data?.documents.length}
    {#if data.documents.some(d => d.status === 'pending')}
      <p>Verification sends only the public release URL to a retrieval tool found through Wellknown.
        The archived PIB text remains the source for review.</p>
    {/if}
    <ul>
      {#each data.documents as d (d.id + '/' + d.sha256)}
        {@const key = d.id + '/' + d.sha256}
        <li>
          <a href={d.url} target="_blank" rel="noreferrer">{d.id === 'listing' ? 'Release listing' : 'Release ' + d.id}</a>
          {#if d.status === 'needs_review'}<strong>Needs manual reading</strong>{/if}
          <span>{d.published_at ? 'Published ' + when(d.published_at) : 'Found ' + when(d.discovered_at)}</span>
          {#if d.excerpt}<p>{d.excerpt}{[...d.excerpt].length >= 200 ? '…' : ''}</p>{/if}
          {#if d.status === 'pending'}
            <button class="verify" disabled={!!verifying} onclick={() => verifyRelease(d)}
              aria-label={'Verify via Wellknown for release ' + d.id}>
              {verifying === key ? 'Verifying…' : 'Verify via Wellknown'}
            </button>
            {#if results[key]}<p role="status">{results[key]}</p>{/if}
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  ul { list-style:none; margin:20px 0 0; padding:0 }
  li { display:block; padding:14px 0; border-top:1px solid #e3eaea; overflow-wrap:anywhere }
  li span { display:block; font-size:14px }
  li p { margin:6px 0 0 }
  .verify { background:white; color:#00645e; border:1px solid; border-radius:8px; font:inherit; font-size:15px; font-weight:700; margin-top:12px; padding:10px 14px; cursor:pointer }
  .verify:hover { background:#e3f7ef }
  .verify:disabled { color:#526767; cursor:wait }
</style>
