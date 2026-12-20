<script lang="ts">
  import Icon from './Icon.svelte'
  import JobRow from './JobRow.svelte'
  import { store } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { bytes, eta, speed } from '../lib/format'
  import type { Batch, Job } from '../lib/types'

  let { batch, jobs }: { batch: Batch; jobs: Job[] } = $props()
  const stats = $derived(store.batchStats[batch.id])
  const open = $derived(!store.collapsed.has(batch.id))
  const ids = $derived(store.batchJobIds(batch.id))
  const progress = $derived(!stats?.total ? 0 : stats.knownSize && stats.size > 0
    ? Math.min(100, (stats.downloaded / stats.size) * 100) : (stats.completed / stats.total) * 100)
</script>

<section class="clay-panel download-card" aria-label={`Batch ${batch.name}`}>
  <div class="file-top">
    <button class="file-heading" disabled={store.selecting} aria-expanded={open} onclick={() => {
      if (open) store.collapsed.add(batch.id)
      else store.collapsed.delete(batch.id)
    }}>
      <Icon name={open ? 'chevronDown' : 'chevronRight'} size={18} />
      <span class="min-w-0 flex-1">
        <span class="filename">{batch.name}</span>
        <span class="file-status">{stats?.completed ?? 0}/{stats?.total ?? 0} completed{stats?.failed ? ` · ${stats.failed} failed` : ''}</span>
      </span>
    </button>
    {#if !store.selecting}
    {#if stats?.failed}
      <button class="icon-btn" aria-label="Retry failed files" onclick={() => store.run(api.retryFailed(batch.id))}><Icon name="retry" size={18} /></button>
    {/if}
    {#if stats && stats.active + stats.queued > 0}
      <button class="icon-btn" aria-label="Pause batch" onclick={() => store.pause(ids)}><Icon name="pause" size={18} /></button>
    {:else if stats?.paused}
      <button class="icon-btn" aria-label="Resume batch" onclick={() => store.resume(ids)}><Icon name="play" size={18} /></button>
    {/if}
    <button class="icon-btn" aria-label="Delete batch" onclick={() => store.askRemove(ids)}><Icon name="trash" size={18} /></button>
    {/if}
  </div>
  {#if stats}
    <div class="file-progress">
      <progress class="batch-progress" value={progress} max="100" aria-label="Batch progress"></progress>
      <div class="file-metrics num">
        {#if stats.knownSize && stats.size > 0}<span>{bytes(stats.downloaded)} / {bytes(stats.size)}</span>{/if}
        <span>{Math.floor(progress)}%</span>
        {#if store.online && stats.speed > 0}<span>{speed(stats.speed)}{stats.knownSize && stats.size > stats.downloaded ? ` · ${eta(stats.size - stats.downloaded, stats.speed)} left` : ''}</span>{/if}
      </div>
    </div>
  {/if}
  {#if open && jobs.length}
    <div class="batch-items">
      {#each jobs as job (job.id)}<JobRow {job} dense />{/each}
    </div>
  {/if}
</section>
