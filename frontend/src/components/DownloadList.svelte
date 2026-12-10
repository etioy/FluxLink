<script lang="ts">
  import Icon from './Icon.svelte'
  import JobRow from './JobRow.svelte'
  import BatchGroup from './BatchGroup.svelte'
  import { store } from '../lib/store.svelte'

  const filters = [
    { label: 'All', status: 'all' }, { label: 'Active', status: 'active' }, { label: 'Queued', status: 'queued' },
    { label: 'Paused', status: 'paused' }, { label: 'Completed', status: 'completed' }, { label: 'Failed', status: 'failed' },
  ] as const
  const searching = $derived(store.search.trim().length > 0)
  const hasResults = $derived(store.rows.some((row) => row.type === 'job' || row.jobs.length > 0))
  const emptyTitle = $derived(
    searching ? 'No results for this search'
      : store.filter.kind === 'all' ? 'No downloads yet'
      : store.filter.kind === 'status' ? `No ${store.filter.status} downloads`
      : 'No downloads in this view',
  )
</script>

<div class="download-filters" aria-label="Filter downloads">
  {#each filters as f (f.status)}
    {@const selected = f.status === 'all' ? store.filter.kind === 'all' : store.filter.kind === 'status' && store.filter.status === f.status}
    <button aria-pressed={selected} onclick={() => (store.filter = f.status === 'all' ? { kind: 'all' } : { kind: 'status', status: f.status })}>
      <span>{f.label} <span class="num">{store.counts[f.status]}</span></span>
    </button>
  {/each}
</div>

{#if !store.online}
  <p class="screen-note" role="status">Reconnecting to the download engine…</p>
{/if}
{#if !store.online && !hasResults}
  <p role="alert" class="screen-note">The download list could not be synchronized.</p>
{:else if !store.loaded}
  <p class="screen-note" role="status">Loading downloads…</p>
{:else if !hasResults}
  <div class="clay-panel empty-downloads">
    <span class="status-icon empty-icon"><Icon name={searching ? 'search' : 'inbox'} size={20} /></span>
    <h2>{emptyTitle}</h2>
    {#if searching}
      <p>Try a different filename or domain.</p>
    {:else if store.filter.kind === 'all'}
      <p>Tap Add to paste a link, or share a link to FluxLink from another app.</p>
    {/if}
  </div>
{:else}
  <div class="download-stack">
    {#each store.rows as row (row.type === 'job' ? row.job.id : 'b:' + row.batch.id)}
      {#if row.type === 'job'}
        <JobRow job={row.job} />
      {:else}
        <BatchGroup batch={row.batch} jobs={row.jobs} />
      {/if}
    {/each}
  </div>
{/if}
