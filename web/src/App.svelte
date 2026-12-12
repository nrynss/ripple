<script lang="ts">
  import { ArrowRight, ChartColumn, Database, FileCheck2, History, Inbox, Mail, CalendarDays } from '@lucide/svelte'
  import { loadAnswers, groups, type Group } from './fixtures'
  import evidence from '../../testdata/policy/evidence.json'
  import Review from './lib/review/Review.svelte'
  import { review } from './lib/review/review'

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
  let amendment = $state(loadReview())
  let request = $state(loadAnswers())
  let filter = $state<Group | ''>('')
  let heading: HTMLHeadingElement
  function navigate() {
    route = current()
    if (route.id === 'inbox' || route.id === 'review') amendment = loadReview()
    filter = ''
    heading.focus({ preventScroll: true })
    window.scrollTo(0, 0)
  }
</script>

<svelte:window onhashchange={navigate} />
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
      <span><History size={15}/>Historical replay</span>
    </div>
  </div>
</header>
<main class="wrap">
  <div class="heading">
    <h1 tabindex="-1" bind:this={heading}>{route.title}</h1>
    <time datetime={evidence.evaluation_date}><CalendarDays size={17}/>29 October 2024</time>
  </div>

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
      {:else if route.id === 'outreach'}
        <section>
          <div class="label"><span class="status">Draft only</span>AB PM-JAY</div>
          <h2>Senior coverage notice</h2>
          <p>Sample for {rows.filter(r => r.group === 'newly_eligible').length} newly eligible synthetic households</p>
          <blockquote>Health coverage under Ayushman Bharat PM-JAY has expanded to people aged 70 and older. Please contact your caseworker to check whether this change applies to you.</blockquote>
          <p>No messages can be sent in this replay.</p>
          <a href="#impact">Check impact <ArrowRight size={18}/></a>
        </section>
      {/if}

      {#if route.id === 'inbox' || route.id === 'impact'}
        {@const stats = (Object.keys(groups) as Group[]).map(key => ({ key, count: rows.filter(r => r.group === key).length }))}
        <section>
          <div class="row">
            <h2>{route.id === 'inbox' ? 'Impact preview' : 'AB PM-JAY'}</h2>
            {#if route.id === 'inbox'}<a href="#impact">View impact <ArrowRight size={17}/></a>{/if}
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
        {#if route.id === 'impact'}
          <section>
            <div class="row">
              <h2>Households</h2>
              <select aria-label="Filter impact" bind:value={filter}>
                <option value="">All groups</option>
                {#each stats as stat}<option value={stat.key}>{groups[stat.key]}</option>{/each}
              </select>
            </div>
            <ul>
              {#each rows.filter(r => !filter || r.group === filter) as answer}
                <li><strong>{answer.id}</strong><span>{answer.old} → {answer.new}</span>{groups[answer.group]}</li>
              {:else}
                <li>No households in this group.</li>
              {/each}
            </ul>
          </section>
        {/if}
      {/if}
    {/if}
  {:catch}
    <section>
      <p role="alert">Could not load the synthetic cases.</p>
      <button class="action" onclick={() => request = loadAnswers()}>Try again</button>
    </section>
  {/await}
</main>
