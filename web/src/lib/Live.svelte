<script lang="ts">
  import { ArrowRight } from '@lucide/svelte'
  import { extractions, releaseURL, type Extraction, type Workspace } from './workspace'
  import { post, Refused } from './review/review'

  const { data, changed }: { data: Workspace, changed: () => void } = $props()
  const ready = $derived(!data.unavailable.some(g => g.capability === 'extraction'))
  let list = $state<Extraction[]>([])
  let release = $state('')
  let date = $state('')
  let sending = $state(false)
  let problem = $state('')
  let stale = $state(false)
  const busy = $derived(list.some(e => e.status === 'running' || e.status === 'proposing'))
  const labels: Record<string, string> = {
    running: 'Reading', proposing: 'Adding to policy history', reviewed: 'Draft passed model review', replaced: 'Replaced by a newer draft',
    needs_review: 'No draft', irrelevant: 'Not about this scheme', interrupted: 'Interrupted',
  }

  async function load() {
    try {
      const next = await extractions()
      if (next[0]?.status === 'reviewed' && list[0]?.status !== 'reviewed') changed()
      list = next
      stale = false
    } catch { stale = true }
  }
  $effect(() => { void load() })
  $effect(() => {
    if (!busy) return
    const timer = setInterval(load, 4000)
    return () => clearInterval(timer)
  })

  async function read(event: SubmitEvent) {
    event.preventDefault()
    if (sending || busy) return
    sending = true
    problem = ''
    try {
      await post('/api/amendments', { release_id: release.trim(), effective_from: date })
    } catch (e) {
      problem = e instanceof Refused && e.message ? 'Not started: ' + e.message + '.' : 'The request could not be confirmed. Check the list below before trying again.'
    }
    await load()
    sending = false
  }
</script>

{#if data.approved}
  <section>
    <h2>Amendment approved</h2>
    <p>This workspace keeps its approved amendment. Use a new data directory to draft another.</p>
    <a class="action" href="#impact">View impact <ArrowRight size={18}/></a>
  </section>
{:else if data.amendment}
  <section>
    <h2>Amendment ready</h2>
    <p>Drafted from an official release. A reviewer must run a preview and approve it.</p>
    <a class="action" href="#review">Review amendment <ArrowRight size={18}/></a>
  </section>
{:else}
  <section>
    <h2>No reviewed amendment yet</h2>
    <p>This live workspace has nothing to review. Replay results are never shown here.</p>
  </section>
{/if}
{#if ready}
  <section>
    <h2>{data.approved ? 'Releases read' : 'Read an official release'}</h2>
    <p hidden={data.approved}>Enter the PRID number from a Press Information Bureau address. The public text is sent to the language model. Case records never are.</p>
    {#if !data.approved}
    <form onsubmit={read}>
      <label>Release number
        <input inputmode="numeric" pattern="[0-9]{'{1,12}'}" required bind:value={release}>
      </label>
      <label>Effective date, if the release does not state one
        <input type="date" bind:value={date}>
      </label>
      <button class="action" disabled={sending || busy}>{busy ? 'Reading a release…' : 'Read release'}</button>
    </form>
    {/if}
    {#if problem}<p role="alert">{problem}</p>{/if}
    {#if stale}<p role="alert">Could not load the latest status.</p>{/if}
    {#if list.length}
      <ul>
        {#each list as e (e.id)}
          <li>
            <strong>{labels[e.status] ?? e.status}</strong> ·
            <a href={releaseURL(e.release_id)} target="_blank" rel="noreferrer">Release {e.release_id}</a>
            {#if e.reason}<p>{e.reason}</p>{/if}
            <small>Requested by {e.reviewer} · {new Date(e.started_at).toLocaleString()}{e.effective_from ? ` · Effective date ${e.effective_from} confirmed by ${e.reviewer}` : ''}</small>
          </li>
        {/each}
      </ul>
    {/if}
  </section>
{/if}
{#if data.unavailable.length}
  <section>
    <h2>Unavailable</h2>
    <dl>
      {#each data.unavailable as gap (gap.capability)}
        <div><dt>{gap.capability}</dt><dd>{gap.reason}</dd></div>
      {/each}
    </dl>
  </section>
{/if}

<style>
  dl { display:block }
  dl div,li { display:block; padding:12px 0; border-top:1px solid #e3eaea }
  dt { font-weight:700; text-transform:capitalize }
  dd { margin:4px 0 0; font-size:16px; font-weight:400; overflow-wrap:anywhere }
  ul { margin:22px 0 0; padding:0; list-style:none }
  li p { margin:4px 0 }
  small { color:#36615e; font-size:14px }
  label { display:block; margin-top:16px; font-weight:700 }
  input { display:block; box-sizing:border-box; width:100%; max-width:320px; margin-top:8px; padding:10px; border:1px solid #72878a; border-radius:8px; font:inherit; font-weight:400 }
  button:disabled { cursor:not-allowed; background:#e5ecec; color:#57676e; box-shadow:none }
  [role=alert] { color:#9d331d; font-weight:650; margin-top:16px }
</style>
