<script lang="ts">
  import { reducedMotion } from '../lib/display.svelte'
  import Icon from './Icon.svelte'
  import { store, isRunning } from '../lib/store.svelte'
  import { fly } from 'svelte/transition'

  const selected = $derived([...store.selected].filter(id => store.jobs[id]))
  const running = $derived(selected.filter(id => isRunning(store.jobs[id].status) || store.jobs[id].status === 'queued'))
  const resumable = $derived(selected.filter(id => ['paused', 'failed'].includes(store.jobs[id].status)))
  const duration = reducedMotion() ? 0 : 180
</script>

<div class="selection" role="group" aria-label="Selection actions" in:fly={{ y: -6, duration }}>
  <button class="icon-btn" aria-label="Exit selection" onclick={() => store.exitSelection()}><Icon name="x" /></button>
  <strong aria-live="polite">{selected.length} selected</strong>
  <button disabled={store.bulkBusy} onclick={() => store.visibleIds.forEach(id => store.selected.add(id))}>Select all</button>
  <button disabled={store.bulkBusy || !selected.length} onclick={() => store.exitSelection()}>Deselect all</button>
  <div class="bulk-actions">
    <button disabled={store.bulkBusy || !running.length} onclick={() => store.bulk('pause', running)}><Icon name="pause" size={16}/> Pause</button>
    <button disabled={store.bulkBusy || !resumable.length} onclick={() => store.bulk('resume', resumable)}><Icon name="play" size={16}/> Resume</button>
    <button disabled={store.bulkBusy || !selected.length} class="text-bad" onclick={() => store.askRemove(selected)}><Icon name="trash" size={16}/> Remove</button>
  </div>
</div>

<style>
  .selection { display: grid; grid-template-columns: 48px 1fr auto auto; align-items: center; background: var(--clay-raised); border-radius: 16px; margin: 0 6px; font-size: 13px; }
  strong { color: var(--mock-accent); }
  button { display: flex; align-items: center; justify-content: center; gap: 5px; min-height: 48px; padding: 0 6px; }
  button:disabled { opacity: .42; }
  .bulk-actions { display: grid; grid-template-columns: repeat(3, 1fr); grid-column: 1 / -1; border-top: 1px solid var(--mock-edge); }
</style>
