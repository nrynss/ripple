<script lang="ts">
  import { ArrowRight, ChartColumn, Database, FileCheck2, History, Inbox, Mail, CalendarDays, Radio } from '@lucide/svelte'
  import { loadAnswers, groups, type Group } from './fixtures'
  import evidence from '../../testdata/policy/evidence.json'
  import Outreach from './lib/outreach/Outreach.svelte'
  import Impact from './lib/impact/Impact.svelte'
  import Review from './lib/review/Review.svelte'
  import { review } from './lib/review/review'
  import Live from './lib/Live.svelte'
  import Monitor from './lib/monitor/Monitor.svelte'
  import { workspace } from './lib/workspace'

  const routes = [
    { id: 'inbox', name: 'Inbox', title: 'Amendment inbox', icon: Inbox },
    { id: 'review', name: 'Rule review', title: 'Rule review', icon: FileCheck2 },
    { id: 'impact', name: 'Impact', title: 'Impact preview', icon: ChartColumn },
    { id: 'outreach', name: 'Outreach', title: 'Outreach', icon: Mail },
  ]
  const current = () => routes.find(r => '#' + r.id === location.hash) ?? routes[0]
  let route = $state(current())
  // Loading is independent of the cases request and can finish first.
  function loadReview() {
    const request = review()
    request.catch(() => {}) // the await blocks below render the error
    return request
  }
  let mode = $state(workspace())
  let amendment = $state(loadReview())
  let request = $state(loadAnswers())
  let heading: HTMLHeadingElement
  // The service can restart in the other mode while this tab stays open. Keep
  // the current view if the check fails, since its label is still accurate.
  let checks = 0
  async function recheck() {
    const check = ++checks
    const next = workspace()
    try {
      const now = await next
      const before = await mode.catch(() => null)
      if (check !== checks) return // a newer check decides
      if (JSON.stringify(now) === JSON.stringify(before)) return
      mode = next
      amendment = loadReview()
    } catch {}
  }
  function navigate() {
    void recheck()
    route = current()
    if (route.id === 'inbox' || route.id === 'review') amendment = loadReview()
    heading.focus({ preventScroll: true })
    window.scrollTo(0, 0)
  }
</script>

<svelte:window onhashchange={navigate} onfocus={recheck} />
<svelte:head><title>{route.title} · Ripple</title></svelte:head>

<header>
  <div class="wrap top">
    <div class="brand">
      <svg width="36" height="36" viewBox="0 0 36 36" fill="none" stroke="currentColor" stroke-width="3" aria-hidden="true">
        <circle cx="18" cy="18" r="16" /><circle cx="18" cy="18" r="10" /><circle cx="18" cy="18" r="4" fill="currentColor" />
      </svg>
      Ripple
    </div>
    <nav aria-label="Workspace">
      {#each routes as item}
        <a href={'#' + item.id} aria-current={route.id === item.id ? 'page' : undefined}>
          <item.icon size={18}/>{item.name}
        </a>
      {/each}
    </nav>
    <div class="modes">
      <span><Database size={15}/>Synthetic data</span>
      {#await mode}
        <span>Loading mode…</span>
      {:then w}
        {#if w.mode === 'live'}<span><Radio size={15}/>Live</span>{:else}<span><History size={15}/>Historical replay</span>{/if}
      {:catch}
        <span>Mode unavailable</span>
      {/await}
    </div>
  </div>
</header>
<main class="wrap">
  <div class="heading">
    <h1 tabindex="-1" bind:this={heading}>{route.title}</h1>
    {#await mode then w}{#if w.mode === 'replay'}<time datetime={evidence.evaluation_date}><CalendarDays size={17}/>29 October 2024</time>{/if}{:catch}{/await}
  </div>

  <!-- The replay views below hold bundled examples, so a live workspace must never render them. -->
  {#await mode}
    <section role="status">Loading workspace…</section>
  {:then w}
  {#if w.mode === 'live'}
    {#if route.id === 'inbox'}<Monitor/>{/if}
    {#if route.id === 'inbox' || !w.amendment}
      <Live data={w} changed={recheck}/>
    {:else if route.id === 'review'}
      {#await amendment}
        <section role="status">Loading evidence…</section>
      {:then state}
        <Review data={state} mode="live"/>
      {:catch}
        <section><p role="alert">Could not load the amendment.</p>
        <button class="action" onclick={() => amendment = loadReview()}>Reload review</button></section>
      {/await}
    {:else if route.id === 'impact'}
      <Impact answers={[]} mode="live"/>
    {:else}
      <Outreach answers={[]} mode="live"/>
    {/if}
  {:else}
  {#await request}
    <section role="status">Loading synthetic cases…</section>
  {:then rows}
    {#if !rows.length}
      <section role="status">No synthetic cases available for this replay.</section>
    {:else}
      {#if route.id === 'inbox'}
        <section class="feature">
          <svg class="rings" viewBox="0 0 430 350" aria-hidden="true">
            {#each Array(32) as _, i}
              <ellipse cx={236+i*1.9} cy={171+i*2} rx={10+i*11} ry={7+i*8} stroke="currentColor" stroke-width={1+i/16} fill="none" opacity={1-i/34} />
            {/each}
          </svg>
          <div class="label"><span class="status">{#await amendment}Loading{:then state}{state.status === 'active' ? 'Approved' : 'Needs review'}{:catch}Unavailable{/await}</span>AB PM-JAY</div>
          <h2>Health coverage expands to seniors aged 70 and over</h2>
          <p>Press Information Bureau · Government of India</p>
          <a class="action" href="#review">Review amendment <ArrowRight size={18}/></a>
        </section>
      {:else if route.id === 'review'}
        {#await amendment}
          <section role="status">Loading evidence…</section>
        {:then state}
          <Review data={state}/>
        {:catch}
          <section><p role="alert">Could not load the amendment.</p>
          <button class="action" onclick={() => amendment = loadReview()}>Reload review</button></section>
        {/await}
      {:else if route.id === 'impact'}
        <Impact answers={rows} />
      {:else if route.id === 'outreach'}
        <Outreach answers={rows} />
      {/if}

      {#if route.id === 'inbox'}
        {@const stats = (Object.keys(groups) as Group[]).map(key => ({ key, count: rows.filter(r => r.group === key).length }))}
        <section>
          <div class="row">
            <h2>Impact preview</h2>
            <a href="#impact">View impact <ArrowRight size={17}/></a>
          </div>
          <p>{rows.length} synthetic households · Expected outcomes</p>
          <div class="bar" aria-hidden="true">
            {#each stats as stat}<span class={stat.key} style:flex-grow={stat.count}></span>{/each}
          </div>
          <dl>
            {#each stats as stat}
              <div><dt><i class={stat.key}></i>{groups[stat.key]}</dt><dd>{stat.count}</dd></div>
            {/each}
          </dl>
        </section>
      {/if}
    {/if}
  {:catch}
    <section>
      <p role="alert">Could not load the synthetic cases.</p>
      <button class="action" onclick={() => request = loadAnswers()}>Try again</button>
    </section>
  {/await}
  {/if}
  {:catch}
    <section>
      <p role="alert">Could not confirm whether this workspace is live or a replay.</p>
      <button class="action" onclick={() => { checks++; mode = workspace() }}>Check again</button>
    </section>
  {/await}
</main>
