<script lang="ts">
  import Icon from './Icon.svelte'
  import FileTile from './FileTile.svelte'
  import SegmentBar from './SegmentBar.svelte'
  import { store, isRunning } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { bytes, duration, eta, percent, speed } from '../lib/format'
  import type { Job } from '../lib/types'

  let { job, dense = false }: { job: Job; dense?: boolean } = $props()
  const rate = $derived(store.online ? store.speed[job.id] ?? 0 : 0)
  const elapsed = $derived(job.completedAt && job.createdAt > 0 ? Math.floor((job.completedAt - job.createdAt) / 1000) : isRunning(job.status) ? job.elapsedSeconds : undefined)
  const pause = $derived(isRunning(job.status) || job.status === 'queued')
  const status = $derived(job.status === 'downloading' && !store.conns[job.id] ? 'Waiting for connection' :
    ({ probing: 'Connecting', downloading: 'Downloading', queued: 'Queued', paused: 'Paused', completed: 'Completed', failed: 'Failed' })[job.status])
  const action = $derived(job.status === 'completed' ? 'Open' : job.status === 'failed' ? 'Retry' : pause ? 'Pause' : 'Resume')

  function runAction() {
    if (job.status === 'completed') return api.openFile(job.id)
    if (job.status === 'failed') return store.resume([job.id])
    return store.toggle(job)
  }
</script>

<article class="clay-panel download-card" class:dense>
  <div class="file-top">
    <button class="file-heading" onclick={() => (store.detailsId = job.id)} aria-label={`Details for ${job.filename}`}>
      <FileTile category={job.category} size={32} />
      <span class="min-w-0 flex-1">
        <span class="filename" title={job.filename}>{job.filename}</span>
        <span class="file-status">{job.status === 'downloading' ? (store.online ? speed(rate) : 'Reconnecting…') : job.status === 'completed' ? bytes(job.size) : status}</span>
      </span>
    </button>
    <span class="status-chip" class:ready={store.online && job.status === 'downloading' && rate > 0}>{job.status === 'downloading' && rate > 0 ? 'Active' : status}</span>
  </div>
  {#if job.status !== 'completed'}
    <SegmentBar segments={job.segments} size={job.size} downloaded={job.downloaded} status={job.status} routes={store.paths[job.id]?.map((p) => p.id)} />
  {/if}
  <div class="summary-line file-footer">
    <div class="file-metrics">
      {#if job.size > 0}<span>{Math.floor(percent(job.downloaded, job.size))}% · </span>{/if}
      <span>{bytes(job.downloaded)}{job.size > 0 ? ` of ${bytes(job.size)}` : ''}</span>
      {#if elapsed != null && elapsed >= 0}<span> · {duration(elapsed)} {job.completedAt ? 'total' : 'elapsed'}</span>{/if}
      {#if rate > 0 && job.size > job.downloaded}<span> · {eta(job.size - job.downloaded, rate)} left</span>{/if}
    </div>
    <div class="file-actions">
    <button class="icon-btn" aria-label={`${action} ${job.filename}`} title={action} onclick={runAction}>
      <Icon name={job.status === 'completed' ? 'external' : job.status === 'failed' ? 'retry' : pause ? 'pause' : 'play'} size={19} />
    </button>
    <button class="icon-btn" aria-label={`Delete ${job.filename}`} title="Delete" onclick={() => store.askRemove([job.id])}>
      <Icon name="trash" size={18} />
    </button>
    </div>
  </div>
  {#if job.status === 'failed' && job.error}<p class="file-status text-bad truncate">{job.error}</p>{/if}
</article>
