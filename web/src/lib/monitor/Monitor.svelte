<script lang="ts">
  import { onMount } from 'svelte'
  import { check, outcome, source, when, type Source } from './monitor'

  let data = $state<Source | null>(null)
  let busy = $state(false)
  let note = $state('')
  let failed = $state(false)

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
    <ul>
      {#each data.documents as d (d.id + d.discovered_at)}
        <li>
          <a href={d.url} target="_blank" rel="noreferrer">{d.id === 'listing' ? 'Release listing' : 'Release ' + d.id}</a>
          {#if d.status === 'needs_review'}<strong>Needs manual reading</strong>{/if}
          <span>{d.published_at ? 'Published ' + when(d.published_at) : 'Found ' + when(d.discovered_at)}</span>
          {#if d.excerpt}<p>{d.excerpt}{[...d.excerpt].length >= 200 ? '…' : ''}</p>{/if}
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
</style>
