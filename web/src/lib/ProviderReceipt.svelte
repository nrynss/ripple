<script module lang="ts">
  // Recorded evidence only. Never used to determine this workspace's capabilities.
  const receipts = new Map([
    ['ireland', {
      date: '2026-12-13',
      discovery: 'Ripple found FetchRouter through Wellknown. Both passages matched the official sources, S.I. 401/2023 and the Department of Health release.',
      extraction: 'SubQ Savant extracted the rule from the freshly fetched gov.ie release. A separate review call returned VERIFIED.',
      run: 'live-ireland-20261213T152136',
      results: '3d4fadf1612531b2673ad00ced101aa149bb4763a98d550f0e358e75985b35f3',
      report: 'https://github.com/nrynss/ripple/blob/main/docs/live-ireland.md',
    }],
  ])
</script>

<script lang="ts">
  import { ArrowUpRight } from '@lucide/svelte'
  import { formatDate } from './workspace'

  let { scheme }: { scheme: string } = $props()
  let receipt = $derived(receipts.get(scheme))
</script>

{#if receipt}
  <details>
    <summary>Past provider verification · {formatDate(receipt.date)}</summary>
    <p>This record comes from a separate run with live providers and synthetic cases. It does not describe the current workspace.</p>
    <ol>
      <li><strong>Source check</strong><span>{receipt.discovery}</span></li>
      <li><strong>Rule review</strong><span>{receipt.extraction}</span></li>
      <li><strong>Sandcovery</strong>
        <span>Run <code>{receipt.run}</code> matched the offline evaluator on all 200 cases. Sandcovery confirmed sandbox destruction.</span>
      </li>
    </ol>
    <div><strong>Results SHA-256</strong><code>{receipt.results}</code></div>
    <a href={receipt.report} target="_blank" rel="noreferrer">Read the verification report on GitHub <ArrowUpRight size={17}/></a>
  </details>
{/if}

<style>
  details { background:white; border:1px solid #dde5e6; border-radius:16px; padding:16px clamp(20px,3.5vw,38px) }
  summary { cursor:pointer; color:#006c65; font-weight:700; scroll-margin-top:180px }
  ol { padding:0; margin:16px 0 0 }
  li,div { display:grid; grid-template-columns:10rem minmax(0,1fr); gap:12px; overflow-wrap:anywhere }
  div { margin-bottom:16px }
  code { font-size:.9em }
  @media(max-width:740px) {
    li,div { grid-template-columns:1fr; gap:2px }
  }
</style>
