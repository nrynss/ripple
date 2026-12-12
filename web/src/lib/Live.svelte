<script lang="ts">
  import type { Workspace } from './workspace'
  const { data }: { data: Workspace } = $props()
</script>

<section>
  <h2>No reviewed amendment yet</h2>
  <p>This live workspace has nothing to review. Replay results are never shown here.</p>
</section>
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
  div { padding:12px 0; border-top:1px solid #e3eaea }
  dt { font-weight:700; text-transform:capitalize }
  dd { margin:4px 0 0; font-size:16px; font-weight:400; overflow-wrap:anywhere }
</style>
