<script lang="ts">
  import { reducedMotion } from '../lib/display.svelte'
  import { onMount, tick } from 'svelte'
  import Icon from './Icon.svelte'
  import JobRow from './JobRow.svelte'
  import BatchGroup from './BatchGroup.svelte'
  import { store } from '../lib/store.svelte'
  import { sorts } from '../lib/library'
  import { closeSwipe } from '../lib/swipe'
  import { iconFor, labelFor } from '../lib/categories'

  const filters = [
    { label: 'All', status: 'all' }, { label: 'Downloading', status: 'active' }, { label: 'Queued', status: 'queued' },
    { label: 'Paused', status: 'paused' }, { label: 'Completed', status: 'completed' }, { label: 'Failed', status: 'failed' },
  ] as const
  const searching = $derived(!!store.search.trim())
  const filtered = $derived(searching || store.category !== 'All' || store.filter.kind !== 'all')
  const total = $derived(store.categoryIndex.counts.get(store.category) ?? 0)
  const count = $derived(store.matches.length)
  const status = $derived(store.filter.kind === 'status' ? store.filter.status : 'all')
  const scope = $derived([store.category === 'All' ? '' : store.category, store.filter.kind === 'batch' ? 'Selected batch' :
    filters.find(f => f.status === status && status !== 'all')?.label].filter(Boolean).join(' · '))
  let stack: HTMLDivElement | undefined = $state()
  let controls: HTMLDivElement


  onMount(() => {
    let timer: ReturnType<typeof setTimeout>
    function updateDay() {
      clearTimeout(timer)
      store.midnight = new Date().setHours(0,0,0,0)
      timer = setTimeout(updateDay, new Date().setHours(24,0,0,0) - Date.now() + 50)
    }
    updateDay()
    document.addEventListener('visibilitychange', updateDay)
    return () => { clearTimeout(timer); document.removeEventListener('visibilitychange', updateDay) }
  })

  // Measure only on explicit changes, never on progress updates or large lists.
  $effect.pre(() => {
    // Track filter state separately from the download data.
    void store.search
    void store.order
    void store.category
    const resetStatus = status === 'all'
    closeSwipe()
    if (!controls) return
    if (resetStatus) controls.querySelector('.statuses')?.scrollTo(0,0)
    controls.parentElement?.scrollTo(0,0)
    const list = stack
    if (!list || reducedMotion() || list.childElementCount > 60) return
    const positions = new Map(Array.from(list.children, node => [node, node.getBoundingClientRect().top]))
    void tick().then(() => {
      if (!list.isConnected || list.childElementCount > 60) return
      for (const node of list.children) {
        const y = positions.get(node)
        const dy = y == null ? 6 : y - node.getBoundingClientRect().top
        if (dy) node.animate([{transform:'translateY(' + dy + 'px)', opacity:.6}, {transform:'none', opacity:1}], {duration:180,easing:'ease-out'})
      }
    })
  })
</script>

<div bind:this={controls} class="organize" inert={store.selecting}>
  <div class="result-line">
    <button class="category-select" aria-haspopup="dialog" aria-expanded={!!store.categorySheet}
      onclick={() => store.categorySheet = {}}>
      <Icon name={iconFor(store.category)} size={15}/>
      <span class="name">{labelFor(store.category)}</span>
      {#key total}<span class="total">{total}</span>{/key}
      <span class="arrow"><Icon name="chevronDown" size={15}/></span>
    </button>
    <button class="sort" aria-label="Sort downloads" onclick={() => store.sorting = true}>
      <Icon name="sliders" size={15}/><span class="name">{sorts[store.order.key]}</span>{store.order.descending ? '↓' : '↑'}
    </button>
  </div>
  <div class="download-filters statuses" role="group" aria-label="Download status">
    {#each filters as f (f.status)}
      <button aria-pressed={store.filter.kind !== 'batch' && status === f.status}
        onclick={() => store.filter = f.status === 'all' ? {kind:'all'} : {kind:'status',status:f.status}}>
        <span>{f.label} <span class="num">{store.filterCounts[f.status]}</span></span>
      </button>
    {/each}
  </div>
  {#if filtered}
    <div class="result-line match-count">
      <span role="status">{count} {count === 1 ? 'match' : 'matches'}</span>
      <button onclick={() => store.clearFilters()}>Clear</button>
    </div>
  {/if}
</div>
{#if !count && store.online}
  <div class="clay-panel empty-downloads">
    <span class="status-icon empty-icon"><Icon name={searching ? 'search' : 'inbox'} size={20} /></span>
    <h2>{searching ? 'No matching filenames' : filtered ? 'No matching downloads' : 'No downloads yet'}</h2>
    {#if scope}<p>{scope}</p>{/if}
    <p>{searching ? 'Try another filename or clear filters.' : filtered ? 'Change the filters to see more files.' : 'Tap + to add links, or share a link to FluxLink from another app.'}</p>
  </div>
{:else}
  <div class="download-stack" bind:this={stack}>
    {#each store.rows as row (row.type === 'job' ? row.job.id : 'b:' + row.batch.id)}
      <div class="entry" class:lazy={count > 60 && row.type === 'job'}>
        {#if row.heading}<h2>{row.heading}</h2>{/if}
        {#if row.type === 'job'}
          <JobRow job={row.job} />
        {:else}
          <BatchGroup batch={row.batch} jobs={row.jobs} />
        {/if}
      </div>
    {/each}
  </div>
{/if}

<style>
  .organize { max-width:760px; margin:auto; }
  .download-filters { margin-bottom:0; scrollbar-width:none; }
  .download-filters::-webkit-scrollbar { display:none; }
  .download-filters button > span { transition:background-color 150ms,color 150ms; }
  .statuses button > span { background:transparent; padding-inline:8px; }
  .statuses button[aria-pressed=true] > span { background:var(--clay-select); color:var(--accent-hi); }
  .result-line, .result-line button { display:flex; gap:6px; align-items:center; font-size:12px; color:var(--text-2); }
  .result-line { padding-inline:2px; justify-content:space-between; }
  .result-line button { min-width:0; color:var(--accent-hi); min-height:48px; padding-inline:4px; }
  .name { white-space:nowrap; text-overflow:ellipsis; overflow:hidden; }
  .total { flex:none; min-width:18px; padding-inline:4px; font-size:11px; line-height:18px; border-radius:9px; background:var(--clay-select); color:var(--mock-accent); font-variant-numeric:tabular-nums; }
  .arrow { color:var(--mock-accent); transition:transform 220ms; }
  [aria-expanded=true] .arrow { transform:rotate(180deg); }
  .sort { max-width:43%; flex-shrink:0; }
  @media(max-width:350px) {
    .result-line button { gap:4px; }
  }
  .empty-downloads p { overflow-wrap:anywhere; }
  @media(prefers-reduced-motion:no-preference) {
    .total { animation:pop 170ms ease-out; }
    @keyframes pop { from { transform:scale(.9); opacity:.55 } }
  }
  .entry { min-width:0; overflow-wrap:anywhere; }
  .entry.lazy { content-visibility:auto; contain-intrinsic-size:auto 116px; }
  .entry h2 { font-size:14px; font-weight:650; padding:5px 4px 9px; }
</style>
